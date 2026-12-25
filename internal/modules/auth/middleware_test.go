package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockUserRepo implements RepositoryInterface with configurable hooks.
type mockUserRepo struct {
	findUser func(ctx context.Context, id string) (User, error)
}

func (m *mockUserRepo) FindUserByID(ctx context.Context, id string) (User, error) {
	return m.findUser(ctx, id)
}

func (m *mockUserRepo) CreateUser(ctx context.Context, user User) (User, error) {
	return User{}, apperrors.New(http.StatusNotImplemented, "not_implemented", "not implemented", nil)
}
func (m *mockUserRepo) FindUserByEmailOrUsername(ctx context.Context, value string) (User, error) {
	return User{}, apperrors.New(http.StatusNotFound, "not_found", "not found", nil)
}
func (m *mockUserRepo) FindPublicUser(ctx context.Context, id string) (User, error) {
	return User{}, apperrors.New(http.StatusNotFound, "not_found", "not found", nil)
}
func (m *mockUserRepo) CreateSession(ctx context.Context, userID string, refreshToken string, userAgent *string, ipAddress *string, expiresAt time.Time) (string, error) {
	return "sess-mock", nil
}
func (m *mockUserRepo) FindValidSessionByRefreshToken(ctx context.Context, refreshToken string) (AuthSession, error) {
	return AuthSession{}, apperrors.New(http.StatusUnauthorized, "unauthorized", "unauthorized", nil)
}
func (m *mockUserRepo) RevokeSessionByRefreshToken(ctx context.Context, refreshToken string) (string, error) {
	return "", nil
}
func (m *mockUserRepo) RevokeSessionByID(ctx context.Context, sessionID string) (bool, error) {
	return false, nil
}
func (m *mockUserRepo) RotateSession(ctx context.Context, sessionID string, newRefreshToken string, userAgent *string, ipAddress *string, expiresAt time.Time) (string, bool, error) {
	return "sess-mock-new", true, nil
}
func (m *mockUserRepo) ListUsers(ctx context.Context, params ListUsersParams) ([]User, int, error) {
	return nil, 0, nil
}
func (m *mockUserRepo) UpdateUser(ctx context.Context, id string, updates map[string]any) error {
	return nil
}
func (m *mockUserRepo) UpdateUserStatus(ctx context.Context, id string, status string, reason string) error {
	return nil
}
func (m *mockUserRepo) CountUsersByRole(ctx context.Context, role string) (int, error) {
	return 0, nil
}
func (m *mockUserRepo) UpdatePassword(ctx context.Context, id string, passwordHash string) error {
	return nil
}
func (m *mockUserRepo) DeleteUser(ctx context.Context, id string) error {
	return nil
}
func (m *mockUserRepo) FindUserByPhone(ctx context.Context, phone string) (User, error) {
	return User{}, apperrors.New(http.StatusNotFound, "not_found", "not found", nil)
}
func (m *mockUserRepo) CreateUserWithPhone(ctx context.Context, user User) (User, error) {
	return User{}, apperrors.New(http.StatusNotImplemented, "not_implemented", "not implemented", nil)
}
func (m *mockUserRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return nil, apperrors.New(http.StatusNotImplemented, "not_implemented", "not implemented", nil)
}
func (m *mockUserRepo) CreateSessionWithFamily(ctx context.Context, userID, refreshToken, deviceID, deviceName, platform, userAgent, ip, maskedIP string, expiresAt time.Time, tokenFamilyID *string) (string, error) {
	return "", nil
}
func (m *mockUserRepo) FindSessionByID(ctx context.Context, sessionID string) (AuthSession, error) {
	return AuthSession{}, apperrors.New(http.StatusNotFound, "not_found", "not found", nil)
}
func (m *mockUserRepo) RevokeSession(ctx context.Context, sessionID string, reason string) (bool, error) {
	return false, nil
}
func (m *mockUserRepo) RevokeAllSessionsForUser(ctx context.Context, userID string, reason string) ([]string, error) {
	return nil, nil
}
func (m *mockUserRepo) RevokeTokenFamily(ctx context.Context, tokenFamilyID string, reason string) ([]string, error) {
	return nil, nil
}
func (m *mockUserRepo) UpdateLastUsed(ctx context.Context, sessionID string) error {
	return nil
}
func (m *mockUserRepo) ListSessionsForUser(ctx context.Context, userID string) ([]AuthSession, error) {
	return nil, nil
}
func (m *mockUserRepo) CountActiveSessions(ctx context.Context, userID string) (int, error) {
	return 0, nil
}
func (m *mockUserRepo) MarkSessionReplaced(ctx context.Context, sessionID string, replacedBy string) error {
	return nil
}
func (m *mockUserRepo) FindSessionByRefreshTokenAny(ctx context.Context, refreshToken string) (AuthSession, error) {
	return AuthSession{}, apperrors.New(http.StatusNotFound, "not_found", "not found", nil)
}
func (m *mockUserRepo) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, limit int) ([]AuditLogEntry, int, error) {
	return nil, 0, nil
}

func newTestTokenManager() *TokenManager {
	return NewTokenManager(
		"test-access-secret-that-is-at-least-32-bytes",
		"test-refresh-secret-that-is-at-least-32-byte",
		time.Hour,
		24*time.Hour,
	)
}

func decodeErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	assert.False(t, resp.Success)
	return resp.Code
}

func TestAuthMiddleware_RejectsInactiveAndNonActiveStatuses(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		status   string
		isActive bool
		wantCode string
	}{
		{name: "suspended", status: UserStatusSuspended, isActive: true, wantCode: string(CodeAccountSuspended)},
		{name: "suspended and inactive", status: UserStatusSuspended, isActive: false, wantCode: string(CodeAccountSuspended)},
		{name: "disabled", status: UserStatusDisabled, isActive: true, wantCode: string(CodeAccountDisabled)},
		{name: "deleted", status: UserStatusDeleted, isActive: true, wantCode: string(CodeAccountDisabled)},
		{name: "empty status", status: "", isActive: true, wantCode: string(CodeAccountDisabled)},
		{name: "active status but inactive flag", status: UserStatusActive, isActive: false, wantCode: string(CodeAccountDisabled)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tm := newTestTokenManager()
			token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Email: "a@b.c", Role: UserRoleAdmin}, "sess-1")
			require.NoError(t, err)

			repo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
				return User{ID: id, Email: "a@b.c", Role: UserRoleAdmin, Status: tt.status, IsActive: tt.isActive}, nil
			}}

			r := gin.New()
			r.Use(AuthMiddleware(tm, repo, nil, nil))
			r.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
			assert.Equal(t, tt.wantCode, decodeErrorCode(t, rec.Body.Bytes()))
		})
	}
}

func TestAuthMiddleware_UsesDBRoleNotJWTClaim(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	tm := newTestTokenManager()
	// JWT claims "admin", but DB role was demoted to "listener".
	token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Email: "a@b.c", Role: UserRoleAdmin}, "sess-1")
	require.NoError(t, err)

	repo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
		return User{ID: id, Email: "a@b.c", Role: UserRoleListener, Status: UserStatusActive, IsActive: true}, nil
	}}

	hierarchyLevels := map[string]int{UserRoleAdmin: 100, UserRoleListener: 10}
	fetch := func(_ context.Context, role string) (int, error) {
		return hierarchyLevels[role], nil
	}

	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil, fetch))
	r.GET("/protected", func(c *gin.Context) {
		assert.Equal(t, UserRoleListener, UserRoleFromContext(c))
		assert.Equal(t, 10, UserHierarchyLevelFromContext(c))
		assert.Equal(t, "sess-1", c.GetString("current_session_id"))
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestAuthMiddleware_RejectsUnknownUser(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	tm := newTestTokenManager()
	token, _, err := tm.GenerateAccessToken(User{ID: "missing", Role: UserRoleAdmin}, "sess-1")
	require.NoError(t, err)

	repo := &mockUserRepo{findUser: func(_ context.Context, _ string) (User, error) {
		return User{}, apperrors.New(http.StatusNotFound, "not_found", "user not found", nil)
	}}

	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil))
	r.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAuthMiddleware_FailClosedBlocklistAndSessionChecks(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	activeRepo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
		return User{ID: id, Role: UserRoleListener, Status: UserStatusActive, IsActive: true}, nil
	}}

	tests := []struct {
		name           string
		sessionID      string
		blocklist      BlocklistChecker
		sessionRevoked SessionRevokedChecker
		wantStatus     int
	}{
		{
			name:       "blocklisted jti returns 401",
			sessionID:  "sess-1",
			blocklist:  func(_ context.Context, _ string) (bool, error) { return true, nil },
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "blocklist error fails closed with 503",
			sessionID:  "sess-1",
			blocklist:  func(_ context.Context, _ string) (bool, error) { return false, errors.New("redis down") },
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:           "revoked session returns 401",
			sessionID:      "sess-revoked",
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return true, nil },
			wantStatus:     http.StatusUnauthorized,
		},
		{
			name:           "session checker error fails closed with 503",
			sessionID:      "sess-1",
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return false, errors.New("db down") },
			wantStatus:     http.StatusServiceUnavailable,
		},
		{
			name:           "empty sid with sessionRevoked checker returns 401",
			sessionID:      "",
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return false, nil },
			wantStatus:     http.StatusUnauthorized,
		},
		{
			name:           "valid non-blocked non-revoked token returns 200",
			sessionID:      "sess-ok",
			blocklist:      func(_ context.Context, _ string) (bool, error) { return false, nil },
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return false, nil },
			wantStatus:     http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tm := newTestTokenManager()
			token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Role: UserRoleListener}, tt.sessionID)
			require.NoError(t, err)

			r := gin.New()
			r.Use(AuthMiddleware(tm, activeRepo, tt.blocklist, tt.sessionRevoked))
			r.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

func TestAuthMiddleware_QueryTokenFallback(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	tm := newTestTokenManager()
	token, _, err := tm.GenerateAccessToken(User{ID: "u-stream", Role: UserRoleListener}, "sess-stream")
	require.NoError(t, err)

	repo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
		return User{ID: id, Role: UserRoleListener, Status: UserStatusActive, IsActive: true}, nil
	}}

	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil))
	r.GET("/stream", func(c *gin.Context) {
		assert.Equal(t, "u-stream", UserIDFromContext(c))
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/stream?token="+token, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestOptionalAuthMiddleware(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	hierarchy := map[string]int{UserRoleAdmin: 100, UserRoleListener: 10}
	fetch := func(_ context.Context, role string) (int, error) {
		lvl, ok := hierarchy[role]
		if !ok {
			return 0, errors.New("not found")
		}
		return lvl, nil
	}

	tests := []struct {
		name           string
		useQueryToken  bool
		omitToken      bool
		sessionID      string
		dbUser         *User
		dbErr          error
		blocklist      BlocklistChecker
		sessionRevoked SessionRevokedChecker
		wantUserID     string
		wantRole       string
		wantLevel      int
	}{
		{
			name:       "anonymous request proceeds unauthenticated",
			omitToken:  true,
			wantUserID: "",
		},
		{
			name:       "valid header uses DB role not stale JWT claim",
			sessionID:  "sess-1",
			dbUser:     &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			wantUserID: "u-1",
			wantRole:   UserRoleListener,
			wantLevel:  10,
		},
		{
			name:          "valid query token authenticates for audio stream",
			useQueryToken: true,
			sessionID:     "sess-2",
			dbUser:        &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			wantUserID:    "u-1",
			wantRole:      UserRoleListener,
			wantLevel:     10,
		},
		{
			name:       "blocklisted token treated as anonymous",
			sessionID:  "sess-1",
			dbUser:     &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			blocklist:  func(_ context.Context, _ string) (bool, error) { return true, nil },
			wantUserID: "",
		},
		{
			name:       "blocklist error treated as anonymous (fail closed)",
			sessionID:  "sess-1",
			dbUser:     &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			blocklist:  func(_ context.Context, _ string) (bool, error) { return false, errors.New("redis down") },
			wantUserID: "",
		},
		{
			name:           "revoked session treated as anonymous",
			sessionID:      "sess-rev",
			dbUser:         &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return true, nil },
			wantUserID:     "",
		},
		{
			name:           "empty sid treated as anonymous when session checker enabled",
			sessionID:      "",
			dbUser:         &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true},
			sessionRevoked: func(_ context.Context, _ string) (bool, error) { return false, nil },
			wantUserID:     "",
		},
		{
			name:       "suspended DB user treated as anonymous",
			sessionID:  "sess-1",
			dbUser:     &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusSuspended, IsActive: false},
			wantUserID: "",
		},
		{
			name:       "inactive DB user treated as anonymous",
			sessionID:  "sess-1",
			dbUser:     &User{ID: "u-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: false},
			wantUserID: "",
		},
		{
			name:       "missing DB user treated as anonymous",
			sessionID:  "sess-1",
			dbErr:      pgx.ErrNoRows,
			wantUserID: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tm := newTestTokenManager()
			// Mint token with stale "admin" role to prove DB role overrides it.
			token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Role: UserRoleAdmin}, tt.sessionID)
			require.NoError(t, err)

			repo := &mockUserRepo{findUser: func(_ context.Context, _ string) (User, error) {
				if tt.dbErr != nil {
					return User{}, tt.dbErr
				}
				if tt.dbUser != nil {
					return *tt.dbUser, nil
				}
				return User{}, pgx.ErrNoRows
			}}

			r := gin.New()
			r.Use(OptionalAuthMiddleware(tm, repo, tt.blocklist, tt.sessionRevoked, fetch))
			var gotUID, gotRole string
			var gotLevel int
			r.GET("/public", func(c *gin.Context) {
				gotUID = UserIDFromContext(c)
				gotRole = UserRoleFromContext(c)
				gotLevel = UserHierarchyLevelFromContext(c)
				c.Status(http.StatusOK)
			})

			path := "/public"
			if !tt.omitToken && tt.useQueryToken {
				path += "?token=" + token
			}
			req := httptest.NewRequest(http.MethodGet, path, nil)
			if !tt.omitToken && !tt.useQueryToken {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tt.wantUserID, gotUID)
			assert.Equal(t, tt.wantRole, gotRole)
			assert.Equal(t, tt.wantLevel, gotLevel)
		})
	}
}

func TestRequireRole_And_RequireRoleHierarchical(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	t.Run("RequireRole exact match", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			role       string
			allowed    []string
			wantStatus int
		}{
			{role: UserRoleAdmin, allowed: []string{UserRoleAdmin}, wantStatus: http.StatusOK},
			{role: UserRoleModerator, allowed: []string{UserRoleModerator, UserRoleAdmin}, wantStatus: http.StatusOK},
			{role: UserRoleListener, allowed: []string{UserRoleAdmin}, wantStatus: http.StatusForbidden},
			{role: "", allowed: []string{UserRoleListener}, wantStatus: http.StatusForbidden},
		} {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				if tc.role != "" {
					c.Set(UserRoleKey, tc.role)
				}
				c.Next()
			})
			r.Use(RequireRole(tc.allowed...))
			r.GET("/r", func(c *gin.Context) { c.Status(http.StatusOK) })

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/r", nil))
			assert.Equal(t, tc.wantStatus, rec.Code)
		}
	})

	t.Run("RequireRoleHierarchical levels", func(t *testing.T) {
		t.Parallel()
		levels := map[string]int{
			UserRoleListener:  10,
			UserRoleModerator: 80,
			UserRoleAdmin:     100,
		}
		fetch := func(_ context.Context, slug string) (int, error) {
			if l, ok := levels[slug]; ok {
				return l, nil
			}
			return 0, errors.New("unknown role")
		}

		for _, tc := range []struct {
			name       string
			setLevel   bool
			level      int
			required   []string
			wantStatus int
		}{
			{name: "admin accesses moderator endpoint", setLevel: true, level: 100, required: []string{UserRoleModerator}, wantStatus: http.StatusOK},
			{name: "moderator accesses moderator or admin endpoint", setLevel: true, level: 80, required: []string{UserRoleModerator, UserRoleAdmin}, wantStatus: http.StatusOK},
			{name: "listener denied admin endpoint", setLevel: true, level: 10, required: []string{UserRoleAdmin}, wantStatus: http.StatusForbidden},
			{name: "missing hierarchy level denied", setLevel: false, required: []string{UserRoleListener}, wantStatus: http.StatusForbidden},
			{name: "unknown required role fails closed", setLevel: true, level: 100, required: []string{"nonexistent"}, wantStatus: http.StatusForbidden},
			{name: "no required roles allowed", setLevel: true, level: 0, required: nil, wantStatus: http.StatusOK},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := gin.New()
				r.Use(func(c *gin.Context) {
					if tc.setLevel {
						c.Set(UserHierarchyLevelKey, tc.level)
					}
					c.Next()
				})
				r.Use(RequireRoleHierarchical(fetch, tc.required...))
				r.GET("/h", func(c *gin.Context) { c.Status(http.StatusOK) })

				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/h", nil))
				assert.Equal(t, tc.wantStatus, rec.Code)
			})
		}
	})
}

func TestAuthMiddleware_QueryTokenRestrictedToMediaPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tm := newTestTokenManager()
	user := User{ID: "u-stream-1", Role: UserRoleListener, Status: UserStatusActive, IsActive: true}
	token, _, err := tm.GenerateAccessToken(user, "sid-1")
	require.NoError(t, err)

	repo := &mockUserRepo{
		findUser: func(_ context.Context, id string) (User, error) {
			return user, nil
		},
	}

	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil))
	r.GET("/api/v1/auth/me", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/api/v1/player/tracks/:id/stream", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/api/v1/player/tracks/:id/cover", func(c *gin.Context) { c.Status(http.StatusOK) })

	// Ordinary API route must reject ?token=
	recMe := httptest.NewRecorder()
	r.ServeHTTP(recMe, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me?token="+token, nil))
	assert.Equal(t, http.StatusUnauthorized, recMe.Code)

	// Media streaming & cover routes still accept ?token=
	recStream := httptest.NewRecorder()
	r.ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/1/stream?token="+token, nil))
	assert.Equal(t, http.StatusOK, recStream.Code)

	recCover := httptest.NewRecorder()
	r.ServeHTTP(recCover, httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/1/cover?token="+token, nil))
	assert.Equal(t, http.StatusOK, recCover.Code)
}
