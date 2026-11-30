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

	return AuthConfig{
		JWTAccessSecret:      jwtAccessSecret,
		JWTRefreshSecret:     jwtRefreshSecret,
		AccessTTL:            time.Duration(accessTTL) * time.Minute,
		RefreshTTL:           time.Duration(refreshTTL) * 24 * time.Hour,
		PhoneOTPEnabled:      phoneOTPEnabled,
		PasswordLoginEnabled: passwordLoginEnabled,
		OTPDevMode:           otpDevMode,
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
