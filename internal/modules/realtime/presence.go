package realtime

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// PresenceStore is the interface for presence storage.
type PresenceStore interface {
	SetPresence(ctx context.Context, userID, deviceID string, ttl time.Duration) error
	GetPresence(ctx context.Context, userID string) (map[string]time.Time, error)
	RemovePresence(ctx context.Context, userID, deviceID string) error
}

// RedisPresenceStore stores presence in Redis with TTL keys.
type RedisPresenceStore struct {
	rdb *redis.Client
	log *zap.Logger
}

func NewRedisPresenceStore(rdb *redis.Client, log *zap.Logger) *RedisPresenceStore {
	return &RedisPresenceStore{rdb: rdb, log: log}
}

func (s *RedisPresenceStore) SetPresence(ctx context.Context, userID, deviceID string, ttl time.Duration) error {
	key := "realtime:presence:" + userID + ":" + deviceID
	if err := s.rdb.Set(ctx, key, "1", ttl).Err(); err != nil {
		s.log.Warn("realtime presence: redis set failed",
			zap.String("user_id", userID), zap.String("device_id", deviceID), zap.Error(err))
		return err
	}
	return nil
}

func (s *RedisPresenceStore) GetPresence(ctx context.Context, userID string) (map[string]time.Time, error) {
	pattern := "realtime:presence:" + userID + ":*"
	keys, err := s.rdb.Keys(ctx, pattern).Result()
	if err != nil {
		return nil, err
	}
	result := make(map[string]time.Time, len(keys))
	for _, key := range keys {
		deviceID := key[len("realtime:presence:"):]
		deviceID = deviceID[stringsIndex(deviceID, ":")+1:]
		ttl, err := s.rdb.TTL(ctx, key).Result()
		if err == nil && ttl > 0 {
			result[deviceID] = time.Now().Add(ttl)
		}
	}
	return result, nil
}

func (s *RedisPresenceStore) RemovePresence(ctx context.Context, userID, deviceID string) error {
	key := "realtime:presence:" + userID + ":" + deviceID
	if err := s.rdb.Del(ctx, key).Err(); err != nil {
		return err
	}
	return nil
}

// InMemoryPresenceStore is a single-instance fallback when Redis is unavailable.
type InMemoryPresenceStore struct {
	mu   sync.RWMutex
	data map[string]map[string]time.Time // userID -> deviceID -> expiry
	log  *zap.Logger
}

func NewInMemoryPresenceStore(log *zap.Logger) *InMemoryPresenceStore {
	return &InMemoryPresenceStore{
		data: make(map[string]map[string]time.Time),
		log:  log,
	}
}

func (s *InMemoryPresenceStore) SetPresence(ctx context.Context, userID, deviceID string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data[userID] == nil {
		s.data[userID] = make(map[string]time.Time)
	}
	s.data[userID][deviceID] = time.Now().Add(ttl)
	return nil
}

func (s *InMemoryPresenceStore) GetPresence(ctx context.Context, userID string) (map[string]time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	devices, ok := s.data[userID]
	if !ok {
		return make(map[string]time.Time), nil
	}
	now := time.Now()
	result := make(map[string]time.Time, len(devices))
	for deviceID, expiry := range devices {
		if expiry.After(now) {
			result[deviceID] = expiry
		}
	}
	return result, nil
}

func (s *InMemoryPresenceStore) RemovePresence(ctx context.Context, userID, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if devices, ok := s.data[userID]; ok {
		delete(devices, deviceID)
		if len(devices) == 0 {
			delete(s.data, userID)
		}
	}
	return nil
}

// PresenceManager orchestrates presence tracking with Redis primary and in-memory fallback.
type PresenceManager struct {
	primary     PresenceStore
	fallback    PresenceStore
	useFallback bool
	log         *zap.Logger
}

func NewPresenceManager(rdb *redis.Client, log *zap.Logger) *PresenceManager {
	return &PresenceManager{
		primary:  NewRedisPresenceStore(rdb, log),
		fallback: NewInMemoryPresenceStore(log),
		log:      log,
	}
}

func (pm *PresenceManager) Heartbeat(ctx context.Context, userID, deviceID string, ttl time.Duration) error {
	err := pm.primary.SetPresence(ctx, userID, deviceID, ttl)
	if err != nil {
		pm.useFallback = true
		pm.log.Warn("realtime presence: Redis unavailable, using in-memory fallback",
			zap.String("user_id", userID), zap.String("device_id", deviceID), zap.Error(err))
		if ferr := pm.fallback.SetPresence(ctx, userID, deviceID, ttl); ferr != nil {
			return ferr
		}
	}
	return nil
}

func (pm *PresenceManager) IsOnline(ctx context.Context, userID, deviceID string) bool {
	if pm.useFallback {
		presences, err := pm.fallback.GetPresence(ctx, userID)
		if err != nil {
			return false
		}
		_, ok := presences[deviceID]
		return ok
	}
	presences, err := pm.primary.GetPresence(ctx, userID)
	if err != nil {
		return false
	}
	_, ok := presences[deviceID]
	return ok
}

func (pm *PresenceManager) Remove(ctx context.Context, userID, deviceID string) error {
	if err := pm.primary.RemovePresence(ctx, userID, deviceID); err != nil {
		// Ignore errors on remove - best effort
	}
	if pm.useFallback {
		if err := pm.fallback.RemovePresence(ctx, userID, deviceID); err != nil {
			return err
		}
	}
	return nil
}

func stringsIndex(s, sep string) int {
	for i := 0; i <= len(s)-len(sep); i++ {
		if s[i:i+len(sep)] == sep {
			return i
		}
	}
	return -1
}
