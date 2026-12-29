package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"net/http"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/platform/events"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"
)

type profileStatsRepo interface {
	GetUserProfileStats(ctx context.Context, userID, viewerID string) (UserProfileStats, error)
}

type Service struct {
	repo                RepositoryInterface
	tokens              *TokenManager
	publisher           events.Publisher
	auditRecorder       AuditRecorder
	storage             platformstorage.Storage
	maxActiveSessions   int
	refreshReuseSeconds int
	inviteCode          string
}

// SetStorage wires object storage so avatar object keys and legacy presigned
// URLs are resolved into fresh loadable URLs at read time.
func (s *Service) SetStorage(st platformstorage.Storage) {
	s.storage = st
}

// ResolveUserAvatar resolves an avatar value into a loadable URL (preset path,
// non-expiring HTTP/HTTPS URL, or freshly presigned storage URL). Raw
// un-presigned S3 object keys are never returned to clients.
func (s *Service) ResolveUserAvatar(ctx context.Context, raw *string) *string {
	return ResolveAvatarURL(ctx, s.storage, raw)
}

// ResolveAvatarURL turns a stored avatar reference into a client-loadable URL:
//   - Preset paths (/assets/avatars/...) are kept verbatim.
//   - Expiring presigned URLs are re-signed via storage when possible.
//   - Raw S3 object keys are signed via storage; nil is returned if signing is
//     unavailable or fails so raw keys never leak.
//   - Non-expiring http/https URLs (e.g. Google profile pictures) pass through.
func ResolveAvatarURL(ctx context.Context, st platformstorage.Storage, raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "/assets/avatars/") && !strings.Contains(trimmed, "..") {
		return &trimmed
	}
	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		if platformstorage.IsPresignedURL(trimmed) {
			resolved := platformstorage.ResolveCoverURL(ctx, st, "", trimmed)
			if resolved == "" {
				return nil
			}
			return &resolved
		}
		return &trimmed
	}
	if strings.HasPrefix(trimmed, "/") {
		return &trimmed
	}
	// Raw storage object key — never leak unsigned.
	if st == nil {
		return nil
	}
	signed, err := st.GetURL(ctx, trimmed)
	if err != nil || strings.TrimSpace(signed) == "" {
		return nil
	}
	return &signed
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
	switch user.Status {
	case UserStatusSuspended:
		return AuthResponse{}, ErrAccountSuspended()
	case UserStatusDisabled, UserStatusDeleted:
		return AuthResponse{}, ErrAccountDisabled()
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
	switch user.Status {
	case UserStatusSuspended:
		return AuthResponse{}, ErrAccountSuspended()
	case UserStatusDisabled, UserStatusDeleted:
		return AuthResponse{}, ErrAccountDisabled()
	}

	// Reject already-expired unrevoked sessions cleanly without triggering
	// reuse-family revocation.
	if session.RevokedAt == nil && !session.ExpiresAt.IsZero() && session.ExpiresAt.Before(time.Now()) {
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "refresh token has expired", nil)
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
			revoked, rerr := s.repo.RevokeSession(ctx, lru.ID, "max sessions")
			if rerr != nil {
				zap.L().Warn("failed to evict LRU session", zap.String("session_id", lru.ID), zap.Error(rerr))
			} else if revoked {
				s.markSessionsRevoked(ctx, lru.ID)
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
		// Re-fetch session state because a concurrent refresh may have just
		// revoked this row and recorded replaced_by between our initial lookup
		// and RotateSession.
		latest := session
		if fresh, ferr := s.repo.FindSessionByID(ctx, session.ID); ferr == nil {
			latest = fresh
		}

		// Reuse detected: the old session was already revoked (concurrent
		// refresh or token reuse). Within the grace window, return the
		// persisted successor's tokens if cached (benign race for concurrent
		// tabs / flaky retries). Never mint an unpersisted refresh token.
		// Beyond the grace window, revoke the whole token family as a security
		// event.
		if latest.RevokedAt != nil && latest.ReplacedBy != nil &&
			time.Since(*latest.RevokedAt) <= time.Duration(s.refreshReuseSeconds)*time.Second {
			successor, serr := s.repo.FindSessionByID(ctx, *latest.ReplacedBy)
			if serr == nil && successor.RevokedAt == nil &&
				(successor.ExpiresAt.IsZero() || successor.ExpiresAt.After(time.Now())) {
				if cachedRT, ok, gerr := s.tokens.GetGraceRefreshToken(ctx, session.ID); gerr == nil && ok {
					accessToken, accessExpiresAt, aerr := s.tokens.GenerateAccessToken(user, successor.ID)
					if aerr != nil {
						return AuthResponse{}, aerr
					}
					return AuthResponse{
						User:         ToAuthUser(user),
						AccessToken:  accessToken,
						RefreshToken: cachedRT,
						TokenType:    "Bearer",
						ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.tokens.accessTTL)).Seconds()),
					}, nil
				}
				// Benign race within grace window, but successor plaintext isn't
				// cached (e.g. Redis unavailable): reject cleanly without
				// revoking the active family.
				return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "refresh token has already been rotated", nil)
			}
		}

		// Beyond grace or no active successor: security event — revoke the
		// whole token family.
		if latest.TokenFamilyID != nil {
			ids, ferr := s.repo.RevokeTokenFamily(ctx, *latest.TokenFamilyID, "refresh token reuse")
			if ferr != nil {
				zap.L().Warn("failed to revoke token family", zap.String("family", *latest.TokenFamilyID), zap.Error(ferr))
			} else {
				s.markSessionsRevoked(ctx, ids...)
				s.markSessionsRevoked(ctx, latest.ID)
			}
		} else {
			if _, ferr := s.repo.RevokeSession(ctx, latest.ID, "refresh token reuse"); ferr != nil {
				zap.L().Warn("failed to revoke reused session", zap.String("session_id", latest.ID), zap.Error(ferr))
			} else {
				s.markSessionsRevoked(ctx, latest.ID)
			}
		}
		zap.L().Warn("refresh token reuse beyond grace — family revoked",
			zap.String("user_id", latest.UserID),
			zap.String("session_id", latest.ID))
		return AuthResponse{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "refresh token has already been used", nil)
	}

	// Briefly cache the rotated refresh token so a concurrent tab hitting the
	// grace window gets the real persisted successor token.
	if s.refreshReuseSeconds > 0 {
		_ = s.tokens.CacheGraceRefreshToken(ctx, session.ID, refreshToken, time.Duration(s.refreshReuseSeconds)*time.Second)
	}

	accessToken, accessExpiresAt, err := s.tokens.GenerateAccessToken(user, newSessionID)
	if err != nil {
		return AuthResponse{}, err
	}

	return AuthResponse{
		User:         s.buildAuthUser(ctx, user, nil),
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.tokens.accessTTL)).Seconds()),
	}, nil
}

func (s *Service) markSessionsRevoked(ctx context.Context, sessionIDs ...string) {
	if s.tokens == nil {
		return
	}
	ttl := s.tokens.AccessTTL()
	for _, sid := range sessionIDs {
		if sid == "" {
			continue
		}
		if err := s.tokens.MarkSessionRevoked(ctx, sid, ttl); err != nil {
			zap.L().Warn("failed to mark session revoked in redis", zap.String("session_id", sid), zap.Error(err))
		}
	}
}

func (s *Service) Logout(ctx context.Context, req LogoutRequest) error {
	sessionID, err := s.repo.RevokeSessionByRefreshToken(ctx, req.RefreshToken)
	if err != nil {
		return err
	}

	if sessionID != "" {
		s.markSessionsRevoked(ctx, sessionID)
	}

	// Blocklist the access token JTI only after session revocation succeeds.
	if req.AccessToken != "" {
		_ = s.BlockAccessToken(ctx, req.AccessToken)
	}

	return nil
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

func (s *Service) buildAuthUser(ctx context.Context, user User, stats *UserProfileStats) AuthUser {
	user.AvatarURL = s.ResolveUserAvatar(ctx, user.AvatarURL)
	authUser := ToAuthUser(user)
	if stats != nil {
		authUser.FollowerCount = stats.FollowerCount
		authUser.FollowingCount = stats.FollowingCount
		authUser.LikedCount = stats.LikedCount
		authUser.PlaylistCount = stats.PlaylistCount
		if stats.CurrentTrack != nil {
			ct := *stats.CurrentTrack
			if s.storage != nil {
				ct.CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, ct.CoverKey, ct.CoverURL)
			}
			authUser.CurrentTrack = &ct
		}
	}
	return authUser
}

func (s *Service) fetchProfileStats(ctx context.Context, userID, viewerID string) UserProfileStats {
	psr, ok := s.repo.(profileStatsRepo)
	if !ok {
		return UserProfileStats{}
	}
	stats, err := psr.GetUserProfileStats(ctx, userID, viewerID)
	if err != nil {
		zap.L().Warn("failed to fetch user profile stats", zap.String("user_id", userID), zap.Error(err))
		return UserProfileStats{}
	}
	return stats
}

func (s *Service) Me(ctx context.Context, userID string) (MeResponse, error) {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return MeResponse{}, err
	}

	stats := s.fetchProfileStats(ctx, userID, userID)
	authUser := s.buildAuthUser(ctx, user, &stats)

	return MeResponse{
		User:           authUser,
		ID:             authUser.ID,
		Username:       authUser.Username,
		DisplayName:    authUser.DisplayName,
		AvatarURL:      authUser.AvatarURL,
		Role:           authUser.Role,
		FollowerCount:  authUser.FollowerCount,
		FollowingCount: authUser.FollowingCount,
		LikedCount:     authUser.LikedCount,
		PlaylistCount:  authUser.PlaylistCount,
		CurrentTrack:   authUser.CurrentTrack,
	}, nil
}

// AdminRevokeAllSessionsForUser revokes all active sessions for a user
// (used when an admin suspends/disables an account).
func (s *Service) AdminRevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error) {
	ids, err := s.repo.RevokeAllSessionsForUser(ctx, userID, reason)
	if err != nil {
		return 0, err
	}
	s.markSessionsRevoked(ctx, ids...)
	return int64(len(ids)), nil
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

	// Revoke all sessions on suspend/disable/delete and capture their IDs for
	// immediate Redis revocation propagation after commit.
	var revokedSessionIDs []string
	if status == UserStatusSuspended || status == UserStatusDisabled || status == UserStatusDeleted {
		rows, qerr := tx.Query(ctx, `
			UPDATE auth_sessions SET revoked_at = NOW(), revoked_reason = $2
			WHERE user_id = $1 AND revoked_at IS NULL
			RETURNING id
		`, targetID, reason)
		if qerr != nil {
			return AdminUserItem{}, qerr
		}
		for rows.Next() {
			var sid string
			if serr := rows.Scan(&sid); serr != nil {
				rows.Close()
				return AdminUserItem{}, serr
			}
			revokedSessionIDs = append(revokedSessionIDs, sid)
		}
		rows.Close()
		if rerr := rows.Err(); rerr != nil {
			return AdminUserItem{}, rerr
		}
	}

	// Update status and is_active inside the same transaction.
	isActive := status == UserStatusActive
	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET status = $1, is_active = $2, updated_at = NOW()
		WHERE id = $3
	`, status, isActive, targetID); err != nil {
		return AdminUserItem{}, err
	}

	// Audit-log in the same transaction.
	if s.auditRecorder != nil {
		eventType := EventAccountSuspended
		if status == UserStatusActive {
			eventType = EventAccountReactivated
		}
		if err := s.auditRecorder.RecordWithTx(ctx, tx, eventType, &targetID, &actorID, map[string]any{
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

	s.markSessionsRevoked(ctx, revokedSessionIDs...)

	return s.AdminGetUser(ctx, targetID)
}

// AdminChangeUserRole changes a user's role. Effective on the next request
// (role is re-read from DB per request in middleware). Audit-logged.
func (s *Service) AdminChangeUserRole(ctx context.Context, actorID, targetID, role string) (AdminUserItem, error) {
	if actorID == targetID {
		return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot modify your own role", nil)
	}

	if !IsValidRole(role) {
		return AdminUserItem{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid role", nil)
	}

	target, err := s.repo.FindUserByID(ctx, targetID)
	if err != nil {
		return AdminUserItem{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "target user not found", nil)
	}

	if target.Role == UserRoleAdmin && role != UserRoleAdmin {
		adminCount, cerr := s.repo.CountUsersByRole(ctx, UserRoleAdmin)
		if cerr != nil {
			return AdminUserItem{}, cerr
		}
		if adminCount <= 1 {
			return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot demote the last admin", nil)
		}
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
	revoked, err := s.repo.RevokeSession(ctx, sessionID, "user revoked")
	if err != nil {
		return err
	}
	if revoked {
		s.markSessionsRevoked(ctx, sessionID)
	}
	return nil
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
		ok, err := s.repo.RevokeSession(ctx, sess.ID, "user revoked all sessions")
		if err != nil {
			zap.L().Warn("failed to revoke session", zap.String("session_id", sess.ID), zap.Error(err))
			continue
		}
		if ok {
			s.markSessionsRevoked(ctx, sess.ID)
			revoked++
		}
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
		User:         s.buildAuthUser(ctx, user, nil),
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

func (s *Service) AdminUpdateUser(ctx context.Context, actorID, id string, req AdminUpdateUserRequest) (AdminUserItem, error) {
	if actorID != "" && actorID == id && (req.Role != nil || req.IsActive != nil) {
		return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot modify your own role or active status", nil)
	}

	target, err := s.repo.FindUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AdminUserItem{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "target user not found", nil)
		}
		return AdminUserItem{}, err
	}

	updates := make(map[string]any)
	if req.Role != nil {
		role := strings.TrimSpace(*req.Role)
		if !IsValidRole(role) {
			return AdminUserItem{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid role", nil)
		}
		if target.Role == UserRoleAdmin && role != UserRoleAdmin {
			adminCount, cerr := s.repo.CountUsersByRole(ctx, UserRoleAdmin)
			if cerr != nil {
				return AdminUserItem{}, cerr
			}
			if adminCount <= 1 {
				return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot demote the last admin", nil)
			}
		}
		updates["role"] = role
	}
	if req.IsActive != nil {
		if target.Role == UserRoleAdmin && !*req.IsActive {
			adminCount, cerr := s.repo.CountUsersByRole(ctx, UserRoleAdmin)
			if cerr != nil {
				return AdminUserItem{}, cerr
			}
			if adminCount <= 1 {
				return AdminUserItem{}, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot disable the last admin", nil)
			}
		}
		updates["is_active"] = *req.IsActive
		if *req.IsActive {
			updates["status"] = UserStatusActive
		} else {
			updates["status"] = UserStatusDisabled
		}
	}
	if req.EmailVerified != nil {
		updates["email_verified"] = *req.EmailVerified
	}

	if len(updates) > 0 {
		if err := s.repo.UpdateUser(ctx, id, updates); err != nil {
			return AdminUserItem{}, err
		}
	}

	if req.IsActive != nil && !*req.IsActive {
		if _, rerr := s.AdminRevokeAllSessionsForUser(ctx, id, "admin disabled user"); rerr != nil {
			zap.L().Warn("failed to revoke sessions on admin disable", zap.String("user_id", id), zap.Error(rerr))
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
	if req.AvatarURL != nil {
		avatar := strings.TrimSpace(*req.AvatarURL)
		if avatar != "" {
			isPreset := strings.HasPrefix(avatar, "/assets/avatars/") && !strings.Contains(avatar, "..")
			isHTTP := strings.HasPrefix(avatar, "https://") || strings.HasPrefix(avatar, "http://")
			if !isPreset && !isHTTP {
				return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid avatar url", nil)
			}
		}
		updates["avatar_url"] = avatar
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
	user.AvatarURL = s.ResolveUserAvatar(ctx, user.AvatarURL)
	return &user, nil
}

func (s *Service) GetPublicProfileResponse(ctx context.Context, id, viewerID string) (PublicProfileResponse, error) {
	user, err := s.repo.FindPublicUser(ctx, id)
	if err != nil {
		return PublicProfileResponse{}, err
	}
	stats := s.fetchProfileStats(ctx, id, viewerID)
	avatarURL := s.ResolveUserAvatar(ctx, user.AvatarURL)
	var currentTrack *CurrentTrackSummary
	if stats.CurrentTrack != nil {
		ct := *stats.CurrentTrack
		if s.storage != nil {
			ct.CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, ct.CoverKey, ct.CoverURL)
		}
		currentTrack = &ct
	}
	return PublicProfileResponse{
		ID:             user.ID,
		Username:       user.Username,
		DisplayName:    user.DisplayName,
		FullName:       user.DisplayName,
		AvatarURL:      avatarURL,
		FollowerCount:  stats.FollowerCount,
		FollowingCount: stats.FollowingCount,
		LikedCount:     stats.LikedCount,
		PlaylistCount:  stats.PlaylistCount,
		CurrentTrack:   currentTrack,
		CreatedAt:      user.CreatedAt,
		UpdatedAt:      user.UpdatedAt,
	}, nil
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
		Phone:         user.Phone,
		Username:      user.Username,
		DisplayName:   user.DisplayName,
		Role:          user.Role,
		Status:        user.Status,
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
		ID:            user.ID,
		Phone:         phone,
		Username:      user.Username,
		DisplayName:   user.DisplayName,
		DisplayNameSN: user.DisplayName,
		AvatarURL:     user.AvatarURL,
		AvatarURLSN:   user.AvatarURL,
		Role:          user.Role,
	}
}
