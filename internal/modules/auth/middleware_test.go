package auth

import (
	"context"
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

// mockUserRepo implements RepositoryInterface with only FindUserByID behavior.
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
func (m *mockUserRepo) RevokeSessionByRefreshToken(ctx context.Context, refreshToken string) error {
	return nil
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
func (m *mockUserRepo) RevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error) {
	return 0, nil
}
func (m *mockUserRepo) RevokeTokenFamily(ctx context.Context, tokenFamilyID string, reason string) (int64, error) {
	return 0, nil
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

func TestAuthMiddleware_RejectsInactiveUser(t *testing.T) {
	tm := newTestTokenManager()
	token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Email: "a@b.c", Role: "admin"}, "sess-1")
	require.NoError(t, err)

	// JWT says admin, but DB says inactive — must be rejected (403).
	repo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
		return User{ID: id, Email: "a@b.c", Role: "admin", IsActive: false}, nil
	}}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil))
	r.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestAuthMiddleware_UsesDBRoleNotJWTClaim(t *testing.T) {
	tm := newTestTokenManager()
	// JWT claims "admin", but DB role was demoted to "user".
	token, _, err := tm.GenerateAccessToken(User{ID: "u-1", Email: "a@b.c", Role: "admin"}, "sess-1")
	require.NoError(t, err)

	repo := &mockUserRepo{findUser: func(_ context.Context, id string) (User, error) {
		return User{ID: id, Email: "a@b.c", Role: "user", IsActive: true}, nil
	}}

	hierarchyLevels := map[string]int{"admin": 100, "user": 10}
	fetch := func(_ context.Context, role string) (int, error) {
		return hierarchyLevels[role], nil
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil, fetch))
	r.GET("/protected", func(c *gin.Context) {
		assert.Equal(t, "user", UserRoleFromContext(c))
		assert.Equal(t, 10, UserHierarchyLevelFromContext(c))
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestAuthMiddleware_RejectsUnknownUser(t *testing.T) {
	tm := newTestTokenManager()
	token, _, err := tm.GenerateAccessToken(User{ID: "missing", Role: "admin"}, "sess-1")
	require.NoError(t, err)

	repo := &mockUserRepo{findUser: func(_ context.Context, _ string) (User, error) {
		return User{}, apperrors.New(http.StatusNotFound, "not_found", "user not found", nil)
	}}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(AuthMiddleware(tm, repo, nil, nil))
	r.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
