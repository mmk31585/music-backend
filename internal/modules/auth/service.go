package auth

import (
	"context"
	"strings"
	"time"

	"net/http"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/platform/events"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type Service struct {
	repo                RepositoryInterface
	tokens              *TokenManager
	publisher           events.Publisher
	auditRecorder       AuditRecorder
	maxActiveSessions   int
	refreshReuseSeconds int
	inviteCode          string
}

func NewService(repo RepositoryInterface, tokens *TokenManager) *Service {
	return &Service{
		repo:                repo,
		tokens:              tokens,
		maxActiveSessions:   5,
		refreshReuseSeconds: 10,
	}
}

// NewServiceWithPublisher wires an event publisher so domain events (e.g.
// user.registered) are emitted to the bus/outbox after a successful action.
func NewServiceWithPublisher(repo RepositoryInterface, tokens *TokenManager, publisher events.Publisher) *Service {
	return &Service{
		repo:                repo,
		tokens:              tokens,
		publisher:           publisher,
		maxActiveSessions:   5,
		refreshReuseSeconds: 10,
	}
}

// NewServiceWithInviteCode is like NewService but configures invite-code
// gating for new user registration.
func NewServiceWithInviteCode(repo RepositoryInterface, tokens *TokenManager, inviteCode string) *Service {
	return &Service{
		repo:                repo,
		tokens:              tokens,
		maxActiveSessions:   5,
		refreshReuseSeconds: 10,
		inviteCode:          inviteCode,
	}
}

// NewServiceWithConfig is like NewService but accepts runtime config values
// for session hardening (max active sessions, refresh reuse grace window).
func NewServiceWithConfig(repo RepositoryInterface, tokens *TokenManager, publisher events.Publisher, maxActiveSessions int, refreshReuseSeconds int) *Service {
	return &Service{
		repo:                repo,
		tokens:              tokens,
		publisher:           publisher,
		maxActiveSessions:   maxActiveSessions,
		refreshReuseSeconds: refreshReuseSeconds,
	}
}

// NewServiceWithAudit is like NewServiceWithConfig but also wires an audit
// recorder for transactional audit logging of admin actions.
func NewServiceWithAudit(repo RepositoryInterface, tokens *TokenManager, publisher events.Publisher, maxActiveSessions int, refreshReuseSeconds int, auditRecorder AuditRecorder) *Service {
	return &Service{
		repo:                repo,
		tokens:              tokens,
		publisher:           publisher,
		auditRecorder:       auditRecorder,
		maxActiveSessions:   maxActiveSessions,
		refreshReuseSeconds: refreshReuseSeconds,
	}
}

func (s *Service) Register(ctx context.Context, req RegisterRequest, userAgent, ipAddress string) (AuthResponse, error) {
	phone := strings.TrimSpace(req.Phone)
	username := strings.ToLower(strings.TrimSpace(req.Username))

	// Invite code gating for new user creation.
	if s.inviteCode != "" && req.InviteCode != s.inviteCode {
		return AuthResponse{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "invite code required to create an account", nil)
	}

	// Check phone not already registered.
	if _, err := s.repo.FindUserByPhone(ctx, phone); err == nil {
		return AuthResponse{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "phone already registered", nil)
	}

	now := time.Now()
	// Create user with phone (OTP already verified in flow). Password hash
	// left empty — phone+OTP is the sole credential.
	user, err := s.repo.CreateUser(ctx, User{
		Phone:           &phone,
		Username:        username,
		DisplayName:     username,
		PhoneVerifiedAt: &now,
	})
	if err != nil {
		return AuthResponse{}, err
	}

	// Emit user.registered so downstream consumers run. Best-effort.
	if s.publisher != nil {
		userID, perr := uuid.Parse(user.ID)
		if perr == nil {
			if err := s.publisher.Publish(ctx, events.UserRegisteredEvent{
				BaseEvent: events.NewBaseEvent(),
				UserID:    userID,
			}); err != nil {
				zap.L().Warn("failed to publish user.registered event", zap.Error(err))
			}
		}
	}

	return s.createAuthResponse(ctx, s.repo, user, userAgent, ipAddress, "")
}

func (s *Service) Login(ctx context.Context, req LoginRequest, userAgent, ipAddress string) (AuthResponse, error) {
	phone := strings.TrimSpace(req.Phone)

	user, err := s.repo.FindUserByPhone(ctx, phone)
	if err != nil {
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid credentials", nil)
	}

	if !user.IsActive {
		return AuthResponse{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "user account is disabled", nil)
	}

	// Phone ownership already established by OTP verification; no password
	// check needed.
	return s.createAuthResponse(ctx, s.repo, user, userAgent, ipAddress, "")
}

func (s *Service) Refresh(ctx context.Context, req RefreshRequest, userAgent, ipAddress string) (AuthResponse, error) {
	claims, err := s.tokens.ParseRefreshToken(req.RefreshToken)
	if err != nil {
		return AuthResponse{}, err
	}

	// Find session by refresh token regardless of state (needed for reuse
	// detection when the token was already rotated by a concurrent request).
	session, err := s.repo.FindSessionByRefreshTokenAny(ctx, req.RefreshToken)
	if err != nil {
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid refresh token", nil)
	}

	if session.UserID != claims.UserID {
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid refresh token", nil)
	}

	user, err := s.repo.FindUserByID(ctx, session.UserID)
	if err != nil {
		return AuthResponse{}, err
	}

	if !user.IsActive {
		return AuthResponse{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "user account is disabled", nil)
	}

	// Max active sessions per user: evict LRU before creating a new one.
	activeCount, err := s.repo.CountActiveSessions(ctx, user.ID)
	if err != nil {
		return AuthResponse{}, err
	}
	if activeCount >= s.maxActiveSessions {
		sessions, err := s.repo.ListSessionsForUser(ctx, user.ID)
		if err != nil {
			return AuthResponse{}, err
		}
		if len(sessions) > 0 {
			lru := sessions[len(sessions)-1] // ordered by last_used_at DESC
			if _, err := s.repo.RevokeSession(ctx, lru.ID, "max sessions"); err != nil {
				zap.L().Warn("failed to evict LRU session", zap.String("session_id", lru.ID), zap.Error(err))
			}
		}
	}

	refreshToken, refreshExpiresAt, err := s.tokens.GenerateRefreshToken(user)
	if err != nil {
		return AuthResponse{}, err
	}

	var userAgentPtr *string
	if userAgent != "" {
		userAgentPtr = &userAgent
	}

	var ipAddressPtr *string
	if ipAddress != "" {
		ipAddressPtr = &ipAddress
	}

	newSessionID, rotated, err := s.repo.RotateSession(
		ctx,
		session.ID,
		refreshToken,
		userAgentPtr,
		ipAddressPtr,
		refreshExpiresAt,
	)
	if err != nil {
		return AuthResponse{}, err
	}

	if !rotated {
		// Reuse detected: the old session was already revoked (concurrent
		// refresh or token reuse). Within the grace window, return the
		// successor's tokens instead of killing the session (benign race for
		// concurrent tabs / flaky retries). Beyond the grace window, revoke
		// the whole token family as a security event.
		if session.RevokedAt != nil && session.ReplacedBy != nil {
			successor, serr := s.repo.FindSessionByID(ctx, *session.ReplacedBy)
			if serr == nil && successor.RevokedAt == nil &&
				time.Since(*session.RevokedAt) <= time.Duration(s.refreshReuseSeconds)*time.Second {
				// Benign race: return the successor's tokens.
				accessToken, accessExpiresAt, aerr := s.tokens.GenerateAccessToken(user, successor.ID)
				if aerr != nil {
					return AuthResponse{}, aerr
				}
				refreshToken2, _, rerr := s.tokens.GenerateRefreshToken(user)
				if rerr != nil {
					return AuthResponse{}, rerr
				}
				return AuthResponse{
					User:         ToAuthUser(user),
					AccessToken:  accessToken,
					RefreshToken: refreshToken2,
					TokenType:    "Bearer",
					ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.tokens.accessTTL)).Seconds()),
				}, nil
			}
		}

		// Beyond grace or no successor: security event — revoke the whole
		// token family.
		if session.TokenFamilyID != nil {
			if _, ferr := s.repo.RevokeTokenFamily(ctx, *session.TokenFamilyID, "refresh token reuse"); ferr != nil {
				zap.L().Warn("failed to revoke token family", zap.String("family", *session.TokenFamilyID), zap.Error(ferr))
			}
		} else {
			if _, ferr := s.repo.RevokeSession(ctx, session.ID, "refresh token reuse"); ferr != nil {
				zap.L().Warn("failed to revoke reused session", zap.String("session_id", session.ID), zap.Error(ferr))
			}
		}
		zap.L().Warn("refresh token reuse beyond grace — family revoked",
			zap.String("user_id", session.UserID),
			zap.String("session_id", session.ID))
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "refresh token has already been used", nil)
	}

	accessToken, accessExpiresAt, err := s.tokens.GenerateAccessToken(user, newSessionID)
	if err != nil {
		return AuthResponse{}, err
	}

	return AuthResponse{
		User:         ToAuthUser(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.tokens.accessTTL)).Seconds()),
	}, nil
}

func (s *Service) Logout(ctx context.Context, req LogoutRequest) error {
	// Blocklist the access token JTI so it can no longer be used after logout.
	if req.AccessToken != "" {
		_ = s.BlockAccessToken(ctx, req.AccessToken)
	}

	return s.repo.RevokeSessionByRefreshToken(ctx, req.RefreshToken)
}

// BlockAccessToken parses an access token and blocklists its JTI for the
// remainder of its TTL, so a logged-out access token can no longer be used.
func (s *Service) BlockAccessToken(ctx context.Context, tokenString string) error {
	claims, err := s.tokens.ParseAccessToken(tokenString)
	if err != nil {
		return err
	}
	jti := claims.RegisteredClaims.ID
	if jti == "" {
		return nil
	}
	return s.tokens.BlockJTI(ctx, jti, s.tokens.AccessTTL())
}

func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	// Stub: actual email sending requires email service integration.
	// Look up user by email — silently ignore if not found (security: no email enumeration).
	user, err := s.repo.FindUserByEmailOrUsername(ctx, email)
	if err != nil {
		return nil // silent return regardless of error
	}
	// TODO: Generate reset token, store in Redis with TTL, send email
	// ResetToken, err := s.tokens.GenerateResetToken(user)
	// if err != nil { return err }
	// return s.email.SendPasswordReset(user.Email, resetToken)
	_ = user
	return nil
}

func (s *Service) Me(ctx context.Context, userID string) (MeResponse, error) {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return MeResponse{}, err
	}

	return MeResponse{
		User: ToAuthUser(user),
	}, nil
}

// AdminRevokeAllSessionsForUser revokes all active sessions for a user
// (used when an admin suspends/disables an account).
func (s *Service) AdminRevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error) {
	return s.repo.RevokeAllSessionsForUser(ctx, userID, reason)
}

// AdminUpdateUserStatus suspends/disables/reactivates a user account.
// The actor cannot target themselves or the last admin. Suspend/disable
// revokes all active sessions immediately. Status and is_active stay in sync.
// The change is audit-logged inside the same transaction.
func (s *Service) AdminUpdateUserStatus(ctx context.Context, actorID, targetID, status, reason string) (AdminUserItem, error) {
	if actorID == targetID {
		return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot modify your own account status", nil)
	}

	target, err := s.repo.FindUserByID(ctx, targetID)
	if err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "target user not found", nil)
	}

	// Validate status.
	switch status {
	case UserStatusActive, UserStatusSuspended, UserStatusDisabled, UserStatusDeleted:
	default:
		return AdminUserItem{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid status", nil)
	}

	// Prevent locking out the last admin.
	if target.Role == "admin" && status != UserStatusActive {
		adminCount, err := s.repo.CountUsersByRole(ctx, "admin")
		if err != nil {
			return AdminUserItem{}, err
		}
		if adminCount <= 1 {
			return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot suspend/disable the last admin", nil)
		}
	}

	// Reason required for suspend/disable.
	if (status == UserStatusSuspended || status == UserStatusDisabled) && strings.TrimSpace(reason) == "" {
		return AdminUserItem{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "reason is required for suspend/disable", nil)
	}

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not start transaction", nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Revoke all sessions on suspend/disable.
	if status == UserStatusSuspended || status == UserStatusDisabled {
		if _, err := tx.Exec(ctx, `
			UPDATE auth_sessions SET revoked_at = NOW(), revoked_reason = $2
			WHERE user_id = $1 AND revoked_at IS NULL
		`, targetID, reason); err != nil {
			return AdminUserItem{}, err
		}
	}

	// Update status and is_active.
	if err := s.repo.UpdateUserStatus(ctx, targetID, status, reason); err != nil {
		return AdminUserItem{}, err
	}

	// Audit-log in the same transaction.
	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordWithTx(ctx, tx, EventAccountSuspended, &targetID, &actorID, map[string]any{
			"new_status": status,
			"old_status": target.Status,
			"reason":     reason,
		}); err != nil {
			return AdminUserItem{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not commit status change", nil)
	}

	return s.AdminGetUser(ctx, targetID)
}

// AdminChangeUserRole changes a user's role. Effective on the next request
// (role is re-read from DB per request in middleware). Audit-logged.
func (s *Service) AdminChangeUserRole(ctx context.Context, actorID, targetID, role string) (AdminUserItem, error) {
	if actorID == targetID {
		return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot modify your own role", nil)
	}

	target, err := s.repo.FindUserByID(ctx, targetID)
	if err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "target user not found", nil)
	}

	oldRole := target.Role

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not start transaction", nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `UPDATE users SET role = $1, updated_at = NOW() WHERE id = $2`, role, targetID); err != nil {
		return AdminUserItem{}, err
	}

	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordWithTx(ctx, tx, EventRoleChanged, &targetID, &actorID, map[string]any{
			"old_role": oldRole,
			"new_role": role,
		}); err != nil {
			return AdminUserItem{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not commit role change", nil)
	}

	return s.AdminGetUser(ctx, targetID)
}

// ListAuditLogs returns paginated audit log entries with optional filters.
func (s *Service) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, pageSize int) ([]AuditLogEntry, int, error) {
	return s.repo.ListAuditLogs(ctx, userID, actorID, eventType, offset, pageSize)
}

// ListSessions returns all active sessions for the given user.
func (s *Service) ListSessions(ctx context.Context, userID string) ([]AuthSession, error) {
	return s.repo.ListSessionsForUser(ctx, userID)
}

// DeleteSession revokes a single session. The caller must have already
// verified ownership (or be an admin).
func (s *Service) DeleteSession(ctx context.Context, sessionID string) error {
	_, err := s.repo.RevokeSession(ctx, sessionID, "user revoked")
	return err
}

// DeleteAllSessions revokes all active sessions for a user except the
// current one (unless includeCurrent is true).
func (s *Service) DeleteAllSessions(ctx context.Context, userID string, currentSessionID string, includeCurrent bool) (int64, error) {
	sessions, err := s.repo.ListSessionsForUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	var revoked int64
	for _, sess := range sessions {
		if !includeCurrent && sess.ID == currentSessionID {
			continue
		}
		if _, err := s.repo.RevokeSession(ctx, sess.ID, "user revoked all sessions"); err != nil {
			zap.L().Warn("failed to revoke session", zap.String("session_id", sess.ID), zap.Error(err))
			continue
		}
		revoked++
	}
	return revoked, nil
}

func (s *Service) createAuthResponse(ctx context.Context, repo RepositoryInterface, user User, userAgent, ipAddress, rotateSessionID string) (AuthResponse, error) {
	refreshToken, refreshExpiresAt, err := s.tokens.GenerateRefreshToken(user)
	if err != nil {
		return AuthResponse{}, err
	}

	var userAgentPtr *string
	if userAgent != "" {
		userAgentPtr = &userAgent
	}

	var ipAddressPtr *string
	if ipAddress != "" {
		ipAddressPtr = &ipAddress
	}

	var sessionID string
	if rotateSessionID != "" {
		newSessionID, rotated, err := repo.RotateSession(ctx, rotateSessionID, refreshToken, userAgentPtr, ipAddressPtr, refreshExpiresAt)
		if err != nil {
			return AuthResponse{}, err
		}
		if !rotated {
			zap.L().Warn("refresh token reuse detected", zap.String("user_id", user.ID), zap.String("session_id", rotateSessionID))
			return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "refresh token has already been used", nil)
		}
		sessionID = newSessionID
	} else {
		sessionID, err = repo.CreateSession(ctx, user.ID, refreshToken, userAgentPtr, ipAddressPtr, refreshExpiresAt)
		if err != nil {
			return AuthResponse{}, err
		}
	}

	accessToken, accessExpiresAt, err := s.tokens.GenerateAccessToken(user, sessionID)
	if err != nil {
		return AuthResponse{}, err
	}

	return AuthResponse{
		User:         ToAuthUser(user),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.tokens.accessTTL)).Seconds()),
	}, nil
}

func (s *Service) AdminListUsers(ctx context.Context, params ListUsersParams) (AdminListUsersResponse, error) {
	users, total, err := s.repo.ListUsers(ctx, params)
	if err != nil {
		return AdminListUsersResponse{}, err
	}

	items := make([]AdminUserItem, len(users))
	for i, u := range users {
		items[i] = toAdminUserItem(u)
	}

	return AdminListUsersResponse{
		Items:    items,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

func (s *Service) AdminGetUser(ctx context.Context, id string) (AdminUserItem, error) {
	user, err := s.repo.FindUserByID(ctx, id)
	if err != nil {
		return AdminUserItem{}, err
	}
	return toAdminUserItem(user), nil
}

func (s *Service) AdminUpdateUser(ctx context.Context, id string, req AdminUpdateUserRequest) (AdminUserItem, error) {
	updates := make(map[string]any)
	if req.Role != nil {
		updates["role"] = *req.Role
	}
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	if req.EmailVerified != nil {
		updates["email_verified"] = *req.EmailVerified
	}

	if len(updates) > 0 {
		if err := s.repo.UpdateUser(ctx, id, updates); err != nil {
			return AdminUserItem{}, err
		}
	}

	return s.AdminGetUser(ctx, id)
}

func (s *Service) UpdateProfile(ctx context.Context, userID string, req UpdateProfileRequest) error {
	updates := make(map[string]any)
	if req.DisplayName != nil {
		updates["display_name"] = *req.DisplayName
	}
	if req.Username != nil {
		updates["username"] = strings.ToLower(strings.TrimSpace(*req.Username))
	}
	if req.Bio != nil {
		updates["bio"] = *req.Bio
	}
	if req.Location != nil {
		updates["location"] = *req.Location
	}
	if req.Website != nil {
		updates["website"] = *req.Website
	}
	if req.Preferences != nil {
		updates["preferences"] = *req.Preferences
	}

	if len(updates) == 0 {
		return nil
	}

	return s.repo.UpdateUser(ctx, userID, updates)
}

func (s *Service) ChangePassword(ctx context.Context, userID string, req ChangePasswordRequest) error {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return err
	}

	if !CheckPassword(req.CurrentPassword, user.PasswordHash) {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid credentials", nil)
	}

	hash, err := HashPassword(req.NewPassword)
	if err != nil {
		return err
	}

	return s.repo.UpdatePassword(ctx, userID, hash)
}

func (s *Service) GetPublicProfile(ctx context.Context, id string) (*User, error) {
	user, err := s.repo.FindPublicUser(ctx, id)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *Service) AdminDeleteUser(ctx context.Context, id string) error {
	return s.repo.DeleteUser(ctx, id)
}

func toAdminUserItem(user User) AdminUserItem {
	verified := user.EmailVerifiedAt != nil
	var updatedAt *time.Time
	if !user.UpdatedAt.IsZero() {
		updatedAt = &user.UpdatedAt
	}
	return AdminUserItem{
		ID:            user.ID,
		Email:         user.Email,
		Username:      user.Username,
		DisplayName:   user.DisplayName,
		Role:          user.Role,
		IsActive:      user.IsActive,
		EmailVerified: verified,
		AvatarURL:     user.AvatarURL,
		CreatedAt:     user.CreatedAt,
		UpdatedAt:     updatedAt,
	}
}

func ToAuthUser(user User) AuthUser {
	phone := ""
	if user.Phone != nil {
		phone = *user.Phone
	}
	return AuthUser{
		ID:        user.ID,
		Phone:     phone,
		Username:  user.Username,
		AvatarURL: user.AvatarURL,
		Role:      user.Role,
	}
}
