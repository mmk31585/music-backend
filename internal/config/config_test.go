package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_PopulatesFeatures(t *testing.T) {
	_ = os.Setenv("POSTGRES_URL", "postgres://localhost:5432/test?sslmode=disable")
	defer func() { _ = os.Unsetenv("POSTGRES_URL") }()

	_ = os.Setenv("JWT_ACCESS_SECRET", "test-access-secret-that-is-at-least-32-bytes-long")
	_ = os.Setenv("JWT_REFRESH_SECRET", "test-refresh-secret-that-is-at-least-32-byte")
	_ = os.Setenv("AUTH_OTP_PEPPER", "test-pepper-0123456789-test-pepper-0123456789")
	defer func() { _ = os.Unsetenv("JWT_ACCESS_SECRET") }()
	defer func() { _ = os.Unsetenv("JWT_REFRESH_SECRET") }()
	defer func() { _ = os.Unsetenv("AUTH_OTP_PEPPER") }()

	_ = os.Setenv("FEATURE_SOCIAL_ENABLED", "false")
	_ = os.Setenv("FEATURE_GAMIFICATION_ENABLED", "false")
	defer func() { _ = os.Unsetenv("FEATURE_SOCIAL_ENABLED") }()
	defer func() { _ = os.Unsetenv("FEATURE_GAMIFICATION_ENABLED") }()

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.False(t, cfg.Features.Social)
	assert.False(t, cfg.Features.Gamification)
	assert.True(t, cfg.Features.Analytics)
	assert.True(t, cfg.Features.Recommendation)
	assert.True(t, cfg.Features.Search)
	assert.True(t, cfg.Features.Reactions)
	assert.True(t, cfg.Features.Creator)
	assert.True(t, cfg.Features.Moderation)
	assert.True(t, cfg.Features.AI)
	assert.True(t, cfg.Features.Contribution)
	assert.True(t, cfg.Features.Tips)
	assert.True(t, cfg.Features.Subscription)
	assert.True(t, cfg.Features.Notification)
}
