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
		"APP_ENV",
		"SMS_PROVIDER",
		"KAVENEGAR_API_KEY",
		"KAVENEGAR_TEMPLATE",
		"KAVENEGAR_SENDER",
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
			"APP_ENV",
			"SMS_PROVIDER",
			"KAVENEGAR_API_KEY",
			"KAVENEGAR_TEMPLATE",
			"KAVENEGAR_SENDER",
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
