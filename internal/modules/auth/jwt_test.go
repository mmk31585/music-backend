package auth

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenManager_CompletionTokenRoundTripAndDomainSeparation(t *testing.T) {
	t.Parallel()

	tm := NewTokenManager(
		"access-secret-must-be-32-bytes-long!!",
		"refresh-secret-must-be-32-bytes-long!",
		15*time.Minute,
		30*24*time.Hour,
	)

	token, expiresAt, err := tm.GenerateCompletionToken("+989123456789", "req-123")
	require.NoError(t, err)
	require.NotEmpty(t, token)
	assert.WithinDuration(t, time.Now().Add(DefaultCompletionTTL), expiresAt, 2*time.Second)

	claims, err := tm.ParseCompletionToken(token)
	require.NoError(t, err)
	assert.Equal(t, "+989123456789", claims.Phone)
	assert.Equal(t, "req-123", claims.RequestID)
	assert.Equal(t, completionPurpose, claims.Purpose)
	assert.NotEmpty(t, claims.ID)

	// Domain separation: completion token MUST NOT parse as access or refresh token.
	_, err = tm.ParseAccessToken(token)
	assert.Error(t, err)
	_, err = tm.ParseRefreshToken(token)
	assert.Error(t, err)

	// Access and refresh tokens MUST NOT parse as completion tokens.
	accessToken, _, err := tm.GenerateAccessToken(User{ID: "u-1", Role: "user"}, "sess-1")
	require.NoError(t, err)
	_, err = tm.ParseCompletionToken(accessToken)
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
	assert.Equal(t, string(CodeCompletionTokenInvalid), appErr.Code)

	refreshToken, _, err := tm.GenerateRefreshToken(User{ID: "u-1", Role: "user"})
	require.NoError(t, err)
	_, err = tm.ParseCompletionToken(refreshToken)
	require.Error(t, err)
}

func TestTokenManager_CompletionTokenExpired(t *testing.T) {
	t.Parallel()

	tm := NewTokenManager(
		"access-secret-must-be-32-bytes-long!!",
		"refresh-secret-must-be-32-bytes-long!",
		15*time.Minute,
		30*24*time.Hour,
	).WithCompletionTTL(10 * time.Millisecond)

	token, _, err := tm.GenerateCompletionToken("+989123456789", "req-exp")
	require.NoError(t, err)

	time.Sleep(25 * time.Millisecond)

	_, err = tm.ParseCompletionToken(token)
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusGone, appErr.StatusCode)
	assert.Equal(t, string(CodeCompletionTokenExpired), appErr.Code)
}

func TestTokenManager_CompletionJTIConsumptionAndGraceCache(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	tm := NewTokenManager(
		"access-secret-must-be-32-bytes-long!!",
		"refresh-secret-must-be-32-bytes-long!",
		15*time.Minute,
		30*24*time.Hour,
	).WithRedis(rdb)

	ctx := context.Background()

	consumed, err := tm.IsCompletionJTIConsumed(ctx, "jti-1")
	require.NoError(t, err)
	assert.False(t, consumed)

	require.NoError(t, tm.MarkCompletionJTIConsumed(ctx, "jti-1", 5*time.Minute))

	consumed, err = tm.IsCompletionJTIConsumed(ctx, "jti-1")
	require.NoError(t, err)
	assert.True(t, consumed)

	// Grace refresh token cache round-trip.
	_, ok, err := tm.GetGraceRefreshToken(ctx, "sess-old")
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, tm.CacheGraceRefreshToken(ctx, "sess-old", "rt-successor", 10*time.Second))

	got, ok, err := tm.GetGraceRefreshToken(ctx, "sess-old")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "rt-successor", got)
}

func TestTokenManager_SessionRevocationAndCompletionAttempts(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	tm := NewTokenManager(
		"access-secret-must-be-32-bytes-long!!",
		"refresh-secret-must-be-32-bytes-long!",
		15*time.Minute,
		30*24*time.Hour,
	).WithRedis(rdb)

	ctx := context.Background()

	revoked, err := tm.IsSessionRevoked(ctx, "sess-1")
	require.NoError(t, err)
	assert.False(t, revoked)

	require.NoError(t, tm.MarkSessionRevoked(ctx, "sess-1", 0)) // defaults to accessTTL
	revoked, err = tm.IsSessionRevoked(ctx, "sess-1")
	require.NoError(t, err)
	assert.True(t, revoked)

	mr.FastForward(16 * time.Minute)
	revoked, err = tm.IsSessionRevoked(ctx, "sess-1")
	require.NoError(t, err)
	assert.False(t, revoked)

	// Completion attempt counter increments and expires.
	n1, err := tm.IncrementCompletionAttempts(ctx, "jti-probe", time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n1)
	n2, err := tm.IncrementCompletionAttempts(ctx, "jti-probe", time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n2)
}
