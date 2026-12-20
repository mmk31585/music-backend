package otp

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/platform/events"
	smsfake "github.com/mmk31585/music-backend/internal/platform/sms/fake"
	"github.com/mmk31585/music-backend/internal/platform/sms/limiter"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeOTPService is an in-memory otpServiceAPI for unit tests.
type fakeOTPService struct {
	mu       sync.Mutex
	requests map[string]*OTPRequest
	codes    map[string]string
	codeTTL  time.Duration
	resend   time.Duration
}

func newFakeOTPService() *fakeOTPService {
	return &fakeOTPService{
		requests: make(map[string]*OTPRequest),
		codes:    make(map[string]string),
		codeTTL:  120 * time.Second,
		resend:   60 * time.Second,
	}
}

func (f *fakeOTPService) Issue(_ context.Context, phone, purpose, deviceID, ip string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := uuid.NewString()
	code := "123456"
	req := &OTPRequest{
		ID:          id,
		Phone:       phone,
		Purpose:     purpose,
		ExpiresAt:   time.Now().Add(f.codeTTL),
		MaxAttempts: 5,
		CreatedAt:   time.Now(),
	}
	f.requests[id] = req
	f.codes[id] = code
	return id, code, nil
}

func (f *fakeOTPService) Verify(_ context.Context, requestID, code string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.requests[requestID]
	if !ok {
		return false, ErrOTPNotFound
	}
	if req.ConsumedAt != nil {
		return false, ErrOTPConsumed
	}
	if req.InvalidatedAt != nil {
		return false, ErrOTPInvalidated
	}
	if time.Now().After(req.ExpiresAt) {
		return false, ErrOTPExpired
	}
	if req.Attempts >= req.MaxAttempts {
		return false, ErrOTPMaxAttempts
	}
	req.Attempts++
	if f.codes[requestID] != code {
		if req.Attempts >= req.MaxAttempts {
			now := time.Now()
			req.InvalidatedAt = &now
			return false, ErrOTPMaxAttempts
		}
		return false, nil
	}
	now := time.Now()
	req.ConsumedAt = &now
	return true, nil
}

func (f *fakeOTPService) FindRequest(_ context.Context, requestID string) (*OTPRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.requests[requestID]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	cp := *req
	return &cp, nil
}

func (f *fakeOTPService) FindRequestsByPhone(_ context.Context, phone string) ([]*OTPRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*OTPRequest
	for _, r := range f.requests {
		if r.Phone == phone {
			cp := *r
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *fakeOTPService) CodeTTL() time.Duration           { return f.codeTTL }
func (f *fakeOTPService) ResendMinInterval() time.Duration { return f.resend }

// fakeAuthRepo is an in-memory auth.RepositoryInterface for OTP flow unit tests.
type fakeAuthRepo struct {
	mu            sync.Mutex
	usersByPhone  map[string]auth.User
	usersByName   map[string]auth.User
	usersByID     map[string]auth.User
	sessions      map[string]auth.AuthSession
	updatedFields map[string]map[string]any
	updateUserErr error
}

func newFakeAuthRepo() *fakeAuthRepo {
	return &fakeAuthRepo{
		usersByPhone:  make(map[string]auth.User),
		usersByName:   make(map[string]auth.User),
		usersByID:     make(map[string]auth.User),
		sessions:      make(map[string]auth.AuthSession),
		updatedFields: make(map[string]map[string]any),
	}
}

func (r *fakeAuthRepo) seedUser(u auth.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.usersByID[u.ID] = u
	r.usersByName[u.Username] = u
	if u.Phone != nil {
		r.usersByPhone[*u.Phone] = u
	}
}

func (r *fakeAuthRepo) FindUserByPhone(_ context.Context, phone string) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.usersByPhone[phone]
	if !ok {
		return auth.User{}, pgx.ErrNoRows
	}
	return u, nil
}

func (r *fakeAuthRepo) CreateUserWithPhone(_ context.Context, user auth.User) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.usersByName[user.Username]; exists {
		return auth.User{}, auth.ErrUsernameTaken()
	}
	if user.Phone != nil {
		if _, exists := r.usersByPhone[*user.Phone]; exists {
			return auth.User{}, auth.ErrPhoneAlreadyRegistered()
		}
	}
	now := time.Now()
	user.ID = uuid.NewString()
	user.IsActive = true
	user.PhoneVerifiedAt = &now
	user.CreatedAt = now
	user.UpdatedAt = now
	r.usersByID[user.ID] = user
	r.usersByName[user.Username] = user
	if user.Phone != nil {
		r.usersByPhone[*user.Phone] = user
	}
	return user, nil
}

func (r *fakeAuthRepo) CreateSession(_ context.Context, userID, rt string, ua, ip *string, exp time.Time) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sid := uuid.NewString()
	r.sessions[sid] = auth.AuthSession{
		ID:               sid,
		UserID:           userID,
		RefreshTokenHash: auth.HashToken(rt),
		UserAgent:        ua,
		IPAddress:        ip,
		ExpiresAt:        exp,
	}
	return sid, nil
}

func (r *fakeAuthRepo) CountActiveSessions(_ context.Context, userID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.sessions {
		if s.UserID == userID && s.RevokedAt == nil {
			n++
		}
	}
	return n, nil
}

func (r *fakeAuthRepo) ListSessionsForUser(_ context.Context, userID string) ([]auth.AuthSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []auth.AuthSession
	for _, s := range r.sessions {
		if s.UserID == userID && s.RevokedAt == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *fakeAuthRepo) RevokeSession(_ context.Context, sessionID, _ string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[sessionID]; ok {
		now := time.Now()
		s.RevokedAt = &now
		r.sessions[sessionID] = s
		return true, nil
	}
	return false, nil
}

func (r *fakeAuthRepo) UpdateUser(_ context.Context, id string, updates map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.updateUserErr != nil {
		return r.updateUserErr
	}
	r.updatedFields[id] = updates
	return nil
}

// Remaining unused RepositoryInterface methods.
func (r *fakeAuthRepo) CreateUser(context.Context, auth.User) (auth.User, error) {
	return auth.User{}, nil
}
func (r *fakeAuthRepo) FindUserByEmailOrUsername(context.Context, string) (auth.User, error) {
	return auth.User{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) FindUserByID(context.Context, string) (auth.User, error) {
	return auth.User{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) FindPublicUser(context.Context, string) (auth.User, error) {
	return auth.User{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) FindValidSessionByRefreshToken(context.Context, string) (auth.AuthSession, error) {
	return auth.AuthSession{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) RevokeSessionByRefreshToken(context.Context, string) (string, error) {
	return "", nil
}
func (r *fakeAuthRepo) RevokeSessionByID(context.Context, string) (bool, error) { return false, nil }
func (r *fakeAuthRepo) RotateSession(context.Context, string, string, *string, *string, time.Time) (string, bool, error) {
	return "", false, nil
}
func (r *fakeAuthRepo) CreateSessionWithFamily(context.Context, string, string, string, string, string, string, string, string, time.Time, *string) (string, error) {
	return "", nil
}
func (r *fakeAuthRepo) FindSessionByID(context.Context, string) (auth.AuthSession, error) {
	return auth.AuthSession{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) FindSessionByRefreshTokenAny(context.Context, string) (auth.AuthSession, error) {
	return auth.AuthSession{}, pgx.ErrNoRows
}
func (r *fakeAuthRepo) RevokeAllSessionsForUser(context.Context, string, string) ([]string, error) {
	return nil, nil
}
func (r *fakeAuthRepo) RevokeTokenFamily(context.Context, string, string) ([]string, error) {
	return nil, nil
}
func (r *fakeAuthRepo) UpdateLastUsed(context.Context, string) error              { return nil }
func (r *fakeAuthRepo) MarkSessionReplaced(context.Context, string, string) error { return nil }
func (r *fakeAuthRepo) ListUsers(context.Context, auth.ListUsersParams) ([]auth.User, int, error) {
	return nil, 0, nil
}
func (r *fakeAuthRepo) UpdateUserStatus(context.Context, string, string, string) error { return nil }
func (r *fakeAuthRepo) CountUsersByRole(context.Context, string) (int, error)          { return 0, nil }
func (r *fakeAuthRepo) UpdatePassword(context.Context, string, string) error           { return nil }
func (r *fakeAuthRepo) DeleteUser(context.Context, string) error                       { return nil }
func (r *fakeAuthRepo) BeginTx(context.Context) (pgx.Tx, error)                        { return nil, nil }
func (r *fakeAuthRepo) ListAuditLogs(context.Context, string, string, string, int, int) ([]auth.AuditLogEntry, int, error) {
	return nil, 0, nil
}

type noopLimiter struct{}

func (noopLimiter) CheckSend(context.Context, string, string, string, string) (limiter.Allowed, error) {
	return limiter.Allowed{Allowed: true}, nil
}
func (noopLimiter) RecordSend(context.Context, string, string, string, string) error { return nil }
func (noopLimiter) CheckVerifyAllowed(context.Context, string) (limiter.Allowed, error) {
	return limiter.Allowed{Allowed: true}, nil
}
func (noopLimiter) RecordVerifyFailure(context.Context, string) error { return nil }

type recordingPublisher struct {
	mu     sync.Mutex
	events []events.Event
}

func (p *recordingPublisher) Publish(_ context.Context, evt events.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, evt)
	return nil
}

func newTestOTPFlow(t *testing.T) (*OTPFlowService, *fakeOTPService, *fakeAuthRepo, *auth.TokenManager, *recordingPublisher) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	tm := auth.NewTokenManager(
		"test-access-secret-32-bytes-long!!!!",
		"test-refresh-secret-32-bytes-long!!!",
		15*time.Minute,
		30*24*time.Hour,
	).WithRedis(rdb)

	otpSvc := newFakeOTPService()
	repo := newFakeAuthRepo()
	pub := &recordingPublisher{}
	flow := newOTPFlowService(otpSvc, repo, tm, noopLimiter{}, smsfake.New(), auth.DefaultAuditRecorder(), false, nil).
		WithPublisher(pub)
	return flow, otpSvc, repo, tm, pub
}

func TestOTPFlow_NewUserTwoStepSignup_WithUsernameConflictRetryAndReplayProtection(t *testing.T) {
	t.Parallel()

	flow, _, repo, _, pub := newTestOTPFlow(t)
	ctx := context.Background()

	// Seed another user with username "taken_name" to verify conflict retry UX.
	otherPhone := "+989120000000"
	repo.seedUser(auth.User{
		ID:       uuid.NewString(),
		Phone:    &otherPhone,
		Username: "taken_name",
		Role:     auth.UserRoleUser,
		Status:   auth.UserStatusActive,
		IsActive: true,
	})

	// Step 1a: Request OTP for a new phone.
	reqRes, err := flow.RequestOTP(ctx, "09123456789", "dev-1", "127.0.0.1", "login")
	require.NoError(t, err)
	require.NotEmpty(t, reqRes.RequestID)

	// Step 1b: Verify OTP with Persian digits ("۱۲۳۴۵۶") → new user gets completionToken, NO tokens yet.
	verifyRes, err := flow.VerifyOTP(ctx, reqRes.RequestID, "۱۲۳۴۵۶", "", "TestAgent/1.0", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, verifyRes.IsNewUser)
	assert.True(t, verifyRes.RequiresCompletion)
	assert.NotEmpty(t, verifyRes.CompletionToken)
	assert.Greater(t, verifyRes.CompletionExpiresIn, int64(0))
	assert.Nil(t, verifyRes.User)
	assert.Empty(t, verifyRes.AccessToken)
	assert.Empty(t, verifyRes.RefreshToken)

	// Step 2a: Invalid username format → 422 INVALID_USERNAME, token stays reusable.
	_, err = flow.CompleteOTP(ctx, verifyRes.CompletionToken, "_bad!", "", "TestAgent/1.0", "127.0.0.1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnprocessableEntity, appErr.StatusCode)
	assert.Equal(t, string(auth.CodeInvalidUsername), appErr.Code)

	// Step 2b: Taken username → 409 USERNAME_TAKEN, token stays reusable!
	_, err = flow.CompleteOTP(ctx, verifyRes.CompletionToken, "taken_name", "", "TestAgent/1.0", "127.0.0.1")
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusConflict, appErr.StatusCode)
	assert.Equal(t, string(auth.CodeUsernameTaken), appErr.Code)

	// Step 2c: Valid available username using the SAME completionToken → succeeds!
	completeRes, err := flow.CompleteOTP(ctx, verifyRes.CompletionToken, "Ali_Music", "Ali", "TestAgent/1.0", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, completeRes.IsNewUser)
	assert.False(t, completeRes.RequiresCompletion)
	require.NotNil(t, completeRes.User)
	assert.Equal(t, "ali_music", completeRes.User.Username)
	assert.Equal(t, "+989123456789", completeRes.User.Phone)
	assert.NotEmpty(t, completeRes.AccessToken)
	assert.NotEmpty(t, completeRes.RefreshToken)
	assert.NotEmpty(t, completeRes.SessionID)
	assert.NotEqual(t, reqRes.RequestID, completeRes.SessionID)
	assert.Contains(t, repo.sessions, completeRes.SessionID)
	assert.Len(t, pub.events, 1)

	// Step 2d: Replaying the same completionToken MUST fail with 401 COMPLETION_TOKEN_INVALID.
	_, err = flow.CompleteOTP(ctx, verifyRes.CompletionToken, "another_name", "", "TestAgent/1.0", "127.0.0.1")
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
	assert.Equal(t, string(auth.CodeCompletionTokenInvalid), appErr.Code)
}

func TestOTPFlow_ExistingUserLogsInDirectlyWithRealSessionID(t *testing.T) {
	t.Parallel()

	flow, _, repo, _, _ := newTestOTPFlow(t)
	ctx := context.Background()

	p := "+989123456789"
	repo.seedUser(auth.User{
		ID:       uuid.NewString(),
		Phone:    &p,
		Username: "existing_user",
		Role:     auth.UserRoleUser,
		Status:   auth.UserStatusActive,
		IsActive: true,
	})

	reqRes, err := flow.RequestOTP(ctx, p, "dev-1", "127.0.0.1", "login")
	require.NoError(t, err)

	verifyRes, err := flow.VerifyOTP(ctx, reqRes.RequestID, "123456", "", "TestAgent/1.0", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, verifyRes.IsNewUser)
	assert.False(t, verifyRes.RequiresCompletion)
	assert.Empty(t, verifyRes.CompletionToken)
	require.NotNil(t, verifyRes.User)
	assert.Equal(t, "existing_user", verifyRes.User.Username)
	assert.NotEmpty(t, verifyRes.AccessToken)
	assert.NotEmpty(t, verifyRes.RefreshToken)
	assert.NotEqual(t, reqRes.RequestID, verifyRes.SessionID, "SessionID must be the auth_sessions ID, not the OTP request ID")
	assert.Contains(t, repo.sessions, verifyRes.SessionID)
}

func TestOTPFlow_ExistingSuspendedOrDisabledUserRejected(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		status   string
		isActive bool
		wantCode string
	}{
		{name: "suspended", status: auth.UserStatusSuspended, isActive: false, wantCode: string(auth.CodeAccountSuspended)},
		{name: "disabled", status: auth.UserStatusDisabled, isActive: false, wantCode: string(auth.CodeAccountDisabled)},
		{name: "inactive flag", status: auth.UserStatusActive, isActive: false, wantCode: string(auth.CodeAccountDisabled)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			flow, _, repo, _, _ := newTestOTPFlow(t)
			ctx := context.Background()

			p := "+989123456789"
			repo.seedUser(auth.User{
				ID:       uuid.NewString(),
				Phone:    &p,
				Username: "blocked",
				Role:     auth.UserRoleUser,
				Status:   tt.status,
				IsActive: tt.isActive,
			})

			reqRes, err := flow.RequestOTP(ctx, p, "dev-1", "127.0.0.1", "login")
			require.NoError(t, err)

			_, err = flow.VerifyOTP(ctx, reqRes.RequestID, "123456", "", "ua", "127.0.0.1")
			require.Error(t, err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
			assert.Equal(t, tt.wantCode, appErr.Code)
		})
	}
}

func TestOTPFlow_LinkPhoneVerifiesActiveRequest(t *testing.T) {
	t.Parallel()

	flow, _, repo, _, _ := newTestOTPFlow(t)
	ctx := context.Background()

	uid := uuid.NewString()
	_, err := flow.RequestOTP(ctx, "09129998877", "dev-1", "127.0.0.1", "login")
	require.NoError(t, err)

	err = flow.LinkPhone(ctx, uid, "09129998877", "123456", "dev-1", "127.0.0.1")
	require.NoError(t, err)

	updated := repo.updatedFields[uid]
	require.NotNil(t, updated)
	assert.Equal(t, "+989129998877", updated["phone"])
	assert.NotNil(t, updated["phone_verified_at"])
}

type stubLimiter struct {
	checkSendFn           func(ctx context.Context, phone, deviceID, ip, purpose string) (limiter.Allowed, error)
	recordSendFn          func(ctx context.Context, phone, deviceID, ip, purpose string) error
	checkVerifyAllowedFn  func(ctx context.Context, phone string) (limiter.Allowed, error)
	recordVerifyFailureFn func(ctx context.Context, phone string) error
	verifyFailures        int
	mu                    sync.Mutex
}

func (l *stubLimiter) CheckSend(ctx context.Context, phone, deviceID, ip, purpose string) (limiter.Allowed, error) {
	if l.checkSendFn != nil {
		return l.checkSendFn(ctx, phone, deviceID, ip, purpose)
	}
	return limiter.Allowed{Allowed: true}, nil
}

func (l *stubLimiter) RecordSend(ctx context.Context, phone, deviceID, ip, purpose string) error {
	if l.recordSendFn != nil {
		return l.recordSendFn(ctx, phone, deviceID, ip, purpose)
	}
	return nil
}

func (l *stubLimiter) CheckVerifyAllowed(ctx context.Context, phone string) (limiter.Allowed, error) {
	if l.checkVerifyAllowedFn != nil {
		return l.checkVerifyAllowedFn(ctx, phone)
	}
	return limiter.Allowed{Allowed: true}, nil
}

func (l *stubLimiter) RecordVerifyFailure(ctx context.Context, phone string) error {
	l.mu.Lock()
	l.verifyFailures++
	l.mu.Unlock()
	if l.recordVerifyFailureFn != nil {
		return l.recordVerifyFailureFn(ctx, phone)
	}
	return nil
}

type recordingAudit struct {
	mu     sync.Mutex
	events []string
}

func (a *recordingAudit) Record(_ context.Context, eventType string, _ *string, _ map[string]any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, eventType)
	return nil
}

func (a *recordingAudit) RecordWithTx(_ context.Context, _ pgx.Tx, eventType string, _ *string, _ *string, _ map[string]any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, eventType)
	return nil
}

func (a *recordingAudit) hasEvent(evt string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.events {
		if e == evt {
			return true
		}
	}
	return false
}

func TestOTPFlow_ResendOTP_PreservesPurposeAndRejectsConsumedOrInvalidated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("preserves original purpose from FindRequest", func(t *testing.T) {
		t.Parallel()
		flow, otpSvc, _, _, _ := newTestOTPFlow(t)

		reqRes, err := flow.RequestOTP(ctx, "09123456789", "dev-1", "127.0.0.1", "reset")
		require.NoError(t, err)

		// Handler passes "" so ResendOTP must reuse "reset" from FindRequest.
		resendRes, err := flow.ResendOTP(ctx, reqRes.RequestID, "dev-1", "127.0.0.1", "")
		require.NoError(t, err)
		require.NotEqual(t, reqRes.RequestID, resendRes.RequestID)

		reissued, err := otpSvc.FindRequest(ctx, resendRes.RequestID)
		require.NoError(t, err)
		assert.Equal(t, "reset", reissued.Purpose)
	})

	t.Run("rejects consumed request with 404 OTP_NOT_FOUND", func(t *testing.T) {
		t.Parallel()
		flow, otpSvc, _, _, _ := newTestOTPFlow(t)

		reqRes, err := flow.RequestOTP(ctx, "09123456789", "dev-1", "127.0.0.1", "login")
		require.NoError(t, err)
		now := time.Now()
		otpSvc.mu.Lock()
		otpSvc.requests[reqRes.RequestID].ConsumedAt = &now
		otpSvc.mu.Unlock()

		_, err = flow.ResendOTP(ctx, reqRes.RequestID, "dev-1", "127.0.0.1", "")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusNotFound, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPNotFound), appErr.Code)
	})

	t.Run("rejects invalidated request with 404 OTP_NOT_FOUND", func(t *testing.T) {
		t.Parallel()
		flow, otpSvc, _, _, _ := newTestOTPFlow(t)

		reqRes, err := flow.RequestOTP(ctx, "09123456789", "dev-1", "127.0.0.1", "login")
		require.NoError(t, err)
		now := time.Now()
		otpSvc.mu.Lock()
		otpSvc.requests[reqRes.RequestID].InvalidatedAt = &now
		otpSvc.mu.Unlock()

		_, err = flow.ResendOTP(ctx, reqRes.RequestID, "dev-1", "127.0.0.1", "")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusNotFound, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPNotFound), appErr.Code)
	})

	t.Run("missing request returns 404 OTP_NOT_FOUND", func(t *testing.T) {
		t.Parallel()
		flow, _, _, _, _ := newTestOTPFlow(t)

		_, err := flow.ResendOTP(ctx, "nonexistent-id", "dev-1", "127.0.0.1", "")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusNotFound, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPNotFound), appErr.Code)
	})
}

func TestOTPFlow_RecordSendErrorsAbortWithoutDispatchingSMS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tests := []struct {
		name       string
		recordErr  error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "ErrOverCap maps to 429 RATE_LIMITED",
			recordErr:  limiter.ErrOverCap,
			wantStatus: http.StatusTooManyRequests,
			wantCode:   string(auth.CodeRateLimited),
		},
		{
			name:       "store failure maps to 503 SMS_TEMPORARILY_UNAVAILABLE",
			recordErr:  errors.New("redis write failed"),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   string(auth.CodeSmsTemporarilyUnavailable),
		},
	}

	for _, tt := range tests {
		t.Run("RequestOTP/"+tt.name, func(t *testing.T) {
			t.Parallel()
			tm := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
			otpSvc := newFakeOTPService()
			smsProv := smsfake.New()
			lim := &stubLimiter{
				recordSendFn: func(context.Context, string, string, string, string) error { return tt.recordErr },
			}
			flow := newOTPFlowService(otpSvc, newFakeAuthRepo(), tm, lim, smsProv, auth.DefaultAuditRecorder(), false, nil)

			_, err := flow.RequestOTP(ctx, "09123456789", "dev-1", "127.0.0.1", "login")
			require.Error(t, err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, tt.wantStatus, appErr.StatusCode)
			assert.Equal(t, tt.wantCode, appErr.Code)

			time.Sleep(20 * time.Millisecond)
			assert.Empty(t, smsProv.Messages(), "SMS must never be dispatched when RecordSend fails")
		})

		t.Run("ResendOTP/"+tt.name, func(t *testing.T) {
			t.Parallel()
			tm := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
			otpSvc := newFakeOTPService()
			smsProv := smsfake.New()
			origID, _, err := otpSvc.Issue(ctx, "+989123456789", "login", "dev-1", "127.0.0.1")
			require.NoError(t, err)

			lim := &stubLimiter{
				recordSendFn: func(context.Context, string, string, string, string) error { return tt.recordErr },
			}
			flow := newOTPFlowService(otpSvc, newFakeAuthRepo(), tm, lim, smsProv, auth.DefaultAuditRecorder(), false, nil)

			_, err = flow.ResendOTP(ctx, origID, "dev-1", "127.0.0.1", "")
			require.Error(t, err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, tt.wantStatus, appErr.StatusCode)
			assert.Equal(t, tt.wantCode, appErr.Code)

			time.Sleep(20 * time.Millisecond)
			assert.Empty(t, smsProv.Messages(), "SMS must never be dispatched when ResendOTP RecordSend fails")
		})
	}
}

func TestOTPFlow_VerifyOTP_LockoutAndErrorMappings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("verify lockout returns 403 OTP_ATTEMPTS_EXCEEDED", func(t *testing.T) {
		t.Parallel()
		tm := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
		otpSvc := newFakeOTPService()
		reqID, _, _ := otpSvc.Issue(ctx, "+989123456789", "login", "dev-1", "127.0.0.1")
		lim := &stubLimiter{
			checkVerifyAllowedFn: func(context.Context, string) (limiter.Allowed, error) {
				return limiter.Allowed{Allowed: false, Reason: "verify locked"}, nil
			},
		}
		flow := newOTPFlowService(otpSvc, newFakeAuthRepo(), tm, lim, smsfake.New(), auth.DefaultAuditRecorder(), false, nil)

		_, err := flow.VerifyOTP(ctx, reqID, "123456", "", "ua", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPAttemptsExceeded), appErr.Code)
	})

	t.Run("error mappings cover expired, consumed, invalidated, max attempts, not found", func(t *testing.T) {
		t.Parallel()
		lim := &stubLimiter{}
		cases := []struct {
			err        error
			wantStatus int
			wantCode   string
		}{
			{ErrOTPExpired, http.StatusGone, string(auth.CodeOTPExpired)},
			{ErrOTPConsumed, http.StatusUnauthorized, string(auth.CodeOTPInvalid)},
			{ErrOTPInvalidated, http.StatusUnauthorized, string(auth.CodeOTPInvalid)},
			{ErrOTPMaxAttempts, http.StatusForbidden, string(auth.CodeOTPAttemptsExceeded)},
			{ErrOTPNotFound, http.StatusNotFound, string(auth.CodeOTPNotFound)},
		}
		for _, tc := range cases {
			mapped := mapOTPVerifyError(ctx, lim, "+989123456789", tc.err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, mapped, &appErr)
			assert.Equal(t, tc.wantStatus, appErr.StatusCode)
			assert.Equal(t, tc.wantCode, appErr.Code)
		}
		assert.Equal(t, 1, lim.verifyFailures)
	})
}

func TestOTPFlow_LRUEvictionMarksRedisSessionRevoked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	flow, _, repo, tm, _ := newTestOTPFlow(t)
	flow.WithMaxActiveSessions(1)

	p := "+989123456789"
	uid := uuid.NewString()
	repo.seedUser(auth.User{
		ID:       uid,
		Phone:    &p,
		Username: "evict_user",
		Role:     auth.UserRoleListener,
		Status:   auth.UserStatusActive,
		IsActive: true,
	})
	oldSessID, err := repo.CreateSession(ctx, uid, "old-rt", nil, nil, time.Now().Add(time.Hour))
	require.NoError(t, err)

	reqRes, err := flow.RequestOTP(ctx, p, "dev-1", "127.0.0.1", "login")
	require.NoError(t, err)

	verifyRes, err := flow.VerifyOTP(ctx, reqRes.RequestID, "123456", "", "ua", "127.0.0.1")
	require.NoError(t, err)
	assert.NotEqual(t, oldSessID, verifyRes.SessionID)

	revoked, err := tm.IsSessionRevoked(ctx, oldSessID)
	require.NoError(t, err)
	assert.True(t, revoked, "evicted LRU session must be marked revoked in Redis")
}

func TestOTPFlow_CompleteOTP_ExpiredForgedRedisDownAndRetryAbuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("expired completion token returns 410", func(t *testing.T) {
		t.Parallel()
		flow, _, _, tm, _ := newTestOTPFlow(t)
		tm.WithCompletionTTL(10 * time.Millisecond)
		tok, _, err := tm.GenerateCompletionToken("+989123456789", "req-exp")
		require.NoError(t, err)
		time.Sleep(25 * time.Millisecond)

		_, err = flow.CompleteOTP(ctx, tok, "valid_user", "Valid", "ua", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusGone, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeCompletionTokenExpired), appErr.Code)
	})

	t.Run("forged or access token rejected with 401", func(t *testing.T) {
		t.Parallel()
		flow, _, _, tm, _ := newTestOTPFlow(t)
		at, _, err := tm.GenerateAccessToken(auth.User{ID: "u-1", Role: auth.UserRoleListener}, "s-1")
		require.NoError(t, err)

		for _, bad := range []string{"not-a-jwt", at} {
			_, err = flow.CompleteOTP(ctx, bad, "valid_user", "Valid", "ua", "127.0.0.1")
			require.Error(t, err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
			assert.Equal(t, string(auth.CodeCompletionTokenInvalid), appErr.Code)
		}
	})

	t.Run("replayed completion token rejected via DB fallback when Redis is nil", func(t *testing.T) {
		t.Parallel()
		tmNoRedis := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
		repo := newFakeAuthRepo()
		flow := newOTPFlowService(newFakeOTPService(), repo, tmNoRedis, noopLimiter{}, smsfake.New(), auth.DefaultAuditRecorder(), false, nil)

		tok, _, err := tmNoRedis.GenerateCompletionToken("+989123456789", "req-replay")
		require.NoError(t, err)

		// First redemption succeeds.
		_, err = flow.CompleteOTP(ctx, tok, "first_user", "First", "ua", "127.0.0.1")
		require.NoError(t, err)

		// Second redemption without Redis must STILL fail via FindUserByPhone check.
		_, err = flow.CompleteOTP(ctx, tok, "second_user", "Second", "ua", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeCompletionTokenInvalid), appErr.Code)
	})

	t.Run("excessive USERNAME_TAKEN retries invalidate completionToken", func(t *testing.T) {
		t.Parallel()
		flow, _, repo, tm, _ := newTestOTPFlow(t)
		other := "+989120000001"
		repo.seedUser(auth.User{
			ID:       uuid.NewString(),
			Phone:    &other,
			Username: "taken_probe",
			Role:     auth.UserRoleListener,
			Status:   auth.UserStatusActive,
			IsActive: true,
		})

		tok, _, err := tm.GenerateCompletionToken("+989123456789", "req-probe")
		require.NoError(t, err)

		for i := 0; i < maxCompletionRetries-1; i++ {
			_, err = flow.CompleteOTP(ctx, tok, "taken_probe", "", "ua", "127.0.0.1")
			require.Error(t, err)
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, string(auth.CodeUsernameTaken), appErr.Code)
		}

		// The maxCompletionRetries-th failure invalidates the completion token.
		_, err = flow.CompleteOTP(ctx, tok, "taken_probe", "", "ua", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeCompletionTokenInvalid), appErr.Code)

		// Even a valid username is now rejected because token was invalidated.
		_, err = flow.CompleteOTP(ctx, tok, "fresh_unused_name", "", "ua", "127.0.0.1")
		require.Error(t, err)
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, string(auth.CodeCompletionTokenInvalid), appErr.Code)
	})
}

func TestOTPFlow_LinkPhone_LockoutDuplicateExpiredPurposeAndAudit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("enforces CheckVerifyAllowed lockout", func(t *testing.T) {
		t.Parallel()
		tm := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
		otpSvc := newFakeOTPService()
		_, _, _ = otpSvc.Issue(ctx, "+989129998877", "link", "dev-1", "127.0.0.1")
		lim := &stubLimiter{
			checkVerifyAllowedFn: func(context.Context, string) (limiter.Allowed, error) {
				return limiter.Allowed{Allowed: false, Reason: "verify locked"}, nil
			},
		}
		flow := newOTPFlowService(otpSvc, newFakeAuthRepo(), tm, lim, smsfake.New(), auth.DefaultAuditRecorder(), false, nil)

		err := flow.LinkPhone(ctx, "u-1", "09129998877", "123456", "dev-1", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPAttemptsExceeded), appErr.Code)
	})

	t.Run("duplicate phone returns 409 PHONE_ALREADY_REGISTERED (precheck and race)", func(t *testing.T) {
		t.Parallel()
		flow, _, repo, _, _ := newTestOTPFlow(t)
		takenPhone := "+989129998877"
		repo.seedUser(auth.User{ID: "u-other", Phone: &takenPhone, Username: "other", Role: auth.UserRoleListener, Status: auth.UserStatusActive, IsActive: true})

		err := flow.LinkPhone(ctx, "u-1", "09129998877", "123456", "dev-1", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusConflict, appErr.StatusCode)
		assert.Equal(t, string(auth.CodePhoneAlreadyRegistered), appErr.Code)

		// Simulate race condition where UpdateUser returns ErrPhoneAlreadyRegistered.
		flow2, _, repo2, _, _ := newTestOTPFlow(t)
		_, err = flow2.RequestOTP(ctx, "09129998866", "dev-1", "127.0.0.1", "link")
		require.NoError(t, err)
		repo2.updateUserErr = auth.ErrPhoneAlreadyRegistered()
		err = flow2.LinkPhone(ctx, "u-1", "09129998866", "123456", "dev-1", "127.0.0.1")
		require.Error(t, err)
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusConflict, appErr.StatusCode)
		assert.Equal(t, string(auth.CodePhoneAlreadyRegistered), appErr.Code)
	})

	t.Run("rejects expired OTP and wrong purpose", func(t *testing.T) {
		t.Parallel()
		flow, otpSvc, _, _, _ := newTestOTPFlow(t)

		// Wrong purpose ("reset") must not be accepted for LinkPhone.
		_, err := flow.RequestOTP(ctx, "09129998855", "dev-1", "127.0.0.1", "reset")
		require.NoError(t, err)
		err = flow.LinkPhone(ctx, "u-1", "09129998855", "123456", "dev-1", "127.0.0.1")
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusNotFound, appErr.StatusCode)

		// Expired OTP returns 410 OTP_EXPIRED.
		reqRes, err := flow.RequestOTP(ctx, "09129998844", "dev-1", "127.0.0.1", "link")
		require.NoError(t, err)
		otpSvc.mu.Lock()
		otpSvc.requests[reqRes.RequestID].ExpiresAt = time.Now().Add(-time.Minute)
		otpSvc.mu.Unlock()
		err = flow.LinkPhone(ctx, "u-1", "09129998844", "123456", "dev-1", "127.0.0.1")
		require.Error(t, err)
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusGone, appErr.StatusCode)
		assert.Equal(t, string(auth.CodeOTPExpired), appErr.Code)
	})

	t.Run("records PHONE_LINKED audit event on success", func(t *testing.T) {
		t.Parallel()
		tm := auth.NewTokenManager("access-secret-32-bytes-long!!!!!!!!!", "refresh-secret-32-bytes-long!!!!!!!!", 15*time.Minute, 24*time.Hour)
		otpSvc := newFakeOTPService()
		repo := newFakeAuthRepo()
		aud := &recordingAudit{}
		flow := newOTPFlowService(otpSvc, repo, tm, noopLimiter{}, smsfake.New(), aud, false, nil)

		_, err := flow.RequestOTP(ctx, "09129998833", "dev-1", "127.0.0.1", "link")
		require.NoError(t, err)
		require.NoError(t, flow.LinkPhone(ctx, "u-1", "09129998833", "123456", "dev-1", "127.0.0.1"))
		assert.True(t, aud.hasEvent(auth.EventPhoneLinked))
	})
}
