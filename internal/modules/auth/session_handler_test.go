package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockSessionService struct {
	mock.Mock
}

func (m *mockSessionService) ListSessions(ctx context.Context, userID string) ([]AuthSession, error) {
	args := m.Called(ctx, userID)
	return args.Get(0).([]AuthSession), args.Error(1)
}

func (m *mockSessionService) DeleteSession(ctx context.Context, sessionID string) error {
	return m.Called(ctx, sessionID).Error(0)
}

func (m *mockSessionService) DeleteAllSessions(ctx context.Context, userID string, currentSessionID string, includeCurrent bool) (int64, error) {
	args := m.Called(ctx, userID, currentSessionID, includeCurrent)
	return args.Get(0).(int64), args.Error(1)
}

func (m *mockSessionService) AdminRevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error) {
	args := m.Called(ctx, userID, reason)
	return args.Get(0).(int64), args.Error(1)
}

func (m *mockSessionService) Register(ctx context.Context, req RegisterRequest, userAgent, ip string) (AuthResponse, error) {
	return AuthResponse{}, nil
}

func (m *mockSessionService) Refresh(ctx context.Context, req RefreshRequest, userAgent, ip string) (AuthResponse, error) {
	args := m.Called(ctx, req, userAgent, ip)
	return args.Get(0).(AuthResponse), args.Error(1)
}

func (m *mockSessionService) Logout(ctx context.Context, req LogoutRequest) error {
	return m.Called(ctx, req).Error(0)
}

func (m *mockSessionService) BlockAccessToken(ctx context.Context, tokenString string) error {
	return m.Called(ctx, tokenString).Error(0)
}

func (m *mockSessionService) Me(ctx context.Context, userID string) (MeResponse, error) {
	return MeResponse{}, nil
}

func (m *mockSessionService) AdminListUsers(ctx context.Context, params ListUsersParams) (AdminListUsersResponse, error) {
	return AdminListUsersResponse{}, nil
}

func (m *mockSessionService) AdminGetUser(ctx context.Context, id string) (AdminUserItem, error) {
	return AdminUserItem{}, nil
}

func (m *mockSessionService) AdminUpdateUser(ctx context.Context, actorID, id string, req AdminUpdateUserRequest) (AdminUserItem, error) {
	args := m.Called(ctx, actorID, id, req)
	return args.Get(0).(AdminUserItem), args.Error(1)
}

func (m *mockSessionService) AdminDeleteUser(ctx context.Context, id string) error {
	return nil
}

func (m *mockSessionService) AdminUpdateUserStatus(ctx context.Context, actorID, targetID, status, reason string) (AdminUserItem, error) {
	args := m.Called(ctx, actorID, targetID, status, reason)
	return args.Get(0).(AdminUserItem), args.Error(1)
}

func (m *mockSessionService) AdminChangeUserRole(ctx context.Context, actorID, targetID, role string) (AdminUserItem, error) {
	args := m.Called(ctx, actorID, targetID, role)
	return args.Get(0).(AdminUserItem), args.Error(1)
}

func (m *mockSessionService) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, pageSize int) ([]AuditLogEntry, int, error) {
	args := m.Called(ctx, userID, actorID, eventType, offset, pageSize)
	return args.Get(0).([]AuditLogEntry), args.Int(1), args.Error(2)
}

func (m *mockSessionService) UpdateProfile(ctx context.Context, userID string, req UpdateProfileRequest) error {
	return nil
}

func (m *mockSessionService) GetPublicProfile(ctx context.Context, id string) (*User, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*User), args.Error(1)
}

// TestListSessions_Empty lists sessions for a user with none.
func TestListSessions_Empty(t *testing.T) {
	mockSvc := &mockSessionService{}
	mockSvc.On("ListSessions", mock.Anything, "user-1").Return([]AuthSession{}, nil)

	h := &Handler{service: mockSvc}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/sessions", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("auth_user_id", "user-1")
	c.Set("current_session_id", "sess-current")

	h.ListSessionsHandler(c)

	assert.Equal(t, http.StatusOK, c.Writer.Status())
	mockSvc.AssertExpectations(t)
}

// TestDeleteSession_IDOR verifies that deleting another user's session returns 404.
func TestDeleteSession_IDOR(t *testing.T) {
	mockSvc := &mockSessionService{}
	mockSvc.On("ListSessions", mock.Anything, "user-1").Return([]AuthSession{
		{ID: "sess-current", UserID: "user-1"},
	}, nil)

	h := &Handler{service: mockSvc}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/sessions/sess-other", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("auth_user_id", "user-1")
	c.Set("current_session_id", "sess-current")
	c.Params = []gin.Param{{Key: "id", Value: "sess-other"}}

	h.DeleteSessionHandler(c)

	assert.Equal(t, http.StatusNotFound, c.Writer.Status())
	mockSvc.AssertExpectations(t)
}

// TestDeleteAllSessions revokes all sessions except current.
func TestDeleteAllSessions(t *testing.T) {
	mockSvc := &mockSessionService{}
	mockSvc.On("DeleteAllSessions", mock.Anything, "user-1", "sess-current", false).Return(int64(2), nil)

	h := &Handler{service: mockSvc}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/sessions?include_current=false", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Set("auth_user_id", "user-1")
	c.Set("current_session_id", "sess-current")

	h.DeleteAllSessionsHandler(c)

	assert.Equal(t, http.StatusOK, c.Writer.Status())
	mockSvc.AssertExpectations(t)
}

func TestHandler_Logout_ValidationAndBlocklistOrdering(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	t.Run("malformed JSON returns 400", func(t *testing.T) {
		t.Parallel()
		mockSvc := &mockSessionService{}
		h := NewHandler(mockSvc, validator.New())
		r := gin.New()
		r.POST("/logout", h.Logout)

		req := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader("{bad json"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("missing refreshToken returns 422 VALIDATION_ERROR", func(t *testing.T) {
		t.Parallel()
		mockSvc := &mockSessionService{}
		h := NewHandler(mockSvc, validator.New())
		r := gin.New()
		r.POST("/logout", h.Logout)

		req := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
		assert.Equal(t, apperrors.CodeValidation, decodeErrorCode(t, w.Body.Bytes()))
	})

	t.Run("does NOT blocklist access token when service.Logout fails", func(t *testing.T) {
		t.Parallel()
		mockSvc := &mockSessionService{}
		mockSvc.On("Logout", mock.Anything, LogoutRequest{RefreshToken: "rt-1"}).Return(errors.New("db error")).Once()

		h := NewHandler(mockSvc, validator.New())
		r := gin.New()
		r.POST("/logout", h.Logout)

		req := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(`{"refreshToken":"rt-1"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer header-access-token")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		mockSvc.AssertNotCalled(t, "BlockAccessToken", mock.Anything, mock.Anything)
		mockSvc.AssertExpectations(t)
	})

	t.Run("blocklists header and query access token after service.Logout succeeds", func(t *testing.T) {
		t.Parallel()
		mockSvc := &mockSessionService{}
		mockSvc.On("Logout", mock.Anything, LogoutRequest{RefreshToken: "rt-ok"}).Return(nil).Twice()
		mockSvc.On("BlockAccessToken", mock.Anything, "header-tok").Return(nil).Once()
		mockSvc.On("BlockAccessToken", mock.Anything, "query-tok").Return(nil).Once()

		h := NewHandler(mockSvc, validator.New())
		r := gin.New()
		r.POST("/logout", h.Logout)

		// Via Authorization header
		req1 := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(`{"refreshToken":"rt-ok"}`))
		req1.Header.Set("Content-Type", "application/json")
		req1.Header.Set("Authorization", "Bearer header-tok")
		w1 := httptest.NewRecorder()
		r.ServeHTTP(w1, req1)
		assert.Equal(t, http.StatusOK, w1.Code)

		// Via ?token= fallback
		req2 := httptest.NewRequest(http.MethodPost, "/logout?token=query-tok", strings.NewReader(`{"refreshToken":"rt-ok"}`))
		req2.Header.Set("Content-Type", "application/json")
		w2 := httptest.NewRecorder()
		r.ServeHTTP(w2, req2)
		assert.Equal(t, http.StatusOK, w2.Code)

		mockSvc.AssertExpectations(t)
	})
}

func TestHandler_Refresh_BoundedTokenAwareRateLimiter(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	mockSvc := &mockSessionService{}
	mockSvc.On("Refresh", mock.Anything, RefreshRequest{RefreshToken: "rt-shared"}, mock.Anything, mock.Anything).
		Return(AuthResponse{AccessToken: "at", RefreshToken: "rt-next", TokenType: "Bearer", ExpiresIn: 900}, nil)

	h := NewHandler(mockSvc, validator.New())
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	authMW := func(c *gin.Context) { c.Next() }
	RegisterRoutes(r.Group("/api/v1"), h, authMW, authMW, rdb)

	// Hit /auth/refresh 5 times from 5 DIFFERENT IPs using the SAME refreshToken:
	// IP limiter won't trip, but token-aware RateLimitPhone MUST trip on the 6th!
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", strings.NewReader(`{"refreshToken":"rt-shared"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100." + string(rune('1'+i)) + ":12345"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	}

	req6 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", strings.NewReader(`{"refreshToken":"rt-shared"}`))
	req6.Header.Set("Content-Type", "application/json")
	req6.RemoteAddr = "198.51.100.99:12345"
	w6 := httptest.NewRecorder()
	r.ServeHTTP(w6, req6)
	assert.Equal(t, http.StatusTooManyRequests, w6.Code)
}

func TestHandler_AdminAndProfileRoutes(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	mockSvc := &mockSessionService{}
	h := NewHandler(mockSvc, validator.New())

	authMW := func(c *gin.Context) {
		c.Set(UserIDContextKey, "admin-1")
		c.Set(UserRoleKey, UserRoleAdmin)
		c.Next()
	}
	adminMW := func(c *gin.Context) { c.Next() }

	r := gin.New()
	RegisterRoutes(r.Group("/api/v1"), h, authMW, adminMW, nil)

	t.Run("PATCH /admin/users/:id malformed JSON returns 400 (not 500)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/u-2", strings.NewReader("{bad"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, apperrors.CodeBadRequest, decodeErrorCode(t, w.Body.Bytes()))
	})

	t.Run("PATCH /admin/users/:id invalid role returns 422", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/u-2", strings.NewReader(`{"role":"invalid_role"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
	})

	t.Run("PATCH /admin/users/:id valid request calls service with actorID", func(t *testing.T) {
		role := UserRoleCreator
		mockSvc.On("AdminUpdateUser", mock.Anything, "admin-1", "u-2", AdminUpdateUserRequest{Role: &role}).
			Return(AdminUserItem{ID: "u-2", Role: UserRoleCreator, IsActive: true}, nil).Once()

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/u-2", strings.NewReader(`{"role":"creator"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("PATCH /admin/users/:id/status is mounted and delegates to service", func(t *testing.T) {
		mockSvc.On("AdminUpdateUserStatus", mock.Anything, "admin-1", "u-2", UserStatusSuspended, "spam").
			Return(AdminUserItem{ID: "u-2", IsActive: false}, nil).Once()

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/u-2/status", strings.NewReader(`{"status":"suspended","reason":"spam"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("PATCH /admin/users/:id/role is mounted and delegates to service", func(t *testing.T) {
		mockSvc.On("AdminChangeUserRole", mock.Anything, "admin-1", "u-2", UserRoleModerator).
			Return(AdminUserItem{ID: "u-2", Role: UserRoleModerator, IsActive: true}, nil).Once()

		req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/users/u-2/role", strings.NewReader(`{"role":"moderator"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("GET /admin/audit-logs is mounted and returns paginated logs", func(t *testing.T) {
		mockSvc.On("ListAuditLogs", mock.Anything, "u-2", "", EventRoleChanged, 0, 10).
			Return([]AuditLogEntry{{ID: "log-1", EventType: EventRoleChanged}}, 1, nil).Once()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit-logs?user_id=u-2&event_type=ROLE_CHANGED&page=1&page_size=10", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)

		var resp struct {
			Success bool              `json:"success"`
			Data    AuditLogsResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, 1, resp.Data.Total)
		require.Len(t, resp.Data.Items, 1)
		assert.Equal(t, "log-1", resp.Data.Items[0].ID)
	})

	t.Run("GET /users/:id/profile 404 uses standard ErrorResponse envelope", func(t *testing.T) {
		mockSvc.On("GetPublicProfile", mock.Anything, "missing-user").
			Return(nil, errors.New("not found")).Once()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/users/missing-user/profile", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusNotFound, w.Code)
		assert.Equal(t, apperrors.CodeNotFound, decodeErrorCode(t, w.Body.Bytes()))
	})

	mockSvc.AssertExpectations(t)
}
