package config

import (
	"os"
	"strconv"
	"time"
)

type AuthConfig struct {
	JWTAccessSecret  string
	JWTRefreshSecret string
	AccessTTL        time.Duration
	RefreshTTL       time.Duration

	// Additive auth feature flags. All default to preserving current behavior
	// (phone OTP off, password login on, OTP dev mode off) so existing
	// production paths are unchanged unless explicitly opted in.
	PhoneOTPEnabled      bool
	PasswordLoginEnabled bool
	OTPDevMode           bool

	// OTP configuration (additive; gating is done by callers, not here).
	OTPPepper              string
	OTPCodeTTL             time.Duration
	OTPResendMinInterval   time.Duration
	OTPMaxAttempts         int
	OTPRequestCapPerWindow int
	OTPRequestCapWindow    time.Duration

	// SMS provider configuration (additive; used by T-04 phone OTP flow).
	// SMSProvider defaults to "fake"; must be "fake" or "kavenegar".
	SMSProvider       string
	KavenegarAPIKey   string
	KavenegarTemplate string
	KavenegarSender   string
}

func loadAuthConfig() AuthConfig {
	jwtAccessSecret := os.Getenv("JWT_ACCESS_SECRET")
	if jwtAccessSecret == "" || jwtAccessSecret == "change_me_access_secret" {
		panic("JWT_ACCESS_SECRET must be set to a strong random value (>= 32 bytes)")
	}
	jwtRefreshSecret := os.Getenv("JWT_REFRESH_SECRET")
	if jwtRefreshSecret == "" || jwtRefreshSecret == "change_me_refresh_secret" {
		panic("JWT_REFRESH_SECRET must be set to a strong random value (>= 32 bytes)")
	}
	accessTTL := 15
	if v := os.Getenv("JWT_ACCESS_TTL_MINUTES"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			accessTTL = parsed
		}
	}
	refreshTTL := 30
	if v := os.Getenv("JWT_REFRESH_TTL_DAYS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			refreshTTL = parsed
		}
	}

	// AUTH_PHONE_OTP_ENABLED — default OFF (additive; no phone/OTP paths yet).
	phoneOTPEnabled := false
	if v := os.Getenv("AUTH_PHONE_OTP_ENABLED"); v != "" {
		phoneOTPEnabled = parseAuthBool(v)
	}

	// AUTH_PASSWORD_LOGIN_ENABLED — default ON (preserves current password auth).
	passwordLoginEnabled := true
	if v := os.Getenv("AUTH_PASSWORD_LOGIN_ENABLED"); v != "" {
		passwordLoginEnabled = parseAuthBool(v)
	}

	// AUTH_OTP_DEV_MODE — default OFF. Hard-fail at startup if enabled in
	// production, since dev-mode OTP bypasses real SMS delivery.
	appEnv := os.Getenv("APP_ENV")
	if appEnv == "" {
		appEnv = "development"
	}
	otpDevMode := false
	if v := os.Getenv("AUTH_OTP_DEV_MODE"); v != "" {
		otpDevMode = parseAuthBool(v)
	}
	if otpDevMode && appEnv == "production" {
		panic("AUTH_OTP_DEV_MODE is enabled but APP_ENV=production; refusing to start (dev-mode OTP bypasses SMS delivery)")
	}

	// AUTH_OTP_PEPPER — required for HMACing OTP codes. Panic at startup if
	// missing or shorter than 32 bytes so a weak pepper never reaches production.
	otpPepper := os.Getenv("AUTH_OTP_PEPPER")
	if otpPepper == "" || len(otpPepper) < 32 {
		panic("AUTH_OTP_PEPPER must be set to at least 32 bytes")
	}

	// SMS provider (T-04 slice 1). Defaults to "fake" so the phone OTP flow can
	// run in dev without a real provider. When phone OTP is enabled with
	// "kavenegar", all KAVENEGAR_* settings are required at startup.
	smsProvider := os.Getenv("SMS_PROVIDER")
	if smsProvider == "" {
		smsProvider = "fake"
	}
	if smsProvider != "fake" && smsProvider != "kavenegar" {
		panic("SMS_PROVIDER must be 'fake' or 'kavenegar'")
	}

	kavenegarAPIKey := os.Getenv("KAVENEGAR_API_KEY")
	kavenegarTemplate := os.Getenv("KAVENEGAR_TEMPLATE")
	kavenegarSender := os.Getenv("KAVENEGAR_SENDER")

	if phoneOTPEnabled && smsProvider == "kavenegar" {
		if kavenegarAPIKey == "" || kavenegarTemplate == "" || kavenegarSender == "" {
			panic("KAVENEGAR_API_KEY, KAVENEGAR_TEMPLATE and KAVENEGAR_SENDER are required when AUTH_PHONE_OTP_ENABLED=true and SMS_PROVIDER=kavenegar")
		}
	}

	otpCodeTTL := 120 * time.Second
	if v := os.Getenv("AUTH_OTP_CODE_TTL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpCodeTTL = time.Duration(parsed) * time.Second
		}
	}

	otpResendMinInterval := 60 * time.Second
	if v := os.Getenv("AUTH_OTP_RESEND_MIN_INTERVAL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpResendMinInterval = time.Duration(parsed) * time.Second
		}
	}

	otpMaxAttempts := 5
	if v := os.Getenv("AUTH_OTP_MAX_ATTEMPTS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpMaxAttempts = parsed
		}
	}

	otpRequestCapPerWindow := 5
	if v := os.Getenv("AUTH_OTP_REQUEST_CAP_PER_WINDOW"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpRequestCapPerWindow = parsed
		}
	}

	otpRequestCapWindow := 15 * time.Minute
	if v := os.Getenv("AUTH_OTP_REQUEST_CAP_WINDOW_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpRequestCapWindow = time.Duration(parsed) * time.Second
		}
	}

	return AuthConfig{
		JWTAccessSecret:        jwtAccessSecret,
		JWTRefreshSecret:       jwtRefreshSecret,
		AccessTTL:              time.Duration(accessTTL) * time.Minute,
		RefreshTTL:             time.Duration(refreshTTL) * 24 * time.Hour,
		PhoneOTPEnabled:        phoneOTPEnabled,
		PasswordLoginEnabled:   passwordLoginEnabled,
		OTPDevMode:             otpDevMode,
		OTPPepper:              otpPepper,
		OTPCodeTTL:             otpCodeTTL,
		OTPResendMinInterval:   otpResendMinInterval,
		OTPMaxAttempts:         otpMaxAttempts,
		OTPRequestCapPerWindow: otpRequestCapPerWindow,
		OTPRequestCapWindow:    otpRequestCapWindow,
		SMSProvider:            smsProvider,
		KavenegarAPIKey:        kavenegarAPIKey,
		KavenegarTemplate:      kavenegarTemplate,
		KavenegarSender:        kavenegarSender,
	}
}

// parseAuthBool mirrors the convention used by loadFeaturesConfig: only the
// explicit false forms disable the flag; anything else (including empty) leaves
// the caller-provided default untouched.
func parseAuthBool(v string) bool {
	switch v {
	case "false", "FALSE", "0", "no", "NO", "n", "N":
		return false
	}
	return true
}
