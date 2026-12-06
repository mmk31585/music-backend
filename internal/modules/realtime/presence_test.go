package realtime

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestPresenceManagerHeartbeat(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
		DB:   15,
	})
	defer rdb.Close()
	defer rdb.FlushDB(context.Background())

	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.True(t, online)
}

func TestPresenceManagerOfflineAfterTTL(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
		DB:   15,
	})
	defer rdb.Close()
	defer rdb.FlushDB(context.Background())

	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 50*time.Millisecond)
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.False(t, online)
}

func TestPresenceManagerRemove(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
		DB:   15,
	})
	defer rdb.Close()
	defer rdb.FlushDB(context.Background())

	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)

	err = pm.Remove(context.Background(), "user-1", "device-1")
	require.NoError(t, err)

	online := pm.IsOnline(context.Background(), "user-1", "device-1")
	assert.False(t, online)
}

func TestPresenceManagerDifferentDevices(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
		DB:   15,
	})
	defer rdb.Close()
	defer rdb.FlushDB(context.Background())

	pm := NewPresenceManager(rdb, zap.NewNop())

	err := pm.Heartbeat(context.Background(), "user-1", "device-1", 30*time.Second)
	require.NoError(t, err)
	err = pm.Heartbeat(context.Background(), "user-1", "device-2", 30*time.Second)
	require.NoError(t, err)

	assert.True(t, pm.IsOnline(context.Background(), "user-1", "device-1"))
	assert.True(t, pm.IsOnline(context.Background(), "user-1", "device-2"))
	assert.False(t, pm.IsOnline(context.Background(), "user-2", "device-1"))
}
