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
type BlocklistChecker func(jti string) (bool, error)

// SessionRevokedChecker checks whether a session (by session ID / "sid")
// has been revoked. Returns true if the session is revoked (should be
// rejected). Implementations should check Redis first, then fall back to
// the database if Redis is down — never trust only the access token TTL.
type SessionRevokedChecker func(sessionID string) (bool, error)

// AuthMiddleware returns a Gin middleware that validates JWT tokens
// and stores user ID, role, and hierarchy level in the Gin context.
func AuthMiddleware(tokens *TokenManager, userRepo RepositoryInterface, blocklist BlocklistChecker, sessionRevoked SessionRevokedChecker, fetchHierarchy ...RoleHierarchyFetcher) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if header == "" {
			// Fall back to query parameter for media streaming (e.g. <audio> elements)
			if token := c.Query("token"); token != "" {
				header = "Bearer " + token
			} else {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
		}

		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid authorization header", nil))
			c.Abort()
			return
		}

		claims, err := tokens.ParseAccessToken(parts[1])
		if err != nil {
			response.Error(c, err)
			c.Abort()
			return
		}

		// Check blocklist for revoked access tokens
		if blocklist != nil {
			blocked, berr := blocklist(claims.RegisteredClaims.ID)
			if berr == nil && blocked {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
		}

		// Check session revocation via sid claim.
		// Redis revoked-set first, DB fallback if Redis is down.
		if sessionRevoked != nil && claims.SessionID != "" {
			revoked, serr := sessionRevoked(claims.SessionID)
			if serr == nil && revoked {
				response.Error(c, ErrUnauthorized())
				c.Abort()
				return
			}
		}

		// Per-request DB validation: check user is_active and get actual role.
		// Role comes from DB, never JWT claims — demotions/revocations take
		// effect immediately without waiting for token expiry.
		user, err := userRepo.FindUserByID(c.Request.Context(), claims.UserID)
		if err != nil {
			response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "user not found", nil))
			c.Abort()
			return
		}
		if !user.IsActive {
			response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "user account is disabled", nil))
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
			if level, err := fetchHierarchy[0](c.Request.Context(), user.Role); err == nil {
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
// but does NOT return 401 on missing/invalid token. Instead it sets a nil user
// in context and calls next(), allowing unauthenticated access.
func OptionalAuthMiddleware(tokens *TokenManager, fetchHierarchy ...RoleHierarchyFetcher) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if header == "" {
			c.Next()
			return
		}

		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			c.Next()
			return
		}

		claims, err := tokens.ParseAccessToken(parts[1])
		if err != nil {
			c.Next()
			return
		}

		c.Set(UserIDContextKey, claims.UserID)
		c.Set(UserRoleKey, claims.Role)

		// Fetch and store role hierarchy level
		var roleLevel int
		if claims.Role != "" && len(fetchHierarchy) > 0 && fetchHierarchy[0] != nil {
			if level, err := fetchHierarchy[0](c.Request.Context(), claims.Role); err == nil {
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
