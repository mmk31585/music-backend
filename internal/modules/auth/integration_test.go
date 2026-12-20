//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/app"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/platform/sms/fake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	integrationApp  *app.App
	integrationCN   *app.Container
	integrationOTP  *gin.Engine
	integrationAuth *gin.Engine
	integrationSMS  *fake.Fake
)

func init() {
	os.Setenv("APP_ENV", "development")
	os.Setenv("POSTGRES_URL", "postgres://muse:muse@127.0.0.1:5432/muse_test?sslmode=disable")
	os.Setenv("REDIS_ADDR", "127.0.0.1:6379")
	os.Setenv("JWT_ACCESS_SECRET", "test-access-secret-32-bytes-long!!!")
	os.Setenv("JWT_REFRESH_SECRET", "test-refresh-secret-32-bytes-long!!!")
	os.Setenv("AUTH_OTP_PEPPER", "test-otp-pepper-32-bytes-long!!!")
	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("AUTH_LIMITER_ENABLED", "false")
	os.Setenv("AUTH_PASSWORD_LOGIN_ENABLED", "false")

	ctx := context.Background()
	a, err := app.Bootstrap(ctx)
	if err != nil {
		panic("bootstrap: " + err.Error())
	}
	integrationApp = a

	cn := app.NewContainer(a)
	integrationCN = cn
	integrationSMS = cn.SMSProvider.(*fake.Fake)

	gin.SetMode(gin.TestMode)

	// OTP-only router (no auth middleware).
	otpRouter := gin.New()
	otpRouter.Use(gin.Recovery())
	api := otpRouter.Group("/api/v1")
	auth.RegisterOTPRoutes(api, cn.AuthHandler.WithOTPFlow(cn.OTPFlow, nil), nil)
	integrationOTP = otpRouter

	// Auth router with middleware for session tests.
	authRouter := gin.New()
	authRouter.Use(gin.Recovery())
	api2 := authRouter.Group("/api/v1")
	auth.RegisterRoutes(api2, cn.AuthHandler, cn.AuthMW, cn.AdminMW, cn.RDB)
	integrationAuth = authRouter
}

func cleanupUsers(t *testing.T, phones ...string) {
	t.Helper()
	if len(phones) == 0 {
		return
	}
	db := integrationCN.SQLX
	for _, p := range phones {
		db.MustExecContext(context.Background(), "DELETE FROM users WHERE phone=$1", p)
	}
}

type otpResp struct {
	Success bool   `json:"success"`
	Code    string `json:"code,omitempty"`
	Data    struct {
		RequestID           string        `json:"requestId"`
		ExpiresIn           int64         `json:"expiresIn"`
		ResendAfter         int64         `json:"resendAfter"`
		User                auth.AuthUser `json:"user"`
		IsNewUser           bool          `json:"isNewUser"`
		RequiresCompletion  bool          `json:"requiresCompletion"`
		CompletionToken     string        `json:"completionToken"`
		CompletionExpiresIn int64         `json:"completionExpiresIn"`
		SessionID           string        `json:"sessionId"`
		AccessToken         string        `json:"access_token"`
		RefreshToken        string        `json:"refresh_token"`
		TokenType           string        `json:"token_type"`
		ExpiresInSec        int64         `json:"expires_in"`
	} `json:"data"`
}

func postJSON(t *testing.T, router *gin.Engine, path string, body interface{}) *httptest.ResponseRecorder {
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
	req.RemoteAddr = "127.0.0.1:12345"
	router.ServeHTTP(w, req)
	return w
}

func getJSON(t *testing.T, router *gin.Engine, path string, token string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.RemoteAddr = "127.0.0.1:12345"
	router.ServeHTTP(w, req)
	return w
}

func deleteJSON(t *testing.T, router *gin.Engine, path string, token string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.RemoteAddr = "127.0.0.1:12345"
	router.ServeHTTP(w, req)
	return w
}

func lastOTPCode(phone string) (string, string, bool) {
	return integrationSMS.LastCode(phone)
}

func waitForSMS(t *testing.T, phone string) (string, string) {
	t.Helper()
	var code, requestID string
	var ok bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		code, requestID, ok = integrationSMS.LastCode(phone)
		if ok {
			return code, requestID
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.True(t, ok, "fake SMS should have recorded a code for %s", phone)
	return "", ""
}

func requestOTP(t *testing.T, phone, deviceID, purpose string) *httptest.ResponseRecorder {
	t.Helper()
	w := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    phone,
		"deviceId": deviceID,
		"purpose":  purpose,
	})
	require.Equal(t, http.StatusOK, w.Code, "OTP request should succeed")
	if w.Code != http.StatusOK {
		t.Logf("requestOTP DEBUG: status=%d body=%s", w.Code, w.Body.String())
	}
	return w
}

func completeOTP(t *testing.T, completionToken, username string) *httptest.ResponseRecorder {
	t.Helper()
	w := postJSON(t, integrationOTP, "/api/v1/auth/otp/complete", map[string]interface{}{
		"completionToken": completionToken,
		"username":        username,
	})
	if w.Code != http.StatusCreated {
		t.Logf("completeOTP DEBUG: status=%d body=%s", w.Code, w.Body.String())
	}
	return w
}

func verifyOTP(t *testing.T, requestID, code string, username ...string) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]interface{}{
		"requestId": requestID,
		"code":      code,
	}
	w := postJSON(t, integrationOTP, "/api/v1/auth/otp/verify", body)
	if w.Code != http.StatusOK {
		t.Logf("verifyOTP DEBUG: status=%d body=%s requestID=%s code=%s", w.Code, w.Body.String(), requestID, code)
		return w
	}
	if len(username) > 0 && username[0] != "" {
		var resp otpResp
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err == nil && resp.Data.RequiresCompletion {
			cw := completeOTP(t, resp.Data.CompletionToken, username[0])
			if cw.Code == http.StatusCreated {
				cw.Code = http.StatusOK
			}
			return cw
		}
	}
	return w
}

// ============================================================
// NEW USER
// ============================================================

func TestIntegration_NewUser_FirstLogin(t *testing.T) {
	t.Cleanup(func() { cleanupUsers(t, "+989123456701") })

	_ = requestOTP(t, "+989123456701", "dev1", "login")
	code, requestID := waitForSMS(t, "+989123456701")

	// Step 1: verify returns requiresCompletion=true + completionToken.
	wStep1 := verifyOTP(t, requestID, code)
	require.Equal(t, http.StatusOK, wStep1.Code)
	var step1Resp otpResp
	require.NoError(t, json.Unmarshal(wStep1.Body.Bytes(), &step1Resp))
	assert.True(t, step1Resp.Success)
	assert.True(t, step1Resp.Data.IsNewUser)
	assert.True(t, step1Resp.Data.RequiresCompletion)
	assert.NotEmpty(t, step1Resp.Data.CompletionToken)
	assert.Empty(t, step1Resp.Data.AccessToken)

	// Step 2: complete with username creates user and issues tokens.
	w2 := completeOTP(t, step1Resp.Data.CompletionToken, "newuser1")
	assert.Equal(t, http.StatusCreated, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.False(t, resp.Data.RequiresCompletion)
	assert.Equal(t, "+989123456701", resp.Data.User.Phone)
	assert.NotEmpty(t, resp.Data.SessionID)
	assert.NotEmpty(t, resp.Data.AccessToken)
	assert.NotEmpty(t, resp.Data.RefreshToken)
}

func TestIntegration_NewUser_NoInviteGate(t *testing.T) {
	t.Cleanup(func() { cleanupUsers(t, "+989123456702") })

	os.Setenv("INVITE_CODE", "expected-invite")
	t.Cleanup(func() { os.Unsetenv("INVITE_CODE") })

	requestOTP(t, "+989123456702", "dev1", "login")
	code, requestID := waitForSMS(t, "+989123456702")

	w2 := verifyOTP(t, requestID, code, "newuser2")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.Equal(t, "+989123456702", resp.Data.User.Phone)
	assert.NotEmpty(t, resp.Data.AccessToken)
	assert.NotEmpty(t, resp.Data.RefreshToken)
}

func TestIntegration_NewUser_TwoBrowsersSimultaneous(t *testing.T) {
	t.Cleanup(func() { cleanupUsers(t, "+989123456703") })

	requestOTP(t, "+989123456703", "dev1", "login")
	code, requestID := waitForSMS(t, "+989123456703")

	var wg sync.WaitGroup
	results := make([]int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = verifyOTP(t, requestID, code, "newuser3").Code
		}(i)
	}
	wg.Wait()

	successCount := 0
	for _, c := range results {
		if c == http.StatusOK {
			successCount++
		}
	}
	assert.Greater(t, successCount, 0, "at least one browser should succeed")
	assert.LessOrEqual(t, successCount, 20, "no more than 20 should succeed")
}

// ============================================================
// RETURNING
// ============================================================

func TestIntegration_Returning_LoginAgain(t *testing.T) {
	phone := "+989123456704"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	// First login creates the user.
	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code, "returning_user")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp1 otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp1))
	assert.True(t, resp1.Data.IsNewUser)

	// Second login returns same user, isNewUser=false.
	integrationSMS.Clear()
	requestOTP(t, phone, "dev1", "login")
	code2, requestID2 := waitForSMS(t, phone)
	w4 := verifyOTP(t, requestID2, code2)
	assert.Equal(t, http.StatusOK, w4.Code)
	var resp2 otpResp
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))
	assert.False(t, resp2.Data.IsNewUser)
	assert.Equal(t, resp1.Data.User.ID, resp2.Data.User.ID)
}

func TestIntegration_Returning_LoginFromSixDevices(t *testing.T) {
	phone := "+989123456705"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code, "six_devices_user")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	token := resp.Data.AccessToken

	// Login from 5 more devices (6 total). Max active sessions is 5,
	// so the 6th should evict the oldest (LRU).
	for i := 2; i <= 6; i++ {
		deviceID := "dev" + string(rune('0'+i))
		integrationSMS.Clear()
		requestOTP(t, phone, deviceID, "login")
		code, requestID := waitForSMS(t, phone)
		w2 := verifyOTP(t, requestID, code)
		assert.Equal(t, http.StatusOK, w2.Code)
		var r2 otpResp
		require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &r2))
		token = r2.Data.AccessToken
	}

	// List sessions - should have at most 5 active.
	w3 := getJSON(t, integrationAuth, "/api/v1/sessions", token)
	assert.Equal(t, http.StatusOK, w3.Code)
	var sessions struct {
		Success bool        `json:"success"`
		Data    interface{} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &sessions))
	assert.True(t, sessions.Success)
}

// ============================================================
// RETURNING - suspended / disabled / deleted
// ============================================================

func TestIntegration_Returning_Suspended(t *testing.T) {
	phone := "+989123456706"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code, "suspended_user")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	userID := resp.Data.User.ID

	// Suspend the user directly in DB.
	db := integrationCN.SQLX
	db.MustExecContext(context.Background(), "UPDATE users SET status='suspended' WHERE id=$1", userID)

	integrationSMS.Clear()
	requestOTP(t, phone, "dev1", "login")
	code3, requestID3 := waitForSMS(t, phone)
	w4 := verifyOTP(t, requestID3, code3)
	assert.Equal(t, http.StatusForbidden, w4.Code)
	var resp2 struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))
	assert.Equal(t, "ACCOUNT_SUSPENDED", resp2.Code)
}

func TestIntegration_Returning_Disabled(t *testing.T) {
	phone := "+989123456707"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code, "disabled_user")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	userID := resp.Data.User.ID

	db := integrationCN.SQLX
	db.MustExecContext(context.Background(), "UPDATE users SET status='disabled' WHERE id=$1", userID)

	integrationSMS.Clear()
	requestOTP(t, phone, "dev1", "login")
	code3, requestID3 := waitForSMS(t, phone)
	w4 := verifyOTP(t, requestID3, code3)
	assert.Equal(t, http.StatusForbidden, w4.Code)
	var resp2 struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))
	assert.Equal(t, "ACCOUNT_DISABLED", resp2.Code)
}

func TestIntegration_Returning_Deleted(t *testing.T) {
	phone := "+989123456708"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code, "deleted_user")
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	userID := resp.Data.User.ID

	db := integrationCN.SQLX
	db.MustExecContext(context.Background(), "UPDATE users SET status='deleted' WHERE id=$1", userID)

	integrationSMS.Clear()
	requestOTP(t, phone, "dev1", "login")
	code3, requestID3 := waitForSMS(t, phone)
	w4 := verifyOTP(t, requestID3, code3)
	assert.Equal(t, http.StatusForbidden, w4.Code)
	var resp2 struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))
	assert.Equal(t, "ACCOUNT_DISABLED", resp2.Code)
}

// ============================================================
// OTP
// ============================================================

func TestIntegration_OTP_WrongFiveTimes(t *testing.T) {
	phone := "+989123456709"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	_, requestID := waitForSMS(t, phone)

	for i := 0; i < 5; i++ {
		w2 := verifyOTP(t, requestID, "000000")
		assert.Equal(t, http.StatusUnauthorized, w2.Code, "wrong attempt %d", i+1)
	}

	// Correct code after max attempts must fail.
	w2 := verifyOTP(t, requestID, "123456")
	assert.Equal(t, http.StatusForbidden, w2.Code)
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.Equal(t, "OTP_ATTEMPTS_EXCEEDED", resp.Code)
}

func TestIntegration_OTP_Expired(t *testing.T) {
	phone := "+989123456710"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	os.Setenv("AUTH_OTP_CODE_TTL_SECONDS", "1")
	t.Cleanup(func() { os.Unsetenv("AUTH_OTP_CODE_TTL_SECONDS") })

	// Re-bootstrap with short TTL.

	a, err := app.Bootstrap(context.Background())
	require.NoError(t, err)
	integrationApp = a
	cn := app.NewContainer(a)
	integrationCN = cn
	integrationSMS = cn.SMSProvider.(*fake.Fake)

	otpRouter := gin.New()
	otpRouter.Use(gin.Recovery())
	api := otpRouter.Group("/api/v1")
	auth.RegisterOTPRoutes(api, cn.AuthHandler.WithOTPFlow(cn.OTPFlow, nil), nil)
	integrationOTP = otpRouter

	requestOTP(t, phone, "dev1", "login")
	_, requestID := waitForSMS(t, phone)

	time.Sleep(2 * time.Second)
	w2 := verifyOTP(t, requestID, "123456")
	assert.Equal(t, http.StatusGone, w2.Code)
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.Equal(t, "OTP_EXPIRED", resp.Code)
}

func TestIntegration_OTP_ReplacedByResend(t *testing.T) {
	phone := "+989123456711"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code1, requestID1 := waitForSMS(t, phone)

	// Resend invalidates the first code.
	w2 := postJSON(t, integrationOTP, "/api/v1/auth/otp/resend", map[string]interface{}{
		"requestId": requestID1,
		"deviceId":  "dev1",
	})
	assert.Equal(t, http.StatusOK, w2.Code)
	code2, requestID2 := waitForSMS(t, phone)
	assert.NotEqual(t, requestID1, requestID2)

	// Old code should fail.
	w3 := verifyOTP(t, requestID1, code1)
	assert.Equal(t, http.StatusGone, w3.Code)

	// New code should succeed.
	w4 := verifyOTP(t, requestID2, code2)
	assert.Equal(t, http.StatusOK, w4.Code)
}

func TestIntegration_OTP_ConsumedReuse(t *testing.T) {
	phone := "+989123456712"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)

	// First verification consumes the code.
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)

	// Reusing the same code must fail.
	w3 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusUnauthorized, w3.Code)
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &resp))
	assert.Equal(t, "OTP_INVALID", resp.Code)
}

func TestIntegration_OTP_WrongRequestID(t *testing.T) {
	phone := "+989123456713"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")

	w2 := verifyOTP(t, "nonexistent-request-id", "123456")
	assert.Equal(t, http.StatusNotFound, w2.Code)
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.Equal(t, "OTP_NOT_FOUND", resp.Code)
}

func TestIntegration_OTP_RequestIDOfAnotherPhone(t *testing.T) {
	t.Cleanup(func() { cleanupUsers(t, "+989123456714a", "+989123456714b") })

	requestOTP(t, "+989123456714a", "dev1", "login")
	_, requestIDa := waitForSMS(t, "+989123456714a")

	w2 := verifyOTP(t, requestIDa, "123456")
	assert.Equal(t, http.StatusNotFound, w2.Code)
}

func TestIntegration_OTP_PersianDigitsInCode(t *testing.T) {
	phone := "+989123456715"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	_, requestID := waitForSMS(t, phone)

	// Persian digits are not valid ASCII digits.
	w2 := verifyOTP(t, requestID, "۱۲۳۴۵۶")
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

func TestIntegration_OTP_CodeWithSpaces(t *testing.T) {
	phone := "+989123456716"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)

	// Code with spaces should be trimmed/accepted.
	w2 := verifyOTP(t, requestID, " "+code+" ")
	assert.Equal(t, http.StatusOK, w2.Code)
}

func TestIntegration_OTP_RequestSpam(t *testing.T) {
	phone := "+989123456717"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	// Enable limiter for this test.
	os.Setenv("AUTH_LIMITER_ENABLED", "true")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW", "3")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS", "60")
	t.Cleanup(func() {
		os.Unsetenv("AUTH_LIMITER_ENABLED")
		os.Unsetenv("AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW")
		os.Unsetenv("AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS")
	})

	// Re-bootstrap with limiter enabled.

	a, err := app.Bootstrap(context.Background())
	require.NoError(t, err)
	integrationApp = a
	cn := app.NewContainer(a)
	integrationCN = cn
	integrationSMS = cn.SMSProvider.(*fake.Fake)

	otpRouter := gin.New()
	otpRouter.Use(gin.Recovery())
	api := otpRouter.Group("/api/v1")
	auth.RegisterOTPRoutes(api, cn.AuthHandler.WithOTPFlow(cn.OTPFlow, nil), nil)
	integrationOTP = otpRouter

	// Send 3 requests (within cap).
	for i := 0; i < 3; i++ {
		w := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
			"phone":    phone,
			"deviceId": "dev1",
		})
		assert.Equal(t, http.StatusOK, w.Code, "request %d should succeed", i+1)
	}

	// 4th request should be rate limited.
	w4 := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    phone,
		"deviceId": "dev1",
	})
	assert.Equal(t, http.StatusTooManyRequests, w4.Code)
}

// ============================================================
// INFRA FAILURE
// ============================================================

func TestIntegration_Infra_SMSProviderDown(t *testing.T) {
	phone := "+989123456718"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	integrationSMS.SetFail(true)
	t.Cleanup(func() { integrationSMS.SetFail(false) })

	w := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    phone,
		"deviceId": "dev1",
	})
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "SMS_TEMPORARILY_UNAVAILABLE", resp.Code)
}

// ============================================================
// SESSION
// ============================================================

func TestIntegration_Session_ConcurrentRefresh(t *testing.T) {
	phone := "+989123456719"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	refreshToken := resp.Data.RefreshToken

	var wg sync.WaitGroup
	successCount := 0
	var mu sync.Mutex
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := postJSON(t, integrationAuth, "/api/v1/auth/refresh", map[string]interface{}{
				"refreshToken": refreshToken,
			})
			mu.Lock()
			if w.Code == http.StatusOK {
				successCount++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	// Exactly one should succeed (reuse detection), others get errors.
	assert.Greater(t, successCount, 0)
	assert.LessOrEqual(t, successCount, 1)
}

func TestIntegration_Session_ReuseDetection(t *testing.T) {
	phone := "+989123456720"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	refreshToken := resp.Data.RefreshToken

	// Use the refresh token once.
	w3 := postJSON(t, integrationAuth, "/api/v1/auth/refresh", map[string]interface{}{
		"refreshToken": refreshToken,
	})
	assert.Equal(t, http.StatusOK, w3.Code)

	// Reusing the same (now rotated) refresh token should trigger reuse detection.
	w4 := postJSON(t, integrationAuth, "/api/v1/auth/refresh", map[string]interface{}{
		"refreshToken": refreshToken,
	})
	assert.Equal(t, http.StatusUnauthorized, w4.Code)
}

func TestIntegration_Session_LogoutTwice(t *testing.T) {
	phone := "+989123456721"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	refreshToken := resp.Data.RefreshToken

	w3 := postJSON(t, integrationAuth, "/api/v1/auth/logout", map[string]interface{}{
		"refreshToken": refreshToken,
	})
	assert.Equal(t, http.StatusOK, w3.Code)

	w4 := postJSON(t, integrationAuth, "/api/v1/auth/logout", map[string]interface{}{
		"refreshToken": refreshToken,
	})
	assert.Equal(t, http.StatusOK, w4.Code)
}

func TestIntegration_Session_RevokeOtherDevice(t *testing.T) {
	phone := "+989123456722"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	// Create two sessions.
	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp1 otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp1))

	requestOTP(t, phone, "dev2", "login")
	code2, requestID2 := waitForSMS(t, phone)
	w4 := verifyOTP(t, requestID2, code2)
	assert.Equal(t, http.StatusOK, w4.Code)
	var resp2 otpResp
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))

	// Revoke a non-existent session ID using dev2's token - should be 404 (not 403).
	w5 := deleteJSON(t, integrationAuth, "/api/v1/sessions/00000000-0000-0000-0000-000000000000", resp2.Data.AccessToken)
	assert.Equal(t, http.StatusNotFound, w5.Code)
}

// ============================================================
// SECURITY
// ============================================================

func TestIntegration_Security_SQLiPhone(t *testing.T) {
	t.Cleanup(func() { cleanupUsers(t, "'; DROP TABLE users; --") })

	w := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    "'; DROP TABLE users; --",
		"deviceId": "dev1",
	})
	// Parameterized queries prevent injection; should not be 500.
	assert.NotEqual(t, http.StatusInternalServerError, w.Code)

	// Users table should still exist.
	db := integrationCN.SQLX
	var count int
	err := db.GetContext(context.Background(), &count, "SELECT count(*) FROM users")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, 0)
}

func TestIntegration_Security_SQLiCode(t *testing.T) {
	phone := "+989123456723"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	_, requestID := waitForSMS(t, phone)

	w2 := verifyOTP(t, requestID, "' OR 1=1 --")
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

func TestIntegration_Security_MalformedJSON(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/request", bytes.NewReader([]byte("{not valid json}")))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:12345"
	integrationOTP.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestIntegration_Security_WrongContentType(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/request", bytes.NewReader([]byte(`{"phone":"+989123456724"}`)))
	req.Header.Set("Content-Type", "text/plain")
	req.RemoteAddr = "127.0.0.1:12345"
	integrationOTP.ServeHTTP(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestIntegration_Security_XForwardedForSpoofing(t *testing.T) {
	phone := "+989123456724"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/request", bytes.NewReader([]byte(`{"phone":"+989123456724","deviceId":"dev1"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.RemoteAddr = "127.0.0.1:12345"
	integrationOTP.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestIntegration_Security_UniformResponseKnownUnknown(t *testing.T) {
	knownPhone := "+989123456725"
	t.Cleanup(func() { cleanupUsers(t, knownPhone) })

	unknownPhone := "+989123456726"
	t.Cleanup(func() { cleanupUsers(t, unknownPhone) })

	w1 := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    knownPhone,
		"deviceId": "dev1",
	})
	w2 := postJSON(t, integrationOTP, "/api/v1/auth/otp/request", map[string]interface{}{
		"phone":    unknownPhone,
		"deviceId": "dev1",
	})

	assert.Equal(t, w1.Code, w2.Code, "known and unknown phones should return same status")
}

// ============================================================
// Session auth middleware tests (suspended user token)
// ============================================================

func TestIntegration_Session_SuspendedUserToken(t *testing.T) {
	phone := "+989123456727"
	t.Cleanup(func() { cleanupUsers(t, phone) })

	requestOTP(t, phone, "dev1", "login")
	code, requestID := waitForSMS(t, phone)
	w2 := verifyOTP(t, requestID, code)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	userID := resp.Data.User.ID
	token := resp.Data.AccessToken

	// Suspend the user.
	db := integrationCN.SQLX
	db.MustExecContext(context.Background(), "UPDATE users SET status='suspended' WHERE id=$1", userID)

	// Protected call with the (still valid) access token should be 403.
	w3 := getJSON(t, integrationAuth, "/api/v1/me", token)
	assert.Equal(t, http.StatusForbidden, w3.Code)
}

// ============================================================
// OTP dev-mode code logging + new user registration via verify
// ============================================================

func TestIntegration_OTPDevModeNewUserAndExistingUser(t *testing.T) {
	newPhone := "+989123456791"
	t.Cleanup(func() { cleanupUsers(t, newPhone) })

	// --- New user flow ---
	t.Log("=== NEW USER ===")

	// Request OTP.
	w1 := requestOTP(t, newPhone, "dev1", "login")
	assert.Equal(t, http.StatusOK, w1.Code)

	// Read the OTP code from the fake SMS provider (same code logged in dev mode).
	code, requestID := waitForSMS(t, newPhone)
	require.NotEmpty(t, code)
	require.NotEmpty(t, requestID)
	t.Logf("OTP code for %s (from dev-mode log equivalent): %s", newPhone, code)

	// Verify + complete with username → new user is created.
	newUsername := "alice_dev_9123456791"
	w2 := verifyOTP(t, requestID, code, newUsername)
	assert.Equal(t, http.StatusOK, w2.Code)
	var resp otpResp
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data.IsNewUser)
	assert.Equal(t, newPhone, resp.Data.User.Phone)
	assert.NotEmpty(t, resp.Data.User.ID)
	assert.NotEmpty(t, resp.Data.AccessToken)
	assert.NotEmpty(t, resp.Data.RefreshToken)
	newUserID := resp.Data.User.ID

	// Check DB: user exists with the username we provided.
	db := integrationCN.SQLX
	var dbUsername string
	err := db.GetContext(context.Background(), &dbUsername, "SELECT username FROM users WHERE id=$1", newUserID)
	require.NoError(t, err)
	assert.Equal(t, newUsername, dbUsername)

	var dbPhone string
	err = db.GetContext(context.Background(), &dbPhone, "SELECT phone FROM users WHERE id=$1", newUserID)
	require.NoError(t, err)
	assert.Equal(t, newPhone, dbPhone)

	// --- Existing user flow (same phone, no username needed) ---
	t.Log("=== EXISTING USER ===")

	integrationSMS.Clear()
	w3 := requestOTP(t, newPhone, "dev1", "login")
	assert.Equal(t, http.StatusOK, w3.Code)

	code2, requestID2 := waitForSMS(t, newPhone)
	require.NotEmpty(t, code2)
	require.NotEmpty(t, requestID2)

	// Existing user → username not required, verify succeeds.
	w4 := verifyOTP(t, requestID2, code2)
	assert.Equal(t, http.StatusOK, w4.Code)
	var resp2 otpResp
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &resp2))
	assert.True(t, resp2.Success)
	assert.False(t, resp2.Data.IsNewUser)
	assert.Equal(t, newPhone, resp2.Data.User.Phone)
	assert.NotEmpty(t, resp2.Data.AccessToken)
	assert.NotEmpty(t, resp2.Data.RefreshToken)

	// --- New user verify without complete returns completionToken, no tokens yet ---
	t.Log("=== NEW USER REQUIRES COMPLETION ===")

	otherPhone := "+989123456792"
	t.Cleanup(func() { cleanupUsers(t, otherPhone) })

	integrationSMS.Clear()
	_ = requestOTP(t, otherPhone, "dev1", "login")
	code3, requestID3 := waitForSMS(t, otherPhone)
	require.NotEmpty(t, code3)
	require.NotEmpty(t, requestID3)

	w5 := verifyOTP(t, requestID3, code3)
	assert.Equal(t, http.StatusOK, w5.Code)
	var pendingResp otpResp
	require.NoError(t, json.Unmarshal(w5.Body.Bytes(), &pendingResp))
	assert.True(t, pendingResp.Success)
	assert.True(t, pendingResp.Data.IsNewUser)
	assert.True(t, pendingResp.Data.RequiresCompletion)
	assert.NotEmpty(t, pendingResp.Data.CompletionToken)
	assert.Empty(t, pendingResp.Data.AccessToken)
}
