package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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

// Remaining ServiceInterface methods (no-op for session tests).
func (m *mockSessionService) Register(ctx context.Context, req RegisterRequest, userAgent, ip string) (AuthResponse, error) {
	return AuthResponse{}, nil
}
func (m *mockSessionService) Login(ctx context.Context, req LoginRequest, userAgent, ip string) (AuthResponse, error) {
	return AuthResponse{}, nil
}
func (m *mockSessionService) Refresh(ctx context.Context, req RefreshRequest, userAgent, ip string) (AuthResponse, error) {
	return AuthResponse{}, nil
}
func (m *mockSessionService) Logout(ctx context.Context, req LogoutRequest) error {
	return nil
}
func (m *mockSessionService) BlockAccessToken(ctx context.Context, tokenString string) error {
	return nil
}
func (m *mockSessionService) ForgotPassword(ctx context.Context, email string) error {
	return nil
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
func (m *mockSessionService) AdminUpdateUser(ctx context.Context, id string, req AdminUpdateUserRequest) (AdminUserItem, error) {
	return AdminUserItem{}, nil
}
func (m *mockSessionService) AdminDeleteUser(ctx context.Context, id string) error {
	return nil
}
func (m *mockSessionService) AdminUpdateUserStatus(ctx context.Context, actorID, targetID, status, reason string) (AdminUserItem, error) {
	return AdminUserItem{}, nil
}
func (m *mockSessionService) AdminChangeUserRole(ctx context.Context, actorID, targetID, role string) (AdminUserItem, error) {
	return AdminUserItem{}, nil
}
func (m *mockSessionService) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, pageSize int) ([]AuditLogEntry, int, error) {
	return nil, 0, nil
}
func (m *mockSessionService) UpdateProfile(ctx context.Context, userID string, req UpdateProfileRequest) error {
	return nil
}
func (m *mockSessionService) ChangePassword(ctx context.Context, userID string, req ChangePasswordRequest) error {
	return nil
}
func (m *mockSessionService) GetPublicProfile(ctx context.Context, id string) (*User, error) {
	return nil, nil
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
	// Only "sess-current" belongs to user-1; "sess-other" does not.
	mockSvc.On("ListSessions", mock.Anything, "user-1").Return([]AuthSession{
		{ID: "sess-current", UserID: "user-1"},
	}, nil)
	// DeleteSession must NOT be called for a session we don't own.
	// If it is called, the mock will panic (unexpected call).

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
