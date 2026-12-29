package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"net/http"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RepositoryInterface interface {
	CreateUser(ctx context.Context, user User) (User, error)
	FindUserByEmailOrUsername(ctx context.Context, value string) (User, error)
	FindUserByID(ctx context.Context, id string) (User, error)
	FindUserByPhone(ctx context.Context, phone string) (User, error)
	FindPublicUser(ctx context.Context, id string) (User, error)
	CreateUserWithPhone(ctx context.Context, user User) (User, error)
	CreateSession(ctx context.Context, userID string, refreshToken string, userAgent *string, ipAddress *string, expiresAt time.Time) (string, error)
	FindValidSessionByRefreshToken(ctx context.Context, refreshToken string) (AuthSession, error)
	RevokeSessionByRefreshToken(ctx context.Context, refreshToken string) (string, error)
	RevokeSessionByID(ctx context.Context, sessionID string) (bool, error)
	RotateSession(ctx context.Context, sessionID string, newRefreshToken string, userAgent *string, ipAddress *string, expiresAt time.Time) (string, bool, error)
	CreateSessionWithFamily(ctx context.Context, userID, refreshToken, deviceID, deviceName, platform, userAgent, ip, maskedIP string, expiresAt time.Time, tokenFamilyID *string) (string, error)
	FindSessionByID(ctx context.Context, sessionID string) (AuthSession, error)
	FindSessionByRefreshTokenAny(ctx context.Context, refreshToken string) (AuthSession, error)
	RevokeSession(ctx context.Context, sessionID string, reason string) (bool, error)
	RevokeAllSessionsForUser(ctx context.Context, userID string, reason string) ([]string, error)
	RevokeTokenFamily(ctx context.Context, tokenFamilyID string, reason string) ([]string, error)
	UpdateLastUsed(ctx context.Context, sessionID string) error
	ListSessionsForUser(ctx context.Context, userID string) ([]AuthSession, error)
	CountActiveSessions(ctx context.Context, userID string) (int, error)
	MarkSessionReplaced(ctx context.Context, sessionID string, replacedBy string) error
	ListUsers(ctx context.Context, params ListUsersParams) ([]User, int, error)
	UpdateUser(ctx context.Context, id string, updates map[string]any) error
	UpdateUserStatus(ctx context.Context, id string, status string, reason string) error
	CountUsersByRole(ctx context.Context, role string) (int, error)
	UpdatePassword(ctx context.Context, id string, passwordHash string) error
	DeleteUser(ctx context.Context, id string) error
	BeginTx(ctx context.Context) (pgx.Tx, error)
	ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, limit int) ([]AuditLogEntry, int, error)
}

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (r *Repository) CreateUser(ctx context.Context, user User) (User, error) {
	query := `
		INSERT INTO users (email, username, display_name, password_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
	`

	var created User

	err := r.db.QueryRow(ctx, query,
		user.Email,
		user.Username,
		user.DisplayName,
		user.PasswordHash,
	).Scan(
		&created.ID,
		&created.Email,
		&created.Username,
		&created.DisplayName,
		&created.PasswordHash,
		&created.AvatarURL,
		&created.Role,
		&created.IsActive,
		&created.EmailVerifiedAt,
		&created.Phone,
		&created.PhoneVerifiedAt,
		&created.Status,
		&created.CreatedAt,
		&created.UpdatedAt,
	)

	if err != nil {
		if isUniqueViolation(err) {
			return User{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "email or username already exists", nil)
		}

		return User{}, err
	}

	return created, nil
}

func (r *Repository) FindUserByEmailOrUsername(ctx context.Context, value string) (User, error) {
	query := `
		SELECT id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
		FROM users
		WHERE email = $1 OR username = $1
		LIMIT 1
	`

	return r.scanUser(r.db.QueryRow(ctx, query, value))
}

func (r *Repository) FindUserByID(ctx context.Context, id string) (User, error) {
	query := `
		SELECT id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
		FROM users
		WHERE id = $1
		LIMIT 1
	`

	return r.scanUser(r.db.QueryRow(ctx, query, id))
}

// FindUserByPhone returns the user with the given phone number, or
// pgx.ErrNoRows when no user has that phone.
func (r *Repository) FindUserByPhone(ctx context.Context, phone string) (User, error) {
	query := `
		SELECT id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
		FROM users
		WHERE phone = $1
		LIMIT 1
	`
	return r.scanUser(r.db.QueryRow(ctx, query, phone))
}

// CreateUserWithPhone creates a new phone-only user with NULL email and
// password_hash (avoiding unique-constraint collisions on empty email strings).
// Returns ErrUsernameTaken on username conflicts and ErrPhoneAlreadyRegistered
// on phone conflicts.
func (r *Repository) CreateUserWithPhone(ctx context.Context, user User) (User, error) {
	phone := ""
	if user.Phone != nil {
		phone = *user.Phone
	}
	username := strings.ToLower(strings.TrimSpace(user.Username))
	if username == "" {
		username = "user_" + phone
	}
	displayName := strings.TrimSpace(user.DisplayName)
	if displayName == "" {
		displayName = username
	}
	role := strings.TrimSpace(user.Role)
	if role == "" || role == "user" {
		role = UserRoleListener
	}
	query := `
		INSERT INTO users (phone, email, username, display_name, password_hash, phone_verified_at, status, role)
		VALUES ($1, NULL, $2, $3, NULL, NOW(), 'active', $4)
		RETURNING id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
	`

	created, err := r.scanUser(r.db.QueryRow(ctx, query, phone, username, displayName, role))
	if err == nil {
		return created, nil
	}
	if isUniqueViolation(err) {
		constraint := uniqueViolationConstraint(err)
		switch {
		case strings.Contains(constraint, "username"):
			return User{}, ErrUsernameTaken()
		case strings.Contains(constraint, "phone"):
			return User{}, ErrPhoneAlreadyRegistered()
		default:
			return User{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "account already exists", nil)
		}
	}
	return User{}, err
}

// BeginTx starts a new database transaction.
func (r *Repository) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.db.Begin(ctx)
}

func (r *Repository) CreateSession(
	ctx context.Context,
	userID string,
	refreshToken string,
	userAgent *string,
	ipAddress *string,
	expiresAt time.Time,
) (string, error) {
	sessionID := uuid.NewString()
	query := `
		INSERT INTO auth_sessions (id, user_id, refresh_token_hash, user_agent, ip_address, expires_at, token_family_id)
		VALUES ($1, $2, $3, $4, $5, $6, $1)
	`

	_, err := r.db.Exec(ctx, query,
		sessionID,
		userID,
		HashToken(refreshToken),
		userAgent,
		ipAddress,
		expiresAt,
	)
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

func (r *Repository) FindValidSessionByRefreshToken(ctx context.Context, refreshToken string) (AuthSession, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, user_agent, ip_address, expires_at, revoked_at, created_at
		FROM auth_sessions
		WHERE refresh_token_hash = $1
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
		LIMIT 1
	`

	var session AuthSession

	err := r.db.QueryRow(ctx, query, HashToken(refreshToken)).Scan(
		&session.ID,
		&session.UserID,
		&session.RefreshTokenHash,
		&session.UserAgent,
		&session.IPAddress,
		&session.ExpiresAt,
		&session.RevokedAt,
		&session.CreatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return AuthSession{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid refresh token", nil)
	}

	if err != nil {
		return AuthSession{}, err
	}

	return session, nil
}

func (r *Repository) RevokeSessionByRefreshToken(ctx context.Context, refreshToken string) (string, error) {
	query := `
		UPDATE auth_sessions
		SET revoked_at = NOW(), revoked_reason = COALESCE(revoked_reason, 'logout')
		WHERE refresh_token_hash = $1
		  AND revoked_at IS NULL
		RETURNING id
	`

	var sessionID string
	err := r.db.QueryRow(ctx, query, HashToken(refreshToken)).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

func (r *Repository) RevokeSessionByID(ctx context.Context, sessionID string) (bool, error) {
	query := `
		UPDATE auth_sessions
		SET revoked_at = NOW()
		WHERE id = $1
		  AND revoked_at IS NULL
	`

	tag, err := r.db.Exec(ctx, query, sessionID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// RotateSession atomically locks and revokes the old session, creates its
// successor within the same token family, and records replaced_by in a single
// transaction. Returns rotated=false if the session was already revoked or expired.
func (r *Repository) RotateSession(
	ctx context.Context,
	sessionID string,
	newRefreshToken string,
	userAgent *string,
	ipAddress *string,
	expiresAt time.Time,
) (newSessionID string, rotated bool, err error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the old session row so concurrent refreshes serialize cleanly.
	var userID, familyID string
	err = tx.QueryRow(ctx, `
		SELECT user_id, COALESCE(token_family_id, id)
		FROM auth_sessions
		WHERE id = $1
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
		FOR UPDATE
	`, sessionID).Scan(&userID, &familyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}

	// Insert the successor session first so the replaced_by FK is satisfied.
	newSessionID = uuid.NewString()
	_, err = tx.Exec(ctx, `
		INSERT INTO auth_sessions (id, user_id, refresh_token_hash, user_agent, ip_address, expires_at, token_family_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, newSessionID, userID, HashToken(newRefreshToken), userAgent, ipAddress, expiresAt, familyID)
	if err != nil {
		return "", false, err
	}

	// Mark the old session revoked and linked to its successor.
	_, err = tx.Exec(ctx, `
		UPDATE auth_sessions
		SET revoked_at = NOW(),
		    revoked_reason = 'rotated',
		    replaced_by = $2,
		    token_family_id = COALESCE(token_family_id, $3)
		WHERE id = $1
	`, sessionID, newSessionID, familyID)
	if err != nil {
		return "", false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	return newSessionID, true, nil
}

func scanSession(row pgx.Row) (AuthSession, error) {
	var s AuthSession
	var tokenFamilyID, replacedBy *string
	err := row.Scan(
		&s.ID,
		&s.UserID,
		&s.RefreshTokenHash,
		&s.UserAgent,
		&s.IPAddress,
		&s.MaskedIP,
		&s.DeviceID,
		&s.DeviceName,
		&s.Platform,
		&s.ExpiresAt,
		&s.LastUsedAt,
		&s.RevokedAt,
		&s.RevokedReason,
		&s.CreatedAt,
		&tokenFamilyID,
		&replacedBy,
	)
	if err != nil {
		return AuthSession{}, err
	}
	s.TokenFamilyID = tokenFamilyID
	s.ReplacedBy = replacedBy
	return s, nil
}

// CreateSessionWithFamily inserts a new session with device metadata and an
// optional token family ID. Returns the new session ID.
func (r *Repository) CreateSessionWithFamily(
	ctx context.Context,
	userID, refreshToken, deviceID, deviceName, platform, userAgent, ip, maskedIP string,
	expiresAt time.Time,
	tokenFamilyID *string,
) (string, error) {
	var familyID interface{}
	if tokenFamilyID != nil {
		familyID = *tokenFamilyID
	}

	var sessionID string
	err := r.db.QueryRow(ctx, `
		INSERT INTO auth_sessions
			(user_id, refresh_token_hash, device_id, device_name, platform, user_agent, ip, masked_ip, expires_at, token_family_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, userID, HashToken(refreshToken), deviceID, deviceName, platform, userAgent, ip, maskedIP, expiresAt, familyID).Scan(&sessionID)
	if err != nil {
		return "", err
	}
	return sessionID, nil
}

// FindSessionByID returns a session by its ID, or pgx.ErrNoRows when absent.
func (r *Repository) FindSessionByID(ctx context.Context, sessionID string) (AuthSession, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, user_agent, ip_address, masked_ip,
		       device_id, device_name, platform, expires_at, last_used_at,
		       revoked_at, revoked_reason, created_at, token_family_id, replaced_by
		FROM auth_sessions
		WHERE id = $1
		LIMIT 1
	`
	return scanSession(r.db.QueryRow(ctx, query, sessionID))
}

// RevokeSession marks a session revoked with an optional reason.
func (r *Repository) RevokeSession(ctx context.Context, sessionID string, reason string) (bool, error) {
	query := `
		UPDATE auth_sessions
		SET revoked_at = NOW(), revoked_reason = $2
		WHERE id = $1
		  AND revoked_at IS NULL
	`
	tag, err := r.db.Exec(ctx, query, sessionID, reason)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// RevokeAllSessionsForUser revokes all active sessions for a user and returns
// the revoked session IDs so callers can propagate them to Redis.
func (r *Repository) RevokeAllSessionsForUser(ctx context.Context, userID string, reason string) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		UPDATE auth_sessions
		SET revoked_at = NOW(), revoked_reason = $2
		WHERE user_id = $1
		  AND revoked_at IS NULL
		RETURNING id
	`, userID, reason)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RevokeTokenFamily revokes all sessions in a token family (used on refresh
// token reuse detection) and returns the revoked session IDs.
func (r *Repository) RevokeTokenFamily(ctx context.Context, tokenFamilyID string, reason string) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		UPDATE auth_sessions
		SET revoked_at = NOW(), revoked_reason = $2
		WHERE token_family_id = $1
		  AND revoked_at IS NULL
		RETURNING id
	`, tokenFamilyID, reason)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// UpdateLastUsed updates the last_used_at timestamp for a session.
func (r *Repository) UpdateLastUsed(ctx context.Context, sessionID string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE auth_sessions
		SET last_used_at = NOW()
		WHERE id = $1
	`, sessionID)
	return err
}

// ListSessionsForUser returns all active (non-revoked, non-expired) sessions
// for a user, most recently used first.
func (r *Repository) ListSessionsForUser(ctx context.Context, userID string) ([]AuthSession, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, user_agent, ip_address, masked_ip,
		       device_id, device_name, platform, expires_at, last_used_at,
		       revoked_at, revoked_reason, created_at, token_family_id, replaced_by
		FROM auth_sessions
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
		ORDER BY COALESCE(last_used_at, created_at) DESC
	`
	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []AuthSession
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

// CountActiveSessions returns the number of active sessions for a user.
func (r *Repository) CountActiveSessions(ctx context.Context, userID string) (int, error) {
	var count int
	err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM auth_sessions
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
	`, userID).Scan(&count)
	return count, err
}

// MarkSessionReplaced marks a session as replaced by another (used in refresh
// rotation with grace window for concurrent tabs).
func (r *Repository) MarkSessionReplaced(ctx context.Context, sessionID string, replacedBy string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE auth_sessions
		SET replaced_by = $2
		WHERE id = $1
	`, sessionID, replacedBy)
	return err
}

// FindSessionByRefreshTokenAny finds a session by refresh token hash
// regardless of revocation/expiry state. Used for reuse-detection grace
// window handling.
func (r *Repository) FindSessionByRefreshTokenAny(ctx context.Context, refreshToken string) (AuthSession, error) {
	query := `
		SELECT id, user_id, refresh_token_hash, user_agent, ip_address, masked_ip,
		       device_id, device_name, platform, expires_at, last_used_at,
		       revoked_at, revoked_reason, created_at, token_family_id, replaced_by
		FROM auth_sessions
		WHERE refresh_token_hash = $1
		LIMIT 1
	`
	return scanSession(r.db.QueryRow(ctx, query, HashToken(refreshToken)))
}

// RevokeSessionByIDRevokedReason is an alias for RevokeSession kept for
// call-site clarity.

func (r *Repository) scanUser(row pgx.Row) (User, error) {
	var user User
	var email sql.NullString
	var passwordHash sql.NullString

	err := row.Scan(
		&user.ID,
		&email,
		&user.Username,
		&user.DisplayName,
		&passwordHash,
		&user.AvatarURL,
		&user.Role,
		&user.IsActive,
		&user.EmailVerifiedAt,
		&user.Phone,
		&user.PhoneVerifiedAt,
		&user.Status,
		&user.CreatedAt,
		&user.UpdatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, pgx.ErrNoRows
	}

	if err != nil {
		return User{}, err
	}

	user.Email = email.String
	user.PasswordHash = passwordHash.String

	return user, nil
}
func (r *Repository) FindPublicUser(ctx context.Context, id string) (User, error) {
	query := `
		SELECT id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
		FROM users
		WHERE id = $1 AND is_active = true
		LIMIT 1
	`

	return r.scanUser(r.db.QueryRow(ctx, query, id))
}

// GetUserProfileStats returns follower/following/liked/playlist counts and the
// user's active listening track (respecting the 10-minute freshness window and
// public/followers/private visibility for viewerID).
func (r *Repository) GetUserProfileStats(ctx context.Context, userID, viewerID string) (UserProfileStats, error) {
	var stats UserProfileStats
	var viewerArg any
	if strings.TrimSpace(viewerID) != "" {
		if _, err := uuid.Parse(viewerID); err == nil {
			viewerArg = viewerID
		}
	}

	err := r.db.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM user_follows WHERE followee_id = $1::uuid),
			(SELECT COUNT(*) FROM user_follows WHERE follower_id = $1::uuid),
			(SELECT COUNT(*) FROM liked_tracks WHERE user_id = $1::uuid),
			(SELECT COUNT(*) FROM playlists WHERE user_id = $1::uuid AND ($2::uuid = $1::uuid OR is_public = TRUE))
	`, userID, viewerArg).Scan(
		&stats.FollowerCount,
		&stats.FollowingCount,
		&stats.LikedCount,
		&stats.PlaylistCount,
	)
	if err != nil {
		return UserProfileStats{}, err
	}

	// Best-effort lookup of currently playing track from user_music_status.
	var ct CurrentTrackSummary
	var updatedAt sql.NullTime
	statusErr := r.db.QueryRow(ctx, `
		SELECT
			t.id::text,
			t.title,
			t.artist_id::text,
			ar.name,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')),
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')),
			ums.updated_at
		FROM user_music_status ums
		JOIN tracks t ON t.id = ums.current_track_id
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		WHERE ums.user_id = $1::uuid
		  AND ums.current_track_id IS NOT NULL
		  AND ums.updated_at >= NOW() - INTERVAL '10 minutes'
		  AND (
			$2::uuid = $1::uuid
			OR ums.visibility = 'public'
			OR (
				ums.visibility = 'followers'
				AND $2::uuid IS NOT NULL
				AND EXISTS(
					SELECT 1 FROM user_follows uf
					WHERE uf.follower_id = $2::uuid AND uf.followee_id = $1::uuid
				)
			)
		  )
		LIMIT 1
	`, userID, viewerArg).Scan(
		&ct.ID,
		&ct.Title,
		&ct.ArtistID,
		&ct.ArtistName,
		&ct.CoverURL,
		&ct.CoverKey,
		&updatedAt,
	)
	if statusErr == nil && ct.ID != "" {
		if updatedAt.Valid {
			ct.UpdatedAt = updatedAt.Time
		}
		stats.CurrentTrack = &ct
	}

	return stats, nil
}

func (r *Repository) ListUsers(ctx context.Context, params ListUsersParams) ([]User, int, error) {
	where := "WHERE 1=1"
	args := make([]any, 0)
	argIdx := 1

	if params.Search != "" {
		where += fmt.Sprintf(" AND (COALESCE(email, '') ILIKE $%d OR COALESCE(phone, '') ILIKE $%d OR username ILIKE $%d OR display_name ILIKE $%d)", argIdx, argIdx, argIdx, argIdx)
		args = append(args, "%"+params.Search+"%")
		argIdx++
	}
	if params.Role != "" {
		where += fmt.Sprintf(" AND role = $%d", argIdx)
		args = append(args, params.Role)
		argIdx++
	}
	if params.IsActive != nil {
		where += fmt.Sprintf(" AND is_active = $%d", argIdx)
		args = append(args, *params.IsActive)
		argIdx++
	}

	var countQuery = "SELECT COUNT(*) FROM users " + where
	var total int
	err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	orderBy := "created_at DESC"
	sortByMap := map[string]string{
		"display_name": "display_name",
		"email":        "email",
		"username":     "username",
		"role":         "role",
		"is_active":    "is_active",
		"created_at":   "created_at",
	}
	if col, ok := sortByMap[params.SortBy]; ok {
		order := "DESC"
		if params.SortOrder == "asc" || params.SortOrder == "ASC" {
			order = "ASC"
		}
		orderBy = col + " " + order
	}

	offset := (params.Page - 1) * params.PageSize
	limit := params.PageSize

	query := fmt.Sprintf(`
		SELECT id, email, username, display_name, password_hash, avatar_url, role, is_active, email_verified_at, phone, phone_verified_at, status, created_at, updated_at
		FROM users %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, where, orderBy, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]User, 0)
	for rows.Next() {
		user, err := r.scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// allowedUserUpdateColumns is the strict whitelist of column names that can be
// dynamically referenced in UPDATE SET clauses. Any key not in this map is
// rejected to prevent SQL injection via uncontrolled column names.
var allowedUserUpdateColumns = map[string]string{
	"role":              "role",
	"is_active":         "is_active",
	"status":            "status",
	"email_verified":    "email_verified_at",
	"display_name":      "display_name",
	"username":          "username",
	"email":             "email",
	"phone":             "phone",
	"phone_verified_at": "phone_verified_at",
	"avatar_url":        "avatar_url",
	"bio":               "bio",
	"preferences":       "preferences",
}

func (r *Repository) UpdateUser(ctx context.Context, id string, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}

	setClauses := make([]string, 0, len(updates))
	args := make([]any, 0, len(updates)+1)
	argIdx := 1

	for key, value := range updates {
		col, ok := allowedUserUpdateColumns[key]
		if !ok {
			// Reject unknown keys instead of interpolating them raw (SQL injection prevention)
			return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "unknown user field: "+key, map[string]string{
				"field":   key,
				"allowed": "role, is_active, email_verified, display_name, username, email, avatar_url",
			})
		}

		// Handle email_verified as a special boolean→SET NULL logic
		if key == "email_verified" {
			if b, ok := value.(bool); ok && b {
				setClauses = append(setClauses, "email_verified_at = NOW()")
				continue
			}
			// Set to NULL when false
			setClauses = append(setClauses, fmt.Sprintf("email_verified_at = $%d", argIdx))
			args = append(args, nil)
			argIdx++
			continue
		}

		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, value)
		argIdx++
	}

	if len(setClauses) == 0 {
		return nil
	}

	query := fmt.Sprintf("UPDATE users SET %s WHERE id = $%d", strings.Join(setClauses, ", "), argIdx)
	args = append(args, id)

	_, err := r.db.Exec(ctx, query, args...)
	if err != nil {
		if isUniqueViolation(err) {
			constraint := uniqueViolationConstraint(err)
			switch {
			case strings.Contains(constraint, "phone"):
				return ErrPhoneAlreadyRegistered()
			case strings.Contains(constraint, "username"):
				return ErrUsernameTaken()
			default:
				return apperrors.New(http.StatusConflict, apperrors.CodeConflict, "user field conflict", nil)
			}
		}
		return err
	}
	return nil
}

// UpdateUserStatus sets the user's account status and keeps is_active in sync.
// Status transitions: active <-> suspended/disabled/deleted.
// is_active is true only when status == 'active'; otherwise false.
func (r *Repository) UpdateUserStatus(ctx context.Context, id string, status string, reason string) error {
	isActive := status == UserStatusActive
	_, err := r.db.Exec(ctx, `
		UPDATE users
		SET status = $1, is_active = $2, updated_at = NOW()
		WHERE id = $3
	`, status, isActive, id)
	return err
}

func (r *Repository) UpdatePassword(ctx context.Context, id, passwordHash string) error {
	query := `UPDATE users SET password_hash = $1 WHERE id = $2`
	_, err := r.db.Exec(ctx, query, passwordHash, id)
	return err
}

func (r *Repository) DeleteUser(ctx context.Context, id string) error {
	query := `DELETE FROM users WHERE id = $1`
	_, err := r.db.Exec(ctx, query, id)
	return err
}

func (r *Repository) CountUsersByRole(ctx context.Context, role string) (int, error) {
	var count int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = $1`, role).Scan(&count)
	return count, err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}

	return false
}

func uniqueViolationConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.ToLower(pgErr.ConstraintName)
	}
	return ""
}

// ListAuditLogs returns paginated audit log entries with optional filters.
func (r *Repository) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, limit int) ([]AuditLogEntry, int, error) {
	where := "WHERE 1=1"
	args := make([]any, 0)
	argIdx := 1

	if userID != "" {
		where += fmt.Sprintf(" AND user_id = $%d", argIdx)
		args = append(args, userID)
		argIdx++
	}
	if actorID != "" {
		where += fmt.Sprintf(" AND actor_id = $%d", argIdx)
		args = append(args, actorID)
		argIdx++
	}
	if eventType != "" {
		where += fmt.Sprintf(" AND event_type = $%d", argIdx)
		args = append(args, eventType)
		argIdx++
	}

	// Total count.
	var total int
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM audit_logs %s", where)
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// Fetch page.
	args = append(args, limit, offset)
	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT id, user_id, actor_id, event_type, ip, user_agent, metadata, created_at
		FROM audit_logs %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, argIdx, argIdx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]AuditLogEntry, 0)
	for rows.Next() {
		var e AuditLogEntry
		var userIDPtr, actorIDPtr *string
		var metadata []byte
		if err := rows.Scan(&e.ID, &userIDPtr, &actorIDPtr, &e.EventType, &e.IP, &e.UserAgent, &metadata, &e.CreatedAt); err != nil {
			return nil, 0, err
		}
		e.UserID = userIDPtr
		e.ActorID = actorIDPtr
		if len(metadata) > 0 {
			if err := json.Unmarshal(metadata, &e.Metadata); err != nil {
				e.Metadata = nil
			}
		}
		items = append(items, e)
	}
	return items, total, rows.Err()
}
