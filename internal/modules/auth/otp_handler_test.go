package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/redis/go-redis/v9"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// mockOTPFlow implements OTPFlowServiceInterface for handler-level tests.
type mockOTPFlow struct {
	mock.Mock
}

func (m *mockOTPFlow) RequestOTP(ctx context.Context, phone, deviceID, ip, purpose string) (*OtpRequestResult, error) {
	args := m.Called(ctx, phone, deviceID, ip, purpose)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OtpRequestResult), args.Error(1)
}

func (m *mockOTPFlow) ResendOTP(ctx context.Context, requestID, deviceID, ip, purpose string) (*OtpRequestResult, error) {
	args := m.Called(ctx, requestID, deviceID, ip, purpose)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OtpRequestResult), args.Error(1)
}

func (m *mockOTPFlow) VerifyOTP(ctx context.Context, requestID, rawCode, username, userAgent, ip string) (*OtpVerifyResponse, error) {
	args := m.Called(ctx, requestID, rawCode, username, userAgent, ip)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OtpVerifyResponse), args.Error(1)
}

func (m *mockOTPFlow) CompleteOTP(ctx context.Context, completionToken, username, displayName, userAgent, ip string) (*OtpVerifyResponse, error) {
	args := m.Called(ctx, completionToken, username, displayName, userAgent, ip)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OtpVerifyResponse), args.Error(1)
}

func (m *mockOTPFlow) LinkPhone(ctx context.Context, userID, phone, code, deviceID, ip string) error {
	return m.Called(ctx, userID, phone, code, deviceID, ip).Error(0)
}

// newOTPHandlerRouter builds a router exercising the real handler against a
// mocked OTP flow service. Mirrors production wiring without needing Redis/Postgres.
func newOTPHandlerRouter(t *testing.T) (*Handler, *mockOTPFlow, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	h := NewHandler(nil, validator.New())
	h.logger = zap.NewNop()

	mockFlow := new(mockOTPFlow)
	h.WithOTPFlow(mockFlow, nil)

	r := gin.New()
	rg := r.Group("/api/v1")
	auth := rg.Group("/auth")
	auth.POST("/otp/request", h.RequestOTPHandler)
	auth.POST("/otp/verify", h.VerifyOTPHandler)
	auth.POST("/otp/resend", h.ResendOTPHandler)
	auth.POST("/otp/complete", h.CompleteAuthHandler)

	return h, mockFlow, r
}

func postJSONOTP(t *testing.T, r *gin.Engine, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		require.NoError(t, err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestOTPRequest_Success(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("RequestOTP", mock.Anything, "+989123456789", "dev1", mock.Anything, "login").
		Return(&OtpRequestResult{RequestID: "req-1", ExpiresIn: 120, ResendAfter: 60}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    "+989123456789",
		"deviceId": "dev1",
		"purpose":  "login",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			RequestID   string `json:"requestId"`
			ExpiresIn   int64  `json:"expiresIn"`
			ResendAfter int64  `json:"resendAfter"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, "req-1", resp.Data.RequestID)
	assert.Equal(t, int64(120), resp.Data.ExpiresIn)
	assert.Equal(t, int64(60), resp.Data.ResendAfter)
	mockFlow.AssertExpectations(t)
}

func TestOTPRequest_InvalidPhone(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("RequestOTP", mock.Anything, "not-a-phone", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, apperrors.New(http.StatusBadRequest, "INVALID_PHONE", "invalid phone number", nil))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone": "not-a-phone",
	})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	mockFlow.AssertExpectations(t)
}

func TestOTPRequest_RateLimited(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("RequestOTP", mock.Anything, "+989123456789", "dev1", mock.Anything, "login").
		Return(nil, apperrors.New(http.StatusTooManyRequests, "RATE_LIMITED", "rate limited", map[string]interface{}{"retry_after": 60}))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    "+989123456789",
		"deviceId": "dev1",
		"purpose":  "login",
	})
	assert.Equal(t, http.StatusTooManyRequests, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "RATE_LIMITED", resp.Code)
}

func TestOTPVerify_HappyPath(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	u := AuthUser{ID: "u-1", Phone: "+989123456789", Username: "existing", Role: "user"}
	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			User:               &u,
			IsNewUser:          false,
			RequiresCompletion: false,
			SessionID:          "s-1",
			AccessToken:        "at-1",
			RefreshToken:       "rt-1",
			TokenType:          "Bearer",
			ExpiresIn:          900,
		}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-1",
		"code":      "123456",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool              `json:"success"`
		Data    OtpVerifyResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.False(t, resp.Data.IsNewUser)
	assert.False(t, resp.Data.RequiresCompletion)
	require.NotNil(t, resp.Data.User)
	assert.Equal(t, "+989123456789", resp.Data.User.Phone)
	assert.Equal(t, "s-1", resp.Data.SessionID)
	assert.Equal(t, "at-1", resp.Data.AccessToken)
	mockFlow.AssertExpectations(t)
}

func TestOTPVerify_NewUserRequiresCompletion(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("VerifyOTP", mock.Anything, "req-2", "654321", "", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			IsNewUser:           true,
			RequiresCompletion:  true,
			CompletionToken:     "ct-signed-jwt",
			CompletionExpiresIn: 600,
		}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-2",
		"code":      "654321",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool              `json:"success"`
		Data    OtpVerifyResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.True(t, resp.Data.RequiresCompletion)
	assert.Equal(t, "ct-signed-jwt", resp.Data.CompletionToken)
	assert.Equal(t, int64(600), resp.Data.CompletionExpiresIn)
	assert.Nil(t, resp.Data.User)
	assert.Empty(t, resp.Data.AccessToken)
	mockFlow.AssertExpectations(t)
}

func TestOTPComplete_Success(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	u := AuthUser{ID: "u-new", Phone: "+989123456789", Username: "ali_music", Role: "user"}
	mockFlow.On("CompleteOTP", mock.Anything, "ct-signed-jwt", "ali_music", "Ali", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			User:               &u,
			IsNewUser:          true,
			RequiresCompletion: false,
			SessionID:          "s-new",
			AccessToken:        "at-new",
			RefreshToken:       "rt-new",
			TokenType:          "Bearer",
			ExpiresIn:          900,
		}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/complete", map[string]interface{}{
		"completionToken": "ct-signed-jwt",
		"username":        "ali_music",
		"displayName":     "Ali",
	})
	assert.Equal(t, http.StatusCreated, w.Code)

	var resp struct {
		Success bool              `json:"success"`
		Data    OtpVerifyResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.False(t, resp.Data.RequiresCompletion)
	require.NotNil(t, resp.Data.User)
	assert.Equal(t, "ali_music", resp.Data.User.Username)
	assert.Equal(t, "s-new", resp.Data.SessionID)
	assert.Equal(t, "at-new", resp.Data.AccessToken)
	assert.Equal(t, "rt-new", resp.Data.RefreshToken)
	mockFlow.AssertExpectations(t)
}

func TestOTPComplete_ValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		body map[string]interface{}
	}{
		{
			name: "missing completionToken",
			body: map[string]interface{}{"username": "ali_music"},
		},
		{
			name: "username too short",
			body: map[string]interface{}{"completionToken": "ct-1", "username": "ab"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, r := newOTPHandlerRouter(t)
			w := postJSONOTP(t, r, "/api/v1/auth/otp/complete", tt.body)
			assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
		})
	}
}

func TestOTPComplete_ErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		flowErr    error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "username taken",
			flowErr:    ErrUsernameTaken(),
			wantStatus: http.StatusConflict,
			wantCode:   string(CodeUsernameTaken),
		},
		{
			name:       "expired completion token",
			flowErr:    ErrCompletionTokenExpired(),
			wantStatus: http.StatusGone,
			wantCode:   string(CodeCompletionTokenExpired),
		},
		{
			name:       "invalid or replayed completion token",
			flowErr:    ErrCompletionTokenInvalid(),
			wantStatus: http.StatusUnauthorized,
			wantCode:   string(CodeCompletionTokenInvalid),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, mockFlow, r := newOTPHandlerRouter(t)
			mockFlow.On("CompleteOTP", mock.Anything, "ct-1", "takenuser", "", mock.Anything, mock.Anything).
				Return(nil, tt.flowErr)

			w := postJSONOTP(t, r, "/api/v1/auth/otp/complete", map[string]interface{}{
				"completionToken": "ct-1",
				"username":        "takenuser",
			})
			assert.Equal(t, tt.wantStatus, w.Code)

			var resp struct {
				Success bool   `json:"success"`
				Code    string `json:"code"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.False(t, resp.Success)
			assert.Equal(t, tt.wantCode, resp.Code)
			mockFlow.AssertExpectations(t)
		})
	}
}

func TestOTPVerify_WrongCodeThenFail(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	// 5 wrong codes all return OTP_INVALID
	for i := 0; i < 5; i++ {
		mockFlow.On("VerifyOTP", mock.Anything, "req-1", "wrong1", "", mock.Anything, mock.Anything).
			Return(nil, apperrors.New(http.StatusUnauthorized, "OTP_INVALID", "invalid verification code", nil))
		w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
			"requestId": "req-1",
			"code":      "wrong1",
		})
		assert.Equal(t, http.StatusUnauthorized, w.Code)
	}

	// Correct code after max attempts must still fail (OTP_ATTEMPTS_EXCEEDED)
	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(nil, apperrors.New(http.StatusForbidden, "OTP_ATTEMPTS_EXCEEDED", "too many failed attempts", nil))
	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-1",
		"code":      "123456",
	})
	assert.Equal(t, http.StatusForbidden, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "OTP_ATTEMPTS_EXCEEDED", resp.Code)
}

func TestOTPVerify_Expired(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(nil, apperrors.New(http.StatusGone, "OTP_EXPIRED", "verification code expired", nil))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-1",
		"code":      "123456",
	})
	assert.Equal(t, http.StatusGone, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "OTP_EXPIRED", resp.Code)
}

func TestOTPResend_InvalidatesOldCode(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("ResendOTP", mock.Anything, "req-1", "dev1", mock.Anything, "").
		Return(&OtpRequestResult{RequestID: "req-2", ExpiresIn: 120, ResendAfter: 60}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/resend", map[string]interface{}{
		"requestId": "req-1",
		"deviceId":  "dev1",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			RequestID string `json:"requestId"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, "req-2", resp.Data.RequestID)
	mockFlow.AssertExpectations(t)
}

func TestOTPResend_NotFound(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("ResendOTP", mock.Anything, "req-missing", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, apperrors.New(http.StatusNotFound, "OTP_NOT_FOUND", "request not found or expired", nil))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/resend", map[string]interface{}{
		"requestId": "req-missing",
	})
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestOTP_ConcurrentVerifySameOTP(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	// Set up one mock expectation that matches all 20 concurrent calls.
	u := AuthUser{ID: "u-1", Phone: "+989123456789", Role: "user"}
	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			User:         &u,
			IsNewUser:    false,
			AccessToken:  "at-1",
			RefreshToken: "rt-1",
		}, nil).Times(20)

	var wg sync.WaitGroup
	successCount := 0
	var mu sync.Mutex

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
				"requestId": "req-1",
				"code":      "123456",
			})
			mu.Lock()
			if w.Code == http.StatusOK {
				successCount++
			}
			mu.Unlock()
		}()
	}

	wg.Wait()

	// All 20 concurrent requests complete without panic; handler returns 200 for each
	// (the "exactly 1 session" guarantee is enforced at the flow-service/DB level).
	assert.Equal(t, 20, successCount)
	mockFlow.AssertExpectations(t)
}

func TestOTP_SMSProviderDown(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	// RequestOTP returns SMS_TEMPORARILY_UNAVAILABLE when provider is down
	mockFlow.On("RequestOTP", mock.Anything, "+989123456789", "dev1", mock.Anything, "login").
		Return(nil, apperrors.New(http.StatusServiceUnavailable, "SMS_TEMPORARILY_UNAVAILABLE", "message could not be sent", nil))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    "+989123456789",
		"deviceId": "dev1",
		"purpose":  "login",
	})
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "SMS_TEMPORARILY_UNAVAILABLE", resp.Code)
}

func TestOTP_SuspendedAccount(t *testing.T) {
	_, mockFlow, r := newOTPHandlerRouter(t)

	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(nil, apperrors.New(http.StatusForbidden, "ACCOUNT_SUSPENDED", "account is suspended", nil))

	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-1",
		"code":      "123456",
	})
	assert.Equal(t, http.StatusForbidden, w.Code)

	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "ACCOUNT_SUSPENDED", resp.Code)
}

func TestRegisterOTPRoutes_HTTPRateLimiting(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	mockFlow := new(mockOTPFlow)
	mockFlow.On("CompleteOTP", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, ErrUsernameTaken())
	mockFlow.On("RequestOTP", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&OtpRequestResult{RequestID: "r1", ExpiresIn: 120, ResendAfter: 60}, nil)
	mockFlow.On("ResendOTP", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&OtpRequestResult{RequestID: "r2", ExpiresIn: 120, ResendAfter: 60}, nil)
	mockFlow.On("VerifyOTP", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, ErrOTPInvalid())

	h := NewHandler(nil, validator.New()).WithOTPFlow(mockFlow, nil)
	h.logger = zap.NewNop()

	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	RegisterOTPRoutes(r.Group("/api/v1"), h, rdb)

	cases := []struct {
		name  string
		path  string
		limit int
		body  map[string]any
	}{
		{
			name:  "complete endpoint rate limited per IP",
			path:  "/api/v1/auth/otp/complete",
			limit: 10,
			body:  map[string]any{"completionToken": "ct-1", "username": "taken_user"},
		},
		{
			name:  "request endpoint rate limited per IP",
			path:  "/api/v1/auth/otp/request",
			limit: 10,
			body:  map[string]any{"phone": "09123456789"},
		},
		{
			name:  "resend endpoint rate limited per IP",
			path:  "/api/v1/auth/otp/resend",
			limit: 10,
			body:  map[string]any{"requestId": "req-1"},
		},
		{
			name:  "verify endpoint rate limited per IP",
			path:  "/api/v1/auth/otp/verify",
			limit: 15,
			body:  map[string]any{"requestId": "req-1", "code": "123456"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.body)
			require.NoError(t, err)

			for i := 0; i < tc.limit; i++ {
				w := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				req.RemoteAddr = "198.51.100.10:50000"
				r.ServeHTTP(w, req)
				assert.NotEqual(t, http.StatusTooManyRequests, w.Code, "request %d should pass before limit", i+1)
			}

			// (limit + 1)-th request from the same IP must be rejected with 429.
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "198.51.100.10:50001"
			r.ServeHTTP(w, req)
			assert.Equal(t, http.StatusTooManyRequests, w.Code)
		})
	}
}

func TestHandler_ExtractIP_TrustedProxyVsSpoofedXFF(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	_, cidr, err := net.ParseCIDR("10.0.0.0/8")
	require.NoError(t, err)

	h := NewHandler(nil, validator.New()).WithOTPFlow(nil, []*net.IPNet{cidr})

	tests := []struct {
		name       string
		remoteAddr string
		xff        string
		wantIP     string
	}{
		{
			name:       "trusted proxy honors X-Forwarded-For",
			remoteAddr: "10.0.1.5:43210",
			xff:        "203.0.113.7, 10.0.1.5",
			wantIP:     "203.0.113.7",
		},
		{
			name:       "untrusted remote ignores spoofed X-Forwarded-For",
			remoteAddr: "198.51.100.25:43210",
			xff:        "1.1.1.1",
			wantIP:     "198.51.100.25",
		},
		{
			name:       "trusted proxy without XFF falls back to remote IP",
			remoteAddr: "10.0.1.5:43210",
			xff:        "",
			wantIP:     "10.0.1.5",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/request", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			c.Request = req

			assert.Equal(t, tt.wantIP, h.extractIP(c))
		})
	}
}

func TestHandler_LinkPhoneRoute(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	mockFlow := new(mockOTPFlow)
	mockFlow.On("LinkPhone", mock.Anything, "u-1", "09123456789", "123456", "dev-1", mock.Anything).
		Return(nil).Once()
	mockFlow.On("LinkPhone", mock.Anything, "u-1", "09120000000", "123456", "", mock.Anything).
		Return(ErrPhoneAlreadyRegistered()).Once()

	h := NewHandler(nil, validator.New()).WithOTPFlow(mockFlow, nil)
	h.logger = zap.NewNop()

	authMW := func(c *gin.Context) {
		c.Set(UserIDContextKey, "u-1")
		c.Next()
	}
	adminMW := func(c *gin.Context) { c.Next() }

	r := gin.New()
	RegisterRoutes(r.Group("/api/v1"), h, authMW, adminMW, nil)

	// Happy path
	w := postJSONOTP(t, r, "/api/v1/auth/phone/link", map[string]any{
		"phone":    "09123456789",
		"code":     "123456",
		"deviceId": "dev-1",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	// Duplicate phone -> 409
	w = postJSONOTP(t, r, "/api/v1/auth/phone/link", map[string]any{
		"phone": "09120000000",
		"code":  "123456",
	})
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, string(CodePhoneAlreadyRegistered), decodeErrorCode(t, w.Body.Bytes()))

	// Validation error (short code) -> 422
	w = postJSONOTP(t, r, "/api/v1/auth/phone/link", map[string]any{
		"phone": "09123456789",
		"code":  "12",
	})
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)

	mockFlow.AssertExpectations(t)
}
