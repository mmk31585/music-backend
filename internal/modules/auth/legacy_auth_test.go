package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apperrors "music/internal/common/errors"
	"music/internal/common/validator"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// mockRepo is defined in service_test.go (same package) and reused here.

// newLegacyAuthRouter builds a router exercising the real handler, service,
// token manager and AuthMiddleware against a mocked repository. This mirrors
// production wiring (container.go: AuthMW = AuthMiddleware(...), AdminMW =
// RequireRoleHierarchical(...)) without needing Redis/Postgres.
func newLegacyAuthRouter(t *testing.T) (*Handler, *mockRepo, *TokenManager, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	repo := new(mockRepo)
	tokens := NewTokenManager(
		"test-access-secret-that-is-at-least-32-bytes-long",
		"test-refresh-secret-that-is-at-least-32-byte-long",
		time.Minute,
		time.Hour,
	)
	svc := NewService(repo, tokens)
	h := NewHandler(svc, validator.New())
	h.logger = zap.NewNop()

	blocklist := func(jti string) (bool, error) { return false, nil }
	hierarchy := func(_ context.Context, role string) (int, error) {
		switch role {
		case "admin":
			return 100, nil
		case "moderator":
			return 50, nil
		default:
			return 10, nil
		}
	}
	authMW := AuthMiddleware(tokens, repo, blocklist, nil, hierarchy)
	adminMW := RequireRoleHierarchical(hierarchy, "admin")

	r := gin.New()
	rg := r.Group("/api/v1")
	auth := rg.Group("/auth")
	auth.POST("/register", h.Register)
	auth.POST("/login", h.Login)
	auth.POST("/refresh", h.Refresh)
	auth.POST("/logout", authMW, h.Logout)
	auth.GET("/me", authMW, h.Me)
	admin := rg.Group("/admin/users")
	admin.Use(authMW, adminMW)
	admin.GET("", h.AdminListUsers)

	return h, repo, tokens, r
}

func postJSON(t *testing.T, r *gin.Engine, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		require.NoError(t, err)
	}
	w := httptest.NewRecorder()
	req, err := http.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r.ServeHTTP(w, req)
	return w
}

func getWithToken(t *testing.T, r *gin.Engine, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req, err := http.NewRequest(http.MethodGet, path, nil)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r.ServeHTTP(w, req)
	return w
}

func bodyMap(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m))
	return m
}

func dataMap(t *testing.T, m map[string]interface{}) map[string]interface{} {
	t.Helper()
	d, ok := m["data"].(map[string]interface{})
	require.True(t, ok, "expected data object, got %T", m["data"])
	return d
}

func mustToken(t *testing.T, tokens *TokenManager, user User) string {
	t.Helper()
	tok, _, err := tokens.GenerateAccessToken(user, "sess-1")
	require.NoError(t, err)
	return tok
}

// ── Register ────────────────────────────────────────────────────────────────

func TestLegacyAuth_Register_Success(t *testing.T) {
	_, repo, _, r := newLegacyAuthRouter(t)

	now := time.Now()
	created := User{
		ID: "user-1", Email: "test@example.com", Username: "testuser",
		DisplayName: "Test User", PasswordHash: "hash", Role: "user",
		IsActive: true, CreatedAt: now, UpdatedAt: now,
	}

	repo.On("CreateUser", mock.Anything, mock.MatchedBy(func(u User) bool {
		return u.Email == "test@example.com" && u.Username == "testuser" && u.PasswordHash != ""
	})).Return(created, nil)
	repo.On("CreateSession", mock.Anything, "user-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("session-1", nil)

	w := postJSON(t, r, "/api/v1/auth/register", RegisterRequest{
		Email: "test@example.com", Username: "testuser", DisplayName: "Test User", Password: "SecurePass123!",
	})

	require.Equal(t, http.StatusCreated, w.Code)
	m := bodyMap(t, w)
	assert.True(t, m["success"].(bool))
	assert.Equal(t, "registered successfully", m["message"])
	d := dataMap(t, m)
	assert.NotEmpty(t, d["access_token"])
	assert.NotEmpty(t, d["refresh_token"])
	assert.Equal(t, "Bearer", d["token_type"])
	assert.Greater(t, d["expires_in"].(float64), 0.0)
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Register_DuplicateEmail(t *testing.T) {
	_, repo, _, r := newLegacyAuthRouter(t)

	repo.On("CreateUser", mock.Anything, mock.Anything).
		Return(User{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "email or username already exists", nil))

	w := postJSON(t, r, "/api/v1/auth/register", RegisterRequest{
		Email: "dup@example.com", Username: "dupuser", DisplayName: "Dup User", Password: "SecurePass123!",
	})

	require.Equal(t, http.StatusConflict, w.Code)
	m := bodyMap(t, w)
	assert.False(t, m["success"].(bool))
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Register_ValidationError(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	w := postJSON(t, r, "/api/v1/auth/register", RegisterRequest{
		Email: "not-an-email", Username: "ab", DisplayName: "x", Password: "short",
	})

	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
}

// ── Login ───────────────────────────────────────────────────────────────────

func TestLegacyAuth_Login_Success(t *testing.T) {
	_, repo, _, r := newLegacyAuthRouter(t)

	hash, _ := HashPassword("correct-password")
	user := User{ID: "user-2", Email: "login@example.com", Username: "loginuser", DisplayName: "Login User", PasswordHash: hash, Role: "user", IsActive: true}

	repo.On("FindUserByEmailOrUsername", mock.Anything, "login@example.com").Return(user, nil)
	repo.On("CreateSession", mock.Anything, "user-2", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("session-2", nil)

	w := postJSON(t, r, "/api/v1/auth/login", LoginRequest{Email: "login@example.com", Password: "correct-password"})

	require.Equal(t, http.StatusOK, w.Code)
	m := bodyMap(t, w)
	assert.True(t, m["success"].(bool))
	d := dataMap(t, m)
	assert.NotEmpty(t, d["access_token"])
	assert.NotEmpty(t, d["refresh_token"])
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Login_WrongPassword(t *testing.T) {
	_, repo, _, r := newLegacyAuthRouter(t)

	hash, _ := HashPassword("correct-password")
	user := User{ID: "user-2", Email: "login@example.com", Username: "loginuser", DisplayName: "Login User", PasswordHash: hash, Role: "user", IsActive: true}

	repo.On("FindUserByEmailOrUsername", mock.Anything, "login@example.com").Return(user, nil)

	w := postJSON(t, r, "/api/v1/auth/login", LoginRequest{Email: "login@example.com", Password: "wrong-password"})

	require.Equal(t, http.StatusUnauthorized, w.Code)
	m := bodyMap(t, w)
	assert.False(t, m["success"].(bool))
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Login_UserNotFound(t *testing.T) {
	_, repo, _, r := newLegacyAuthRouter(t)

	repo.On("FindUserByEmailOrUsername", mock.Anything, "missing@example.com").
		Return(User{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "user not found", nil))

	w := postJSON(t, r, "/api/v1/auth/login", LoginRequest{Email: "missing@example.com", Password: "anything"})

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

// ── Refresh ─────────────────────────────────────────────────────────────────

func TestLegacyAuth_Refresh_Success(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	oldToken, _, err := tokens.GenerateRefreshToken(user)
	require.NoError(t, err)

	repo.On("FindSessionByRefreshTokenAny", mock.Anything, oldToken).
		Return(AuthSession{ID: "session-1", UserID: "user-1"}, nil)
	repo.On("CountActiveSessions", mock.Anything, "user-1").Return(0, nil)
	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)
	repo.On("RotateSession", mock.Anything, "session-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("session-2", true, nil)

	w := postJSON(t, r, "/api/v1/auth/refresh", RefreshRequest{RefreshToken: oldToken})

	require.Equal(t, http.StatusOK, w.Code)
	m := bodyMap(t, w)
	assert.True(t, m["success"].(bool))
	d := dataMap(t, m)
	newToken := d["refresh_token"].(string)
	assert.NotEmpty(t, newToken)
	assert.NotEqual(t, oldToken, newToken) // rotation issued a new refresh token
	assert.NotEmpty(t, d["access_token"])
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Refresh_ReusedToken(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	oldToken, _, err := tokens.GenerateRefreshToken(user)
	require.NoError(t, err)

	revokedAt := time.Now().Add(-time.Minute)

	repo.On("FindSessionByRefreshTokenAny", mock.Anything, oldToken).
		Return(AuthSession{ID: "session-1", UserID: "user-1", RevokedAt: &revokedAt}, nil)
	repo.On("CountActiveSessions", mock.Anything, "user-1").Return(0, nil)
	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)
	repo.On("RotateSession", mock.Anything, "session-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("", false, nil) // reuse detected
	repo.On("RevokeSession", mock.Anything, "session-1", "refresh token reuse").Return(true, nil)

	w := postJSON(t, r, "/api/v1/auth/refresh", RefreshRequest{RefreshToken: oldToken})

	require.Equal(t, http.StatusUnauthorized, w.Code)
	m := bodyMap(t, w)
	assert.False(t, m["success"].(bool))
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Refresh_InvalidToken(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	w := postJSON(t, r, "/api/v1/auth/refresh", RefreshRequest{RefreshToken: "not-a-valid-refresh-token"})

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestLegacyAuth_Refresh_SessionNotFound(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	oldToken, _, err := tokens.GenerateRefreshToken(user)
	require.NoError(t, err)

	repo.On("FindSessionByRefreshTokenAny", mock.Anything, oldToken).
		Return(AuthSession{}, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid refresh token", nil))

	w := postJSON(t, r, "/api/v1/auth/refresh", RefreshRequest{RefreshToken: oldToken})

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

// ── Logout ──────────────────────────────────────────────────────────────────

func TestLegacyAuth_Logout_Success(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	accessToken := mustToken(t, tokens, user)

	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)
	repo.On("RevokeSessionByRefreshToken", mock.Anything, "refresh-token-123").Return(nil)

	w2 := httptest.NewRecorder()
	req2, err := http.NewRequest(http.MethodPost, "/api/v1/auth/logout", bytes.NewReader([]byte(`{"refreshToken":"refresh-token-123","accessToken":"`+accessToken+`"}`)))
	require.NoError(t, err)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Authorization", "Bearer "+accessToken)
	r.ServeHTTP(w2, req2)

	require.Equal(t, http.StatusOK, w2.Code)
	m := bodyMap(t, w2)
	assert.True(t, m["success"].(bool))
	repo.AssertExpectations(t)
}

// ── /auth/me ────────────────────────────────────────────────────────────────

func TestLegacyAuth_Me_Success(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "user-1", Email: "me@example.com", Username: "meuser", DisplayName: "Me User", Role: "user", IsActive: true}
	accessToken := mustToken(t, tokens, user)

	// AuthMiddleware looks the user up; service.Me looks them up again.
	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)

	w := getWithToken(t, r, "/api/v1/auth/me", accessToken)

	require.Equal(t, http.StatusOK, w.Code)
	m := bodyMap(t, w)
	assert.True(t, m["success"].(bool))
	u := dataMap(t, m)["user"].(map[string]interface{})
	assert.Equal(t, "meuser", u["username"])
	assert.Equal(t, "user", u["role"])
	repo.AssertExpectations(t)
}

func TestLegacyAuth_Me_NoToken(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	w := getWithToken(t, r, "/api/v1/auth/me", "")

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestLegacyAuth_Me_InvalidToken(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	w := getWithToken(t, r, "/api/v1/auth/me", "invalid-token")

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

// ── Authorization ───────────────────────────────────────────────────────────

func TestLegacyAuth_InactiveUser_Protected_403(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "u-1", Email: "inactive@example.com", Role: "admin", IsActive: false}
	accessToken := mustToken(t, tokens, user)

	repo.On("FindUserByID", mock.Anything, "u-1").Return(user, nil)

	w := getWithToken(t, r, "/api/v1/auth/me", accessToken)

	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestLegacyAuth_RoleReReadFromDB(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	// JWT carries a stale "admin" claim; the DB role was demoted to "user".
	stale := User{ID: "u-1", Email: "a@b.c", Role: "admin"}
	accessToken := mustToken(t, tokens, stale)

	current := User{ID: "u-1", Email: "a@b.c", Role: "user", IsActive: true}
	repo.On("FindUserByID", mock.Anything, "u-1").Return(current, nil)

	w := getWithToken(t, r, "/api/v1/auth/me", accessToken)

	require.Equal(t, http.StatusOK, w.Code)
	m := bodyMap(t, w)
	u := dataMap(t, m)["user"].(map[string]interface{})
	assert.Equal(t, "user", u["role"]) // role re-read from DB, not trusted from JWT
	repo.AssertExpectations(t)
}

func TestLegacyAuth_AdminRoute_RegularUser_403(t *testing.T) {
	_, repo, tokens, r := newLegacyAuthRouter(t)

	user := User{ID: "u-1", Role: "user", IsActive: true}
	accessToken := mustToken(t, tokens, user)

	repo.On("FindUserByID", mock.Anything, "u-1").Return(user, nil)

	w := getWithToken(t, r, "/api/v1/admin/users", accessToken)

	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestLegacyAuth_AdminRoute_Guest_401(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	w := getWithToken(t, r, "/api/v1/admin/users", "")

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

// ── Failure paths ───────────────────────────────────────────────────────────

func TestLegacyAuth_ValidationFailurePaths(t *testing.T) {
	_, _, _, r := newLegacyAuthRouter(t)

	tests := []struct {
		name string
		path string
		body interface{}
		code int
	}{
		{"register invalid payload", "/api/v1/auth/register", RegisterRequest{Email: "nope", Username: "ab", DisplayName: "x", Password: "123"}, http.StatusUnprocessableEntity},
		{"login missing password", "/api/v1/auth/login", LoginRequest{Email: "a@b.c", Password: ""}, http.StatusUnprocessableEntity},
		{"refresh empty token", "/api/v1/auth/refresh", RefreshRequest{RefreshToken: ""}, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postJSON(t, r, tt.path, tt.body)
			require.Equal(t, tt.code, w.Code)
		})
	}
}
