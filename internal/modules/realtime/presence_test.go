package realtime

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func newTestPresenceRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func TestPresenceManagerHeartbeat(t *testing.T) {
	_, rdb := newTestPresenceRedis(t)
	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.True(t, online)
}

func TestPresenceManagerOfflineAfterTTL(t *testing.T) {
	mr, rdb := newTestPresenceRedis(t)
	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 1*time.Second)
	require.NoError(t, err)

	mr.FastForward(2 * time.Second)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.False(t, online)
}

func TestPresenceManagerRemove(t *testing.T) {
	_, rdb := newTestPresenceRedis(t)
	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)

	err = pm.Remove(context.Background(), "user-1", "device-1")
	require.NoError(t, err)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.False(t, online)
}

func TestPresenceManagerDifferentDevices(t *testing.T) {
	_, rdb := newTestPresenceRedis(t)
	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)
	err = pm.Heartbeat(context.Background(), "user-1", "device-2", 30*time.Second)
	require.NoError(t, err)

	assert.True(t, pm.IsOnline(context.Background(), "user-1", "device-1"))
	assert.True(t, pm.IsOnline(context.Background(), "user-1", "device-2"))
	assert.False(t, pm.IsOnline(context.Background(), "user-2", "device-1"))
}
