package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func setStrongJWTSecrets(t *testing.T) {
	t.Helper()
	os.Setenv("JWT_ACCESS_SECRET", "access-secret-that-is-at-least-32-bytes-long!!")
	os.Setenv("JWT_REFRESH_SECRET", "refresh-secret-that-is-at-least-32-bytes-long!!")
	t.Cleanup(func() {
		os.Unsetenv("JWT_ACCESS_SECRET")
		os.Unsetenv("JWT_REFRESH_SECRET")
	})
}

func unsetAuthFlags(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"AUTH_PHONE_OTP_ENABLED",
		"AUTH_PASSWORD_LOGIN_ENABLED",
		"AUTH_OTP_DEV_MODE",
		"APP_ENV",
	} {
		os.Unsetenv(k)
	}
	t.Cleanup(func() {
		for _, k := range []string{
			"AUTH_PHONE_OTP_ENABLED",
			"AUTH_PASSWORD_LOGIN_ENABLED",
			"AUTH_OTP_DEV_MODE",
			"APP_ENV",
		} {
			os.Unsetenv(k)
		}
	})
}

func TestLoadAuthConfig_Defaults(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)

	cfg := loadAuthConfig()

	assert.False(t, cfg.PhoneOTPEnabled, "AUTH_PHONE_OTP_ENABLED defaults to OFF")
	assert.True(t, cfg.PasswordLoginEnabled, "AUTH_PASSWORD_LOGIN_ENABLED defaults to ON")
	assert.False(t, cfg.OTPDevMode, "AUTH_OTP_DEV_MODE defaults to OFF")
}

func TestLoadAuthConfig_OverrideFlags(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)

	os.Setenv("AUTH_PHONE_OTP_ENABLED", "true")
	os.Setenv("AUTH_PASSWORD_LOGIN_ENABLED", "false")
	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "development")

	cfg := loadAuthConfig()

	assert.True(t, cfg.PhoneOTPEnabled)
	assert.False(t, cfg.PasswordLoginEnabled)
	assert.True(t, cfg.OTPDevMode)
}

func TestLoadAuthConfig_OTPDevModePanicsInProduction(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)

	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "production")

	assert.Panics(t, func() {
		loadAuthConfig()
	}, "AUTH_OTP_DEV_MODE must hard-fail startup when APP_ENV=production")
}

func TestLoadAuthConfig_OTPDevModeAllowedInDev(t *testing.T) {
	setStrongJWTSecrets(t)
	unsetAuthFlags(t)

	os.Setenv("AUTH_OTP_DEV_MODE", "true")
	os.Setenv("APP_ENV", "development")

	cfg := loadAuthConfig()
	assert.True(t, cfg.OTPDevMode)
}
