package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/mmk31585/music-backend/internal/common/validator"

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

	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			User:         AuthUser{ID: "u-1", Phone: "+989123456789", Role: "user"},
			IsNewUser:    true,
			SessionID:    "s-1",
			AccessToken:  "at-1",
			RefreshToken: "rt-1",
			TokenType:    "Bearer",
			ExpiresIn:    900,
		}, nil)

	w := postJSONOTP(t, r, "/api/v1/auth/otp/verify", map[string]interface{}{
		"requestId": "req-1",
		"code":      "123456",
	})
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			User         AuthUser `json:"user"`
			IsNewUser    bool     `json:"isNewUser"`
			AccessToken  string   `json:"access_token"`
			RefreshToken string   `json:"refresh_token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.Equal(t, "+989123456789", resp.Data.User.Phone)
	assert.Equal(t, "at-1", resp.Data.AccessToken)
	mockFlow.AssertExpectations(t)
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

	mockFlow.On("ResendOTP", mock.Anything, "req-1", "dev1", mock.Anything, "login").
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
	mockFlow.On("VerifyOTP", mock.Anything, "req-1", "123456", "", mock.Anything, mock.Anything).
		Return(&OtpVerifyResponse{
			User:         AuthUser{ID: "u-1", Phone: "+989123456789", Role: "user"},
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
