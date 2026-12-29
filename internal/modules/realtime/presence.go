package realtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

var errRedisUnavailable = errors.New("redis client unavailable")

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
	if log == nil {
		log = zap.NewNop()
	}
	return &RedisPresenceStore{rdb: rdb, log: log}
}

func (s *RedisPresenceStore) SetPresence(ctx context.Context, userID, deviceID string, ttl time.Duration) error {
	if s.rdb == nil {
		return errRedisUnavailable
	}
	key := "realtime:presence:" + userID + ":" + deviceID
	if err := s.rdb.Set(ctx, key, "1", ttl).Err(); err != nil {
		s.log.Warn("realtime presence: redis set failed",
			zap.String("user_id", userID), zap.String("device_id", deviceID), zap.Error(err))
		return err
	}
	return nil
}

func (s *RedisPresenceStore) GetPresence(ctx context.Context, userID string) (map[string]time.Time, error) {
	if s.rdb == nil {
		return nil, errRedisUnavailable
	}
	prefix := "realtime:presence:" + userID + ":"
	pattern := prefix + "*"
	result := make(map[string]time.Time)

	var cursor uint64
	for {
		keys, next, err := s.rdb.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			deviceID := strings.TrimPrefix(key, prefix)
			if deviceID == "" {
				continue
			}
			ttl, err := s.rdb.TTL(ctx, key).Result()
			if err == nil && ttl > 0 {
				result[deviceID] = time.Now().Add(ttl)
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return result, nil
}

func (s *RedisPresenceStore) RemovePresence(ctx context.Context, userID, deviceID string) error {
	if s.rdb == nil {
		return errRedisUnavailable
	}
	key := "realtime:presence:" + userID + ":" + deviceID
	return s.rdb.Del(ctx, key).Err()
}

// InMemoryPresenceStore is a single-instance fallback when Redis is unavailable.
type InMemoryPresenceStore struct {
	mu   sync.RWMutex
	data map[string]map[string]time.Time // userID -> deviceID -> expiry
	log  *zap.Logger
}

func NewInMemoryPresenceStore(log *zap.Logger) *InMemoryPresenceStore {
	if log == nil {
		log = zap.NewNop()
	}
	return &InMemoryPresenceStore{
		data: make(map[string]map[string]time.Time),
		log:  log,
	}
}

func (s *InMemoryPresenceStore) SetPresence(_ context.Context, userID, deviceID string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data[userID] == nil {
		s.data[userID] = make(map[string]time.Time)
	}
	s.data[userID][deviceID] = time.Now().Add(ttl)
	return nil
}

func (s *InMemoryPresenceStore) GetPresence(_ context.Context, userID string) (map[string]time.Time, error) {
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

func (s *InMemoryPresenceStore) RemovePresence(_ context.Context, userID, deviceID string) error {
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

// PresenceManager orchestrates presence tracking with Redis primary and thread-safe in-memory fallback.
// Transient Redis errors fall back for that call without permanently disabling Redis.
type PresenceManager struct {
	primary  PresenceStore
	fallback PresenceStore
	log      *zap.Logger
}

func NewPresenceManager(rdb *redis.Client, log *zap.Logger) *PresenceManager {
	if log == nil {
		log = zap.NewNop()
	}
	return &PresenceManager{
		primary:  NewRedisPresenceStore(rdb, log),
		fallback: NewInMemoryPresenceStore(log),
		log:      log,
	}
}

func (pm *PresenceManager) Heartbeat(ctx context.Context, userID, deviceID string, ttl time.Duration) error {
	if pm == nil || userID == "" || deviceID == "" {
		return nil
	}
	if err := pm.primary.SetPresence(ctx, userID, deviceID, ttl); err != nil {
		if !errors.Is(err, errRedisUnavailable) {
			pm.log.Warn("realtime presence: Redis unavailable, using in-memory fallback",
				zap.String("user_id", userID), zap.String("device_id", deviceID), zap.Error(err))
		}
		return pm.fallback.SetPresence(ctx, userID, deviceID, ttl)
	}
	// Keep fallback clean on Redis recovery.
	_ = pm.fallback.RemovePresence(ctx, userID, deviceID)
	return nil
}

func (pm *PresenceManager) GetAllOnline(ctx context.Context, userID string) map[string]time.Time {
	if pm == nil || userID == "" {
		return map[string]time.Time{}
	}
	presences, err := pm.primary.GetPresence(ctx, userID)
	if err != nil {
		fb, ferr := pm.fallback.GetPresence(ctx, userID)
		if ferr != nil {
			return map[string]time.Time{}
		}
		return fb
	}
	if fb, ferr := pm.fallback.GetPresence(ctx, userID); ferr == nil {
		for k, v := range fb {
			if existing, ok := presences[k]; !ok || v.After(existing) {
				presences[k] = v
			}
		}
	}
	return presences
}

func (pm *PresenceManager) IsOnline(ctx context.Context, userID, deviceID string) bool {
	if pm == nil || userID == "" || deviceID == "" {
		return false
	}
	presences := pm.GetAllOnline(ctx, userID)
	_, ok := presences[deviceID]
	return ok
}

func (pm *PresenceManager) Remove(ctx context.Context, userID, deviceID string) error {
	if pm == nil || userID == "" || deviceID == "" {
		return nil
	}
	_ = pm.primary.RemovePresence(ctx, userID, deviceID)
	return pm.fallback.RemovePresence(ctx, userID, deviceID)
}
