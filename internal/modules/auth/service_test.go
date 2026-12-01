package auth

import (
	"context"
	"testing"
	"time"

	apperrors "music/internal/common/errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

type mockRepo struct {
	mock.Mock
}

func (m *mockRepo) CreateUser(ctx context.Context, user User) (User, error) {
	args := m.Called(ctx, user)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) FindUserByEmailOrUsername(ctx context.Context, value string) (User, error) {
	args := m.Called(ctx, value)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) FindUserByPhone(ctx context.Context, phone string) (User, error) {
	args := m.Called(ctx, phone)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) FindUserByID(ctx context.Context, id string) (User, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) FindPublicUser(ctx context.Context, id string) (User, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) CreateUserWithPhone(ctx context.Context, user User) (User, error) {
	args := m.Called(ctx, user)
	return args.Get(0).(User), args.Error(1)
}

func (m *mockRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	args := m.Called(ctx)
	return args.Get(0).(pgx.Tx), args.Error(1)
}

func (m *mockRepo) CreateSession(ctx context.Context, userID, refreshToken string, userAgent, ipAddress *string, expiresAt time.Time) (string, error) {
	args := m.Called(ctx, userID, refreshToken, userAgent, ipAddress, expiresAt)
	return args.String(0), args.Error(1)
}

func (m *mockRepo) CreateSessionWithFamily(ctx context.Context, userID, refreshToken, deviceID, deviceName, platform, userAgent, ip, maskedIP string, expiresAt time.Time, tokenFamilyID *string) (string, error) {
	args := m.Called(ctx, userID, refreshToken, deviceID, deviceName, platform, userAgent, ip, maskedIP, expiresAt, tokenFamilyID)
	return args.String(0), args.Error(1)
}

func (m *mockRepo) FindSessionByID(ctx context.Context, sessionID string) (AuthSession, error) {
	args := m.Called(ctx, sessionID)
	return args.Get(0).(AuthSession), args.Error(1)
}

func (m *mockRepo) RevokeSession(ctx context.Context, sessionID string, reason string) (bool, error) {
	args := m.Called(ctx, sessionID, reason)
	return args.Bool(0), args.Error(1)
}

func (m *mockRepo) RevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error) {
	args := m.Called(ctx, userID, reason)
	return args.Get(0).(int64), args.Error(1)
}

func (m *mockRepo) RevokeTokenFamily(ctx context.Context, tokenFamilyID string, reason string) (int64, error) {
	args := m.Called(ctx, tokenFamilyID, reason)
	return args.Get(0).(int64), args.Error(1)
}

func (m *mockRepo) FindSessionByRefreshTokenAny(ctx context.Context, refreshToken string) (AuthSession, error) {
	args := m.Called(ctx, refreshToken)
	return args.Get(0).(AuthSession), args.Error(1)
}

func (m *mockRepo) UpdateLastUsed(ctx context.Context, sessionID string) error {
	return m.Called(ctx, sessionID).Error(0)
}

func (m *mockRepo) ListSessionsForUser(ctx context.Context, userID string) ([]AuthSession, error) {
	args := m.Called(ctx, userID)
	return args.Get(0).([]AuthSession), args.Error(1)
}

func (m *mockRepo) CountActiveSessions(ctx context.Context, userID string) (int, error) {
	args := m.Called(ctx, userID)
	return args.Int(0), args.Error(1)
}

func (m *mockRepo) MarkSessionReplaced(ctx context.Context, sessionID string, replacedBy string) error {
	return m.Called(ctx, sessionID, replacedBy).Error(0)
}

func (m *mockRepo) UpdateUser(ctx context.Context, id string, updates map[string]any) error {
	return m.Called(ctx, id, updates).Error(0)
}

func (m *mockRepo) UpdateUserStatus(ctx context.Context, id string, status string, reason string) error {
	return m.Called(ctx, id, status, reason).Error(0)
}

func (m *mockRepo) CountUsersByRole(ctx context.Context, role string) (int, error) {
	args := m.Called(ctx, role)
	return args.Int(0), args.Error(1)
}

func (m *mockRepo) UpdatePassword(ctx context.Context, id, passwordHash string) error {
	return m.Called(ctx, id, passwordHash).Error(0)
}

func (m *mockRepo) ListUsers(ctx context.Context, params ListUsersParams) ([]User, int, error) {
	args := m.Called(ctx, params)
	return args.Get(0).([]User), args.Int(1), args.Error(2)
}

func (m *mockRepo) FindValidSessionByRefreshToken(ctx context.Context, refreshToken string) (AuthSession, error) {
	args := m.Called(ctx, refreshToken)
	return args.Get(0).(AuthSession), args.Error(1)
}

func (m *mockRepo) RevokeSessionByRefreshToken(ctx context.Context, refreshToken string) error {
	return m.Called(ctx, refreshToken).Error(0)
}

func (m *mockRepo) RevokeSessionByID(ctx context.Context, sessionID string) (bool, error) {
	args := m.Called(ctx, sessionID)
	return args.Bool(0), args.Error(1)
}

func (m *mockRepo) RotateSession(ctx context.Context, sessionID string, newRefreshToken string, userAgent *string, ipAddress *string, expiresAt time.Time) (string, bool, error) {
	args := m.Called(ctx, sessionID, newRefreshToken, userAgent, ipAddress, expiresAt)
	return args.String(0), args.Bool(1), args.Error(2)
}

func (m *mockRepo) DeleteUser(ctx context.Context, id string) error {
	return m.Called(ctx, id).Error(0)
}

func (m *mockRepo) ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, limit int) ([]AuditLogEntry, int, error) {
	return nil, 0, nil
}

func TestService_Register_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("access-secret", "refresh-secret", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	now := time.Now()
	expectedUser := User{
		ID:           "user-1",
		Email:        "test@example.com",
		Username:     "testuser",
		DisplayName:  "Test User",
		PasswordHash: "hashed",
		Role:         "user",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	mockRepo.On("CreateUser", mock.Anything, mock.MatchedBy(func(u User) bool {
		return u.Email == "test@example.com" && u.Username == "testuser"
	})).Return(expectedUser, nil)

	mockRepo.On("CreateSession", mock.Anything, "user-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("session-1", nil)

	resp, err := svc.Register(context.Background(), RegisterRequest{
		Email:       "test@example.com",
		Username:    "testuser",
		DisplayName: "Test User",
		Password:    "password123",
	}, "test-agent", "127.0.0.1")

	assert.NoError(t, err)
	assert.Equal(t, "user-1", resp.User.ID)
	assert.Equal(t, "testuser", resp.User.Username)
	assert.NotEmpty(t, resp.AccessToken)
	assert.NotEmpty(t, resp.RefreshToken)
	mockRepo.AssertExpectations(t)
}

func TestService_Register_DuplicateEmail(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret", "secret2", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	mockRepo.On("CreateUser", mock.Anything, mock.Anything).
		Return(User{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "email or username already exists", nil))

	_, err := svc.Register(context.Background(), RegisterRequest{
		Email:       "dup@example.com",
		Username:    "dupuser",
		DisplayName: "Dup User",
		Password:    "password123",
	}, "", "")

	assert.Error(t, err)
	var aeConflict *apperrors.AppError
	assert.ErrorAs(t, err, &aeConflict)
	assert.Equal(t, apperrors.CodeConflict, aeConflict.Code)
	mockRepo.AssertExpectations(t)
}

func TestService_Login_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	hash, _ := HashPassword("correct-password")
	now := time.Now()
	expectedUser := User{
		ID:           "user-2",
		Email:        "login@example.com",
		Username:     "loginuser",
		DisplayName:  "Login User",
		PasswordHash: hash,
		Role:         "user",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	mockRepo.On("FindUserByEmailOrUsername", mock.Anything, "login@example.com").Return(expectedUser, nil)
	mockRepo.On("CreateSession", mock.Anything, "user-2", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("session-2", nil)

	resp, err := svc.Login(context.Background(), LoginRequest{
		Email:    "login@example.com",
		Password: "correct-password",
	}, "", "")

	assert.NoError(t, err)
	assert.Equal(t, "loginuser", resp.User.Username)
	assert.NotEmpty(t, resp.AccessToken)
	mockRepo.AssertExpectations(t)
}

func TestService_Login_WrongPassword(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	hash, _ := HashPassword("correct-password")
	now := time.Now()
	expectedUser := User{
		ID:           "user-2",
		Email:        "login@example.com",
		Username:     "loginuser",
		DisplayName:  "Login User",
		PasswordHash: hash,
		Role:         "user",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	mockRepo.On("FindUserByEmailOrUsername", mock.Anything, "login@example.com").Return(expectedUser, nil)

	_, err := svc.Login(context.Background(), LoginRequest{
		Email:    "login@example.com",
		Password: "wrong-password",
	}, "", "")

	assert.Error(t, err)
	var aeUnauthorized *apperrors.AppError
	assert.ErrorAs(t, err, &aeUnauthorized)
	assert.Equal(t, apperrors.CodeUnauthorized, aeUnauthorized.Code)
	mockRepo.AssertExpectations(t)
}

func TestService_Login_InactiveUser(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	now := time.Now()
	expectedUser := User{
		ID:           "user-3",
		Email:        "inactive@example.com",
		Username:     "inactive",
		DisplayName:  "Inactive User",
		PasswordHash: "hash",
		Role:         "user",
		IsActive:     false,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	mockRepo.On("FindUserByEmailOrUsername", mock.Anything, "inactive@example.com").Return(expectedUser, nil)

	_, err := svc.Login(context.Background(), LoginRequest{
		Email:    "inactive@example.com",
		Password: "any-password",
	}, "", "")

	assert.Error(t, err)
	var aeForbidden *apperrors.AppError
	assert.ErrorAs(t, err, &aeForbidden)
	assert.Equal(t, apperrors.CodeForbidden, aeForbidden.Code)
	mockRepo.AssertExpectations(t)
}

func TestService_Me_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	now := time.Now()
	expectedUser := User{
		ID:          "user-1",
		Email:       "me@example.com",
		Username:    "meuser",
		DisplayName: "Me User",
		Role:        "user",
		IsActive:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	mockRepo.On("FindUserByID", mock.Anything, "user-1").Return(expectedUser, nil)

	resp, err := svc.Me(context.Background(), "user-1")

	assert.NoError(t, err)
	assert.Equal(t, "meuser", resp.User.Username)
	mockRepo.AssertExpectations(t)
}

func TestService_AdminListUsers_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	now := time.Now()
	users := []User{
		{ID: "u1", Email: "a@test.com", Username: "user1", DisplayName: "User One", Role: "user", IsActive: true, CreatedAt: now, UpdatedAt: now},
		{ID: "u2", Email: "b@test.com", Username: "user2", DisplayName: "User Two", Role: "admin", IsActive: true, CreatedAt: now, UpdatedAt: now},
	}

	params := ListUsersParams{Page: 1, PageSize: 20, SortBy: "created_at", SortOrder: "desc"}
	mockRepo.On("ListUsers", mock.Anything, params).Return(users, 2, nil)

	resp, err := svc.AdminListUsers(context.Background(), params)

	assert.NoError(t, err)
	assert.Equal(t, 2, resp.Total)
	assert.Len(t, resp.Items, 2)
	assert.Equal(t, "User One", resp.Items[0].DisplayName)
	assert.Equal(t, "admin", resp.Items[1].Role)
	mockRepo.AssertExpectations(t)
}

func TestService_AdminUpdateUser_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	role := "admin"
	active := true

	now := time.Now()
	updatedUser := User{
		ID: "u1", Email: "a@test.com", Username: "user1", DisplayName: "User One",
		Role: "admin", IsActive: true, CreatedAt: now, UpdatedAt: now,
	}

	mockRepo.On("UpdateUser", mock.Anything, "u1", mock.MatchedBy(func(m map[string]any) bool {
		return m["role"] == "admin" && m["is_active"] == true
	})).Return(nil)
	mockRepo.On("FindUserByID", mock.Anything, "u1").Return(updatedUser, nil)

	item, err := svc.AdminUpdateUser(context.Background(), "u1", AdminUpdateUserRequest{
		Role:     &role,
		IsActive: &active,
	})

	assert.NoError(t, err)
	assert.Equal(t, "admin", item.Role)
	assert.True(t, item.IsActive)
	mockRepo.AssertExpectations(t)
}

func TestService_AdminDeleteUser_Success(t *testing.T) {
	mockRepo := new(mockRepo)
	tokens := NewTokenManager("secret-a", "secret-r", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(mockRepo, tokens)

	mockRepo.On("DeleteUser", mock.Anything, "u1").Return(nil)

	err := svc.AdminDeleteUser(context.Background(), "u1")

	assert.NoError(t, err)
	mockRepo.AssertExpectations(t)
}

func TestService_Refresh_RotatesSessionAtomically(t *testing.T) {
	repo := new(mockRepo)
	tokens := NewTokenManager("access-secret", "refresh-secret", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(repo, tokens)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	oldToken, _, err := tokens.GenerateRefreshToken(user)
	assert.NoError(t, err)

	repo.On("FindSessionByRefreshTokenAny", mock.Anything, oldToken).
		Return(AuthSession{ID: "session-1", UserID: "user-1"}, nil)
	repo.On("CountActiveSessions", mock.Anything, "user-1").Return(0, nil)
	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)
	// Rotation must go through RotateSession, never CreateSession.
	repo.On("RotateSession", mock.Anything, "session-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("session-2", true, nil)

	resp, err := svc.Refresh(context.Background(), RefreshRequest{RefreshToken: oldToken}, "agent", "127.0.0.1")
	assert.NoError(t, err)
	assert.NotEmpty(t, resp.RefreshToken)
	assert.NotEqual(t, oldToken, resp.RefreshToken)
	repo.AssertExpectations(t)
}

func TestService_Refresh_RejectsReusedToken(t *testing.T) {
	repo := new(mockRepo)
	tokens := NewTokenManager("access-secret", "refresh-secret", 15*time.Minute, 7*24*time.Hour)
	svc := NewService(repo, tokens)

	user := User{ID: "user-1", Email: "test@example.com", Role: "user", IsActive: true}
	oldToken, _, err := tokens.GenerateRefreshToken(user)
	assert.NoError(t, err)

	revokedAt := time.Now().Add(-time.Minute)

	repo.On("FindSessionByRefreshTokenAny", mock.Anything, oldToken).
		Return(AuthSession{ID: "session-1", UserID: "user-1", RevokedAt: &revokedAt}, nil)
	repo.On("CountActiveSessions", mock.Anything, "user-1").Return(0, nil)
	repo.On("FindUserByID", mock.Anything, "user-1").Return(user, nil)
	repo.On("RotateSession", mock.Anything, "session-1", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("", false, nil)
	repo.On("RevokeSession", mock.Anything, "session-1", "refresh token reuse").Return(true, nil)

	_, err = svc.Refresh(context.Background(), RefreshRequest{RefreshToken: oldToken}, "agent", "127.0.0.1")
	assert.Error(t, err)
	var ae *apperrors.AppError
	assert.ErrorAs(t, err, &ae)
	assert.Equal(t, http.StatusUnauthorized, ae.StatusCode)
	repo.AssertExpectations(t)
}

func TestRepoInterface_FindUserByPhone(t *testing.T) {
	repo := new(mockRepo)
	ctx := context.Background()

	existing := User{ID: "u1", Phone: strPtr("+989123456789"), Status: UserStatusActive}
	repo.On("FindUserByPhone", ctx, "+989123456789").Return(existing, nil)

	u, err := repo.FindUserByPhone(ctx, "+989123456789")
	assert.NoError(t, err)
	assert.Equal(t, "u1", u.ID)
	assert.Equal(t, "+989123456789", *u.Phone)
	repo.AssertExpectations(t)

	repo.On("FindUserByPhone", ctx, "+989999999999").Return(User{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "user not found", nil))
	_, err = repo.FindUserByPhone(ctx, "+989999999999")
	assert.Error(t, err)
	repo.AssertExpectations(t)
}

func TestRepoInterface_CreateUserWithPhone(t *testing.T) {
	repo := new(mockRepo)
	ctx := context.Background()

	newUser := User{Phone: strPtr("+989123456789"), Role: "user", Status: UserStatusActive}
	created := User{ID: "u-new", Phone: strPtr("+989123456789"), PhoneVerifiedAt: timePtr(time.Now()), Role: "user", Status: UserStatusActive}
	repo.On("CreateUserWithPhone", ctx, newUser).Return(created, nil)

	u, err := repo.CreateUserWithPhone(ctx, newUser)
	assert.NoError(t, err)
	assert.Equal(t, "u-new", u.ID)
	assert.NotNil(t, u.PhoneVerifiedAt)
	repo.AssertExpectations(t)
}

func TestOtpErrorCodes(t *testing.T) {
	assert.Equal(t, "INVALID_PHONE", string(CodeInvalidPhone))
	assert.Equal(t, "OTP_INVALID", string(CodeOTPInvalid))
	assert.Equal(t, "OTP_EXPIRED", string(CodeOTPExpired))
	assert.Equal(t, "OTP_ATTEMPTS_EXCEEDED", string(CodeOTPAttemptsExceeded))
	assert.Equal(t, "RATE_LIMITED", string(CodeRateLimited))
	assert.Equal(t, "SMS_TEMPORARILY_UNAVAILABLE", string(CodeSmsTemporarilyUnavailable))
	assert.Equal(t, "ACCOUNT_SUSPENDED", string(CodeAccountSuspended))
	assert.Equal(t, "ACCOUNT_DISABLED", string(CodeAccountDisabled))
	assert.Equal(t, "INVITE_REQUIRED", string(CodeInviteRequired))

	var ae *apperrors.AppError
	assert.ErrorAs(t, ErrInvalidPhone(), &ae)
	assert.Equal(t, http.StatusBadRequest, ae.StatusCode)
	assert.Equal(t, string(CodeInvalidPhone), ae.Code)

	assert.ErrorAs(t, ErrOTPInvalid(), &ae)
	assert.Equal(t, http.StatusUnauthorized, ae.StatusCode)

	assert.ErrorAs(t, ErrOTPExpired(), &ae)
	assert.Equal(t, http.StatusGone, ae.StatusCode)

	assert.ErrorAs(t, ErrOTPAttemptsExceeded(), &ae)
	assert.Equal(t, http.StatusForbidden, ae.StatusCode)

	assert.ErrorAs(t, ErrRateLimited(60), &ae)
	assert.Equal(t, http.StatusTooManyRequests, ae.StatusCode)
	assert.Equal(t, 60, ae.Details.(map[string]any)["retry_after"])

	assert.ErrorAs(t, ErrSmsTemporarilyUnavailable(), &ae)
	assert.Equal(t, http.StatusServiceUnavailable, ae.StatusCode)

	assert.ErrorAs(t, ErrAccountSuspended(), &ae)
	assert.Equal(t, http.StatusForbidden, ae.StatusCode)

	assert.ErrorAs(t, ErrAccountDisabled(), &ae)
	assert.Equal(t, http.StatusForbidden, ae.StatusCode)

	assert.ErrorAs(t, ErrInviteRequired(), &ae)
	assert.Equal(t, http.StatusForbidden, ae.StatusCode)
}

func strPtr(s string) *string { return &s }

func timePtr(t time.Time) *time.Time { return &t }
