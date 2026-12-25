package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

// Context keys for Gin
const (
	UserIDContextKey      = "auth_user_id"
	UserRoleKey           = "auth_user_role"
	UserHierarchyLevelKey = "auth_user_hierarchy_level"
)

// RoleHierarchyFetcher is a function type for fetching role hierarchy level
type RoleHierarchyFetcher func(ctx context.Context, roleSlug string) (int, error)

// BlocklistChecker checks whether a JWT JTI (token ID) has been revoked.
// Returns true if the token is blocklisted (should be rejected).
type BlocklistChecker func(ctx context.Context, jti string) (bool, error)

// SessionRevokedChecker checks whether a session (by session ID / "sid")
// has been revoked. Returns true if the session is revoked (should be
// rejected). Implementations should check Redis first, then fall back to
// the database if Redis is down — never trust only the access token TTL.
type SessionRevokedChecker func(ctx context.Context, sessionID string) (bool, error)

// checkUserAccountActive enforces both user.Status and user.IsActive.
// Any status other than UserStatusActive is rejected: suspended returns
// ErrAccountSuspended, while disabled/deleted/unknown/inactive returns
// ErrAccountDisabled.
func checkUserAccountActive(user User) error {
	switch user.Status {
	case UserStatusSuspended:
		return ErrAccountSuspended()
	case UserStatusActive:
		if !user.IsActive {
			return ErrAccountDisabled()
		}
		return nil
	default:
		return ErrAccountDisabled()
	}
}

// isStreamTokenPath reports whether a protected route may accept a bearer token
// via the ?token= query parameter (needed for browser <audio>/<img> tags that
// cannot set custom Authorization headers).
func isStreamTokenPath(path string) bool {
	return strings.HasSuffix(path, "/stream") || strings.HasSuffix(path, "/cover")
}

// extractBearerToken reads a Bearer token from the Authorization header or
// falls back to the ?token= query parameter (used by OptionalAuthMiddleware and
// Logout blocklisting).
func extractBearerToken(c *gin.Context) (string, bool, bool) {
	header := c.GetHeader("Authorization")
	if header == "" {
		if token := c.Query("token"); token != "" {
			return token, true, true
		}
		return "", false, false
	}

	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", true, false
	}
	return strings.TrimSpace(parts[1]), true, true
}

// extractAuthBearerToken reads a Bearer token for AuthMiddleware: Authorization
// header everywhere, and ?token= query parameter ONLY on /stream and /cover routes.
func extractAuthBearerToken(c *gin.Context) (string, bool, bool) {
	header := c.GetHeader("Authorization")
	if header == "" {
		if isStreamTokenPath(c.Request.URL.Path) {
			if token := c.Query("token"); token != "" {
				return token, true, true
			}
		}
		return "", false, false
	}

	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", true, false
	}
	return strings.TrimSpace(parts[1]), true, true
}

// AuthMiddleware returns a Gin middleware that validates JWT tokens
// and stores user ID, role, and hierarchy level in the Gin context.
func AuthMiddleware(tokens *TokenManager, userRepo RepositoryInterface, blocklist BlocklistChecker, sessionRevoked SessionRevokedChecker, fetchHierarchy ...RoleHierarchyFetcher) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, present, validFormat := extractAuthBearerToken(c)
		if !present {
			response.Error(c, ErrUnauthorized())
			c.Abort()
			return
		}
		if !validFormat {
			response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid authorization header", nil))
			c.Abort()
			return
		}

		claims, err := tokens.ParseAccessToken(rawToken)
		if err != nil {
			response.Error(c, err)
			c.Abort()
			return
		}

		reqCtx := c.Request.Context()

		// Check blocklist for revoked access tokens (fail closed on checker errors).
		if blocklist != nil {
			blocked, berr := blocklist(reqCtx, claims.RegisteredClaims.ID)
			if berr != nil {
				response.Error(c, apperrors.New(http.StatusServiceUnavailable, "AUTH_SERVICE_UNAVAILABLE", "authentication service temporarily unavailable", nil))
				c.Abort()
				return
			}
			if blocked {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
		}

		// Check session revocation via sid claim (fail closed on missing sid or checker errors).
		// Redis revoked-set first, DB fallback if Redis is down.
		if sessionRevoked != nil {
			if claims.SessionID == "" {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
			revoked, serr := sessionRevoked(reqCtx, claims.SessionID)
			if serr != nil {
				response.Error(c, apperrors.New(http.StatusServiceUnavailable, "AUTH_SERVICE_UNAVAILABLE", "authentication service temporarily unavailable", nil))
				c.Abort()
				return
			}
			if revoked {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
		}

		// Per-request DB validation: check user status/is_active and get actual role.
		// Role comes from DB, never JWT claims — demotions/revocations take
		// effect immediately without waiting for token expiry.
		user, err := userRepo.FindUserByID(reqCtx, claims.UserID)
		if err != nil {
			response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "user not found", nil))
			c.Abort()
			return
		}
		if statusErr := checkUserAccountActive(user); statusErr != nil {
			response.Error(c, statusErr)
			c.Abort()
			return
		}

		c.Set(UserIDContextKey, claims.UserID)
		c.Set(UserRoleKey, user.Role)

		// Store the session ID (sid claim) in context so session endpoints
		// can mark the current session.
		if claims.SessionID != "" {
			c.Set("current_session_id", claims.SessionID)
		}

		// Hierarchy level from the DB role, not the stale claim
		var roleLevel int
		if user.Role != "" && len(fetchHierarchy) > 0 && fetchHierarchy[0] != nil {
			if level, err := fetchHierarchy[0](reqCtx, user.Role); err == nil {
				roleLevel = level
			}
		}
		c.Set(UserHierarchyLevelKey, roleLevel)

		c.Next()
	}
}

// RequireRole returns a Gin middleware that ensures the authenticated user
// has one of the required roles (exact string match).
func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		currentRole := UserRoleFromContext(c)
		for _, role := range roles {
			if currentRole == role {
				c.Next()
				return
			}
		}
		response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "insufficient permissions", nil))
		c.Abort()
	}
}

// RequireRoleHierarchical returns a Gin middleware that ensures the authenticated
// user's role hierarchy level is greater than or equal to any of the required roles.
func RequireRoleHierarchical(fetchHierarchy RoleHierarchyFetcher, roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get current role hierarchy level from context
		currentLevel, _ := c.Get(UserHierarchyLevelKey)
		currentLevelInt, ok := currentLevel.(int)
		if !ok {
			response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "insufficient permissions", nil))
			c.Abort()
			return
		}

		// If no roles are required, allow access
		if len(roles) == 0 {
			c.Next()
			return
		}

		// Find the minimum hierarchy level among the required roles
		var minRequiredLevel int
		first := true

		for _, roleSlug := range roles {
			if roleSlug == "" {
				continue
			}
			if level, err := fetchHierarchy(c.Request.Context(), roleSlug); err == nil {
				if first || level < minRequiredLevel {
					minRequiredLevel = level
					first = false
				}
			}
			// If we can't find a role, treat it as requiring the highest level (secure by default)
			if first {
				// If this is the first role and we couldn't find it, we can't determine a minimum
				// For security, we'll deny access unless we can validate at least one role
				continue
			}
		}

		// If we couldn't validate any roles, deny access for security
		if first {
			response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "insufficient permissions", nil))
			c.Abort()
			return
		}

		// Check if current role level meets or exceeds the minimum required level
		if currentLevelInt >= minRequiredLevel {
			c.Next()
			return
		}

		response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "insufficient permissions", nil))
		c.Abort()
	}
}

// UserIDFromContext extracts the user ID from the Gin context.
func UserIDFromContext(c *gin.Context) string {
	value, exists := c.Get(UserIDContextKey)
	if !exists {
		return ""
	}
	userID, ok := value.(string)
	if !ok {
		return ""
	}
	return userID
}

// UserRoleFromContext extracts the user role from the Gin context.
func UserRoleFromContext(c *gin.Context) string {
	value, exists := c.Get(UserRoleKey)
	if !exists {
		return ""
	}
	role, ok := value.(string)
	if !ok {
		return ""
	}
	return role
}

// UserHierarchyLevelFromContext extracts the user role hierarchy level from the Gin context.
func UserHierarchyLevelFromContext(c *gin.Context) int {
	value, exists := c.Get(UserHierarchyLevelKey)
	if !exists {
		return 0
	}
	level, ok := value.(int)
	if !ok {
		return 0
	}
	return level
}

// OptionalAuthMiddleware returns a Gin middleware that validates JWT tokens
// (via Authorization header or ?token= query parameter) but does NOT abort on
// missing, invalid, revoked, or inactive credentials. Instead it leaves user
// context unset and calls next(), ensuring suspended/logged-out/revoked users
// and stale JWT roles are never treated as authenticated.
func OptionalAuthMiddleware(tokens *TokenManager, userRepo RepositoryInterface, blocklist BlocklistChecker, sessionRevoked SessionRevokedChecker, fetchHierarchy ...RoleHierarchyFetcher) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, present, validFormat := extractBearerToken(c)
		if !present || !validFormat {
			c.Next()
			return
		}

		claims, err := tokens.ParseAccessToken(rawToken)
		if err != nil {
			c.Next()
			return
		}

		reqCtx := c.Request.Context()

		if blocklist != nil {
			blocked, berr := blocklist(reqCtx, claims.RegisteredClaims.ID)
			if berr != nil || blocked {
				c.Next()
				return
			}
		}

		if sessionRevoked != nil {
			if claims.SessionID == "" {
				c.Next()
				return
			}
			revoked, serr := sessionRevoked(reqCtx, claims.SessionID)
			if serr != nil || revoked {
				c.Next()
				return
			}
		}

		role := claims.Role
		if userRepo != nil {
			user, err := userRepo.FindUserByID(reqCtx, claims.UserID)
			if err != nil || checkUserAccountActive(user) != nil {
				c.Next()
				return
			}
			role = user.Role
		}

		c.Set(UserIDContextKey, claims.UserID)
		c.Set(UserRoleKey, role)
		if claims.SessionID != "" {
			c.Set("current_session_id", claims.SessionID)
		}

		// Fetch and store role hierarchy level using the resolved DB role.
		var roleLevel int
		if role != "" && len(fetchHierarchy) > 0 && fetchHierarchy[0] != nil {
			if level, err := fetchHierarchy[0](reqCtx, role); err == nil {
				roleLevel = level
			}
		}
		c.Set(UserHierarchyLevelKey, roleLevel)

		c.Next()
	}
}

// ErrUnauthorized returns a standard unauthorized error.
func ErrUnauthorized() error {
	return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
}
