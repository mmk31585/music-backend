package config

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func setStrongJWTSecrets(t *testing.T) {
	t.Helper()
	os.Setenv("JWT_ACCESS_SECRET", "access-secret-that-is-at-least-32-bytes-long!!")
	os.Setenv("JWT_REFRESH_SECRET", "refresh-secret-that-is-at-least-32-bytes-long!!")
	os.Setenv("AUTH_OTP_PEPPER", "pepper-pepper-pepper-pepper-pepper-pepper-pe") // 33 bytes
	t.Cleanup(func() {
		os.Unsetenv("JWT_ACCESS_SECRET")
		os.Unsetenv("JWT_REFRESH_SECRET")
		os.Unsetenv("AUTH_OTP_PEPPER")
	})
}

func unsetAuthFlags(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"AUTH_PHONE_OTP_ENABLED",
		"AUTH_PASSWORD_LOGIN_ENABLED",
		"AUTH_OTP_DEV_MODE",
		"AUTH_OTP_PEPPER",
		"AUTH_OTP_CODE_TTL_SECONDS",
		"AUTH_OTP_RESEND_MIN_INTERVAL_SECONDS",
		"AUTH_OTP_MAX_ATTEMPTS",
		"AUTH_OTP_REQUEST_CAP_PER_WINDOW",
		"AUTH_OTP_REQUEST_CAP_WINDOW_SECONDS",
		"AUTH_LIMITER_ENABLED",
		"AUTH_OTP_RESEND_COOLDOWN_SECONDS",
		"AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW",
		"AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS",
		"AUTH_OTP_LOCKOUT_ESCALATION_SECONDS",
		"AUTH_OTP_MAX_SENDS_PER_DEVICE_PER_HOUR",
		"AUTH_OTP_MAX_SENDS_PER_IP_PER_HOUR",
		"AUTH_OTP_MAX_DISTINCT_PHONES_PER_IP_PER_HOUR",
		"AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR",
		"AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY",
		"AUTH_OTP_VERIFY_MAX_FAILURES_PER_PHONE_PER_HOUR",
		"AUTH_OTP_VERIFY_LOCK_DURATION_SECONDS",
		"APP_ENV",
		"SMS_PROVIDER",
		"KAVENEGAR_API_KEY",
		"KAVENEGAR_TEMPLATE",
		"KAVENEGAR_SENDER",
		"TRUSTED_PROXIES",
	} {
		os.Unsetenv(k)
	}
	t.Cleanup(func() {
		for _, k := range []string{
			"AUTH_PHONE_OTP_ENABLED",
			"AUTH_PASSWORD_LOGIN_ENABLED",
			"AUTH_OTP_DEV_MODE",
			"AUTH_OTP_PEPPER",
			"AUTH_OTP_CODE_TTL_SECONDS",
			"AUTH_OTP_RESEND_MIN_INTERVAL_SECONDS",
			"AUTH_OTP_MAX_ATTEMPTS",
			"AUTH_OTP_REQUEST_CAP_PER_WINDOW",
			"AUTH_OTP_REQUEST_CAP_WINDOW_SECONDS",
			"AUTH_LIMITER_ENABLED",
			"AUTH_OTP_RESEND_COOLDOWN_SECONDS",
			"AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW",
			"AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS",
			"AUTH_OTP_LOCKOUT_ESCALATION_SECONDS",
			"AUTH_OTP_MAX_SENDS_PER_DEVICE_PER_HOUR",
			"AUTH_OTP_MAX_SENDS_PER_IP_PER_HOUR",
			"AUTH_OTP_MAX_DISTINCT_PHONES_PER_IP_PER_HOUR",
			"AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR",
			"AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY",
			"AUTH_OTP_VERIFY_MAX_FAILURES_PER_PHONE_PER_HOUR",
			"AUTH_OTP_VERIFY_LOCK_DURATION_SECONDS",
			"APP_ENV",
			"SMS_PROVIDER",
			"KAVENEGAR_API_KEY",
			"KAVENEGAR_TEMPLATE",
			"KAVENEGAR_SENDER",
			"TRUSTED_PROXIES",
		} {
			os.Unsetenv(k)
		}
	})
}

func TestLoadAuthConfig_Defaults(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	cfg := loadAuthConfig()

	assert.False(t, cfg.PhoneOTPEnabled, "AUTH_PHONE_OTP_ENABLED defaults to OFF")
	assert.True(t, cfg.PasswordLoginEnabled, "AUTH_PASSWORD_LOGIN_ENABLED defaults to ON")
	assert.False(t, cfg.OTPDevMode, "AUTH_OTP_DEV_MODE defaults to OFF")
	assert.Equal(t, 120*time.Second, cfg.OTPCodeTTL, "OTPCodeTTL defaults to 120s")
	assert.Equal(t, 60*time.Second, cfg.OTPResendMinInterval, "OTPResendMinInterval defaults to 60s")
	assert.Equal(t, 5, cfg.OTPMaxAttempts, "OTPMaxAttempts defaults to 5")
	assert.Equal(t, 5, cfg.OTPRequestCapPerWindow, "OTPRequestCapPerWindow defaults to 5")
	assert.Equal(t, 15*time.Minute, cfg.OTPRequestCapWindow, "OTPRequestCapWindow defaults to 15m")
	assert.NotEmpty(t, cfg.OTPPepper, "OTPPepper is set from env")
	assert.Equal(t, "fake", cfg.SMSProvider, "SMSProvider defaults to fake")
	assert.Empty(t, cfg.KavenegarAPIKey)
	assert.Empty(t, cfg.KavenegarTemplate)
	assert.Empty(t, cfg.KavenegarSender)
}

func TestLoadAuthConfig_OverrideFlags(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_PHONE_OTP_ENABLED", "true")
	os.Setenv("AUTH_PASSWORD_LOGIN_ENABLED", "false")
	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "development")
	os.Setenv("AUTH_OTP_CODE_TTL_SECONDS", "300")
	os.Setenv("AUTH_OTP_MAX_ATTEMPTS", "3")

	cfg := loadAuthConfig()

	assert.True(t, cfg.PhoneOTPEnabled)
	assert.False(t, cfg.PasswordLoginEnabled)
	assert.True(t, cfg.OTPDevMode)
	assert.Equal(t, 300*time.Second, cfg.OTPCodeTTL)
	assert.Equal(t, 3, cfg.OTPMaxAttempts)
}

func TestLoadAuthConfig_OTPDevModePanicsInProduction(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "production")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "AUTH_OTP_DEV_MODE must hard-fail startup when APP_ENV=production")
}

func TestLoadAuthConfig_OTPDevModeAllowedInDev(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "development")

	cfg := loadAuthConfig()
	assert.True(t, cfg.OTPDevMode)
}

func TestLoadAuthConfig_OTPPepperMissingPanics(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)
	// AUTH_OTP_PEPPER deliberately not set by unsetAuthFlags; setStrongJWTSecrets
	// normally sets it, so remove it here.
	os.Unsetenv("AUTH_OTP_PEPPER")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "missing AUTH_OTP_PEPPER must panic at startup")
}

func TestLoadAuthConfig_OTPPepperTooShortPanics(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)

	os.Setenv("AUTH_OTP_PEPPER", "short") // < 32 bytes

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "AUTH_OTP_PEPPER shorter than 32 bytes must panic at startup")
}

func TestLoadAuthConfig_SMSProviderDefaultsToFake(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	cfg := loadAuthConfig()

	assert.Equal(t, "fake", cfg.SMSProvider)
}

func TestLoadAuthConfig_SMSProviderExplicitFake(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("SMS_PROVIDER", "fake")

	cfg := loadAuthConfig()

	assert.Equal(t, "fake", cfg.SMSProvider)
}

func TestLoadAuthConfig_SMSProviderExplicitKavenegar(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("SMS_PROVIDER", "kavenegar")
	os.Setenv("KAVENEGAR_API_KEY", "key")
	os.Setenv("KAVENEGAR_TEMPLATE", "template")
	os.Setenv("KAVENEGAR_SENDER", "sender")

	cfg := loadAuthConfig()

	assert.Equal(t, "kavenegar", cfg.SMSProvider)
	assert.Equal(t, "key", cfg.KavenegarAPIKey)
	assert.Equal(t, "template", cfg.KavenegarTemplate)
	assert.Equal(t, "sender", cfg.KavenegarSender)
}

func TestLoadAuthConfig_InvalidSMSProviderPanics(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("SMS_PROVIDER", "twilio")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "SMS_PROVIDER other than fake/kavenegar must panic at startup")
}

func TestLoadAuthConfig_KavenegarMissingKeyPanicsWhenPhoneOTPEnabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_PHONE_OTP_ENABLED", "true")
	os.Setenv("SMS_PROVIDER", "kavenegar")
	os.Setenv("KAVENEGAR_TEMPLATE", "template")
	os.Setenv("KAVENEGAR_SENDER", "sender")
	// KAVENEGAR_API_KEY deliberately unset.

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "missing KAVENEGAR_API_KEY must panic when phone OTP + kavenegar enabled")
}

func TestLoadAuthConfig_KavenegarMissingTemplatePanicsWhenPhoneOTPEnabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_PHONE_OTP_ENABLED", "true")
	os.Setenv("SMS_PROVIDER", "kavenegar")
	os.Setenv("KAVENEGAR_API_KEY", "key")
	os.Setenv("KAVENEGAR_SENDER", "sender")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "missing KAVENEGAR_TEMPLATE must panic when phone OTP + kavenegar enabled")
}

func TestLoadAuthConfig_KavenegarMissingSenderPanicsWhenPhoneOTPEnabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_PHONE_OTP_ENABLED", "true")
	os.Setenv("SMS_PROVIDER", "kavenegar")
	os.Setenv("KAVENEGAR_API_KEY", "key")
	os.Setenv("KAVENEGAR_TEMPLATE", "template")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "missing KAVENEGAR_SENDER must panic when phone OTP + kavenegar enabled")
}

func TestLoadAuthConfig_KavenegarAllowedWithoutPhoneOTP(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	// Phone OTP off: kavenegar with missing keys must not panic.
	os.Setenv("SMS_PROVIDER", "kavenegar")

	cfg := loadAuthConfig()

	assert.Equal(t, "kavenegar", cfg.SMSProvider)
	assert.Empty(t, cfg.KavenegarAPIKey)
}

// --- T-05 slice 1: limiter config tests ---

func TestLoadAuthConfig_LimiterDefaults(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	cfg := loadAuthConfig()

	assert.False(t, cfg.LimiterEnabled, "AUTH_LIMITER_ENABLED defaults to OFF")
	assert.Equal(t, 60, cfg.OTPResendCooldownSeconds, "OTPResendCooldownSeconds defaults to 60s")
	assert.Equal(t, 5, cfg.OTPMaxSendsPerPhonePerWindow, "OTPMaxSendsPerPhonePerWindow defaults to 5")
	assert.Equal(t, 900, cfg.OTPMaxSendsPerPhoneWindowSeconds, "OTPMaxSendsPerPhoneWindowSeconds defaults to 900s")
	assert.Equal(t, []time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour}, cfg.OTPLockoutEscalationDurations, "OTPLockoutEscalationDurations defaults to 15m,1h,24h")
	assert.Equal(t, 10, cfg.OTPMaxSendsPerDevicePerHour, "OTPMaxSendsPerDevicePerHour defaults to 10")
	assert.Equal(t, 30, cfg.OTPMaxSendsPerIPPerHour, "OTPMaxSendsPerIPPerHour defaults to 30")
	assert.Equal(t, 10, cfg.OTPMaxDistinctPhonesPerIPPerHour, "OTPMaxDistinctPhonesPerIPPerHour defaults to 10")
	assert.Equal(t, 1000, cfg.OTPGlobalMaxSendsPerHour, "OTPGlobalMaxSendsPerHour defaults to 1000")
	assert.Equal(t, 20000, cfg.OTPGlobalMaxSendsPerDay, "OTPGlobalMaxSendsPerDay defaults to 20000")
	assert.Equal(t, 10, cfg.OTPVerifyMaxFailuresPerPhonePerHour, "OTPVerifyMaxFailuresPerPhonePerHour defaults to 10")
	assert.Equal(t, 900, cfg.OTPVerifyLockDurationSeconds, "OTPVerifyLockDurationSeconds defaults to 900s")
	assert.Empty(t, cfg.TrustedProxies, "TrustedProxies defaults to empty")
}

func TestLoadAuthConfig_LimiterOverrides(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_LIMITER_ENABLED", "true")
	os.Setenv("AUTH_OTP_RESEND_COOLDOWN_SECONDS", "30")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW", "3")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS", "600")
	os.Setenv("AUTH_OTP_LOCKOUT_ESCALATION_SECONDS", "300,7200,86400")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_DEVICE_PER_HOUR", "5")
	os.Setenv("AUTH_OTP_MAX_SENDS_PER_IP_PER_HOUR", "20")
	os.Setenv("AUTH_OTP_MAX_DISTINCT_PHONES_PER_IP_PER_HOUR", "5")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR", "500")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY", "10000")
	os.Setenv("AUTH_OTP_VERIFY_MAX_FAILURES_PER_PHONE_PER_HOUR", "5")
	os.Setenv("AUTH_OTP_VERIFY_LOCK_DURATION_SECONDS", "600")
	os.Setenv("TRUSTED_PROXIES", "10.0.0.0/8, 192.168.0.0/16")

	cfg := loadAuthConfig()

	assert.True(t, cfg.LimiterEnabled)
	assert.Equal(t, 30, cfg.OTPResendCooldownSeconds)
	assert.Equal(t, 3, cfg.OTPMaxSendsPerPhonePerWindow)
	assert.Equal(t, 600, cfg.OTPMaxSendsPerPhoneWindowSeconds)
	assert.Equal(t, []time.Duration{300 * time.Second, 7200 * time.Second, 86400 * time.Second}, cfg.OTPLockoutEscalationDurations)
	assert.Equal(t, 5, cfg.OTPMaxSendsPerDevicePerHour)
	assert.Equal(t, 20, cfg.OTPMaxSendsPerIPPerHour)
	assert.Equal(t, 5, cfg.OTPMaxDistinctPhonesPerIPPerHour)
	assert.Equal(t, 500, cfg.OTPGlobalMaxSendsPerHour)
	assert.Equal(t, 10000, cfg.OTPGlobalMaxSendsPerDay)
	assert.Equal(t, 5, cfg.OTPVerifyMaxFailuresPerPhonePerHour)
	assert.Equal(t, 600, cfg.OTPVerifyLockDurationSeconds)
	assert.Equal(t, []string{"10.0.0.0/8", "192.168.0.0/16"}, cfg.TrustedProxies)
}

func TestLoadAuthConfig_GlobalMaxZeroPanicsWhenLimiterEnabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_LIMITER_ENABLED", "true")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR", "0")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "global max per hour must be > 0 when limiter enabled")
}

func TestLoadAuthConfig_GlobalMaxValidWhenLimiterEnabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_LIMITER_ENABLED", "true")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR", "500")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY", "10000")

	cfg := loadAuthConfig()
	assert.True(t, cfg.LimiterEnabled)
	assert.Equal(t, 500, cfg.OTPGlobalMaxSendsPerHour)
	assert.Equal(t, 10000, cfg.OTPGlobalMaxSendsPerDay)
}

func TestLoadAuthConfig_GlobalMaxOKWhenLimiterDisabled(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	// Limiter disabled: validation is skipped, zero values are preserved
	// (parseAuthInt returns 0 when explicitly set, not the default).
	os.Setenv("AUTH_LIMITER_ENABLED", "false")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR", "0")
	os.Setenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY", "0")

	cfg := loadAuthConfig()
	assert.False(t, cfg.LimiterEnabled)
	assert.Equal(t, 0, cfg.OTPGlobalMaxSendsPerHour)
	assert.Equal(t, 0, cfg.OTPGlobalMaxSendsPerDay)
}

func TestLoadAuthConfig_TrustedProxiesValid(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("TRUSTED_PROXIES", "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16")

	cfg := loadAuthConfig()

	assert.Equal(t, []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}, cfg.TrustedProxies)
}

func TestLoadAuthConfig_TrustedProxiesInvalidPanics(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("TRUSTED_PROXIES", "not-a-cidr")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "invalid TRUSTED_PROXIES CIDR must panic at startup")
}

func TestLoadAuthConfig_LockoutEscalationInvalidPanics(t *testing.T) {
	unsetAuthFlags(t)
	setStrongJWTSecrets(t)

	os.Setenv("AUTH_OTP_LOCKOUT_ESCALATION_SECONDS", "900,abc,3600")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "invalid lockout escalation entry must panic at startup")
}
