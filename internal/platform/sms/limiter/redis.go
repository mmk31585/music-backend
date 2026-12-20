package limiter

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type redisStore struct {
	rdb *redis.Client
	cfg LimiterConfig
}

func newRedisStore(rdb *redis.Client, cfg LimiterConfig) *redisStore {
	return &redisStore{rdb: rdb, cfg: cfg}
}

// compositeLockout serializes "breachCount|lockedUntilUnix".
func compositeLockout(breachCount int, lockedUntil time.Time) string {
	return strconv.Itoa(breachCount) + "|" + strconv.FormatInt(lockedUntil.Unix(), 10)
}

func parseCompositeLockout(val string) (breachCount int, lockedUntil time.Time) {
	parts := strings.SplitN(val, "|", 2)
	if len(parts) == 1 {
		if n, err := strconv.Atoi(parts[0]); err == nil {
			breachCount = n
		}
		return
	}
	if n, err := strconv.Atoi(parts[0]); err == nil {
		breachCount = n
	}
	if ts, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
		lockedUntil = time.Unix(ts, 0)
	}
	return
}

func (s *redisStore) CheckSend(ctx context.Context, phone, deviceID, ip string) (Allowed, error) {
	// 1. Lockout (escalating). Detect via Redis key presence so miniredis
	// FastForward expiry is honored.
	if val, err := s.rdb.Get(ctx, key("phone", "lockout", phone)).Result(); err == nil && val != "" {
		_, lockedUntil := parseCompositeLockout(val)
		ttl, _ := s.rdb.TTL(ctx, key("phone", "lockout", phone)).Result()
		if ttl > 0 {
			return Allowed{Allowed: false, Reason: "locked out", RetryAfter: ttl}, nil
		}
		// Key exists but expired: reset breach count so re-escalation starts
		// cleanly on the next breach.
		_ = lockedUntil
	} else if err != nil && err != redis.Nil {
		return Allowed{}, err
	}

	// 2-7. Caps (checked before cooldown so a hard cap is reported rather
	// than a transient cooldown when both apply).
	if denied, err := s.phoneCap(ctx, phone); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.deviceCap(ctx, deviceID); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.ipCap(ctx, ip); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.distinctPhonesPerIP(ctx, ip, phone); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.globalCap(ctx, "hour", int64(s.cfg.GlobalMaxPerHour), key("global", "hour"), time.Hour); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.globalCap(ctx, "day", int64(s.cfg.GlobalMaxPerDay), key("global", "day"), 24*time.Hour); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}

	// 8. Resend cooldown (last: only applies when no hard cap is exceeded).
	cooldownTTL, err := s.rdb.TTL(ctx, key("phone", "cooldown", phone)).Result()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if err == nil && cooldownTTL > 0 {
		return Allowed{Allowed: false, Reason: "resend cooldown", RetryAfter: cooldownTTL}, nil
	}

	return Allowed{Allowed: true}, nil
}

func (s *redisStore) phoneCap(ctx context.Context, phone string) (Allowed, error) {
	phoneCount, err := s.rdb.Get(ctx, key("phone", "send", phone)).Int64()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if phoneCount >= int64(s.cfg.MaxSendsPerPhone) {
		dur := s.recordBreach(ctx, phone)
		return Allowed{Allowed: false, Reason: "per-phone cap exceeded", RetryAfter: dur}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *redisStore) deviceCap(ctx context.Context, deviceID string) (Allowed, error) {
	if strings.TrimSpace(deviceID) == "" {
		return Allowed{Allowed: true}, nil
	}
	deviceCount, err := s.rdb.Get(ctx, key("device", "send", deviceID)).Int64()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if deviceCount >= int64(s.cfg.MaxSendsPerDevicePerHour) {
		ttl, _ := s.rdb.TTL(ctx, key("device", "send", deviceID)).Result()
		return Allowed{Allowed: false, Reason: "device cap exceeded", RetryAfter: ttl}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *redisStore) ipCap(ctx context.Context, ip string) (Allowed, error) {
	if strings.TrimSpace(ip) == "" {
		return Allowed{Allowed: true}, nil
	}
	ipCount, err := s.rdb.Get(ctx, key("ip", "send", ip)).Int64()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if ipCount >= int64(s.cfg.MaxSendsPerIPPerHour) {
		ttl, _ := s.rdb.TTL(ctx, key("ip", "send", ip)).Result()
		return Allowed{Allowed: false, Reason: "ip cap exceeded", RetryAfter: ttl}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *redisStore) distinctPhonesPerIP(ctx context.Context, ip, phone string) (Allowed, error) {
	if strings.TrimSpace(ip) == "" {
		return Allowed{Allowed: true}, nil
	}
	member, err := s.rdb.SIsMember(ctx, key("ip", "distinct", ip), phone).Result()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if !member {
		distinctCount, err := s.rdb.SCard(ctx, key("ip", "distinct", ip)).Result()
		if err != nil && err != redis.Nil {
			return Allowed{}, err
		}
		if distinctCount >= int64(s.cfg.MaxDistinctPhonesPerIP) {
			ttl, _ := s.rdb.TTL(ctx, key("ip", "distinct", ip)).Result()
			return Allowed{Allowed: false, Reason: "distinct phones per IP cap exceeded", RetryAfter: ttl}, nil
		}
	}
	return Allowed{Allowed: true}, nil
}

func (s *redisStore) globalCap(ctx context.Context, window string, cap int64, key string, ttl time.Duration) (Allowed, error) {
	count, err := s.rdb.Get(ctx, key).Int64()
	if err != nil && err != redis.Nil {
		return Allowed{}, err
	}
	if count >= cap {
		ttlVal, _ := s.rdb.TTL(ctx, key).Result()
		return Allowed{Allowed: false, Reason: globalCapReason, RetryAfter: ttlVal}, nil
	}
	return Allowed{Allowed: true}, nil
}

// recordBreach records an escalating lockout breach for the phone and returns
// the lockout duration applied. If the phone is already locked out (key
// present with TTL > 0), it does not escalate further and returns the
// remaining TTL. The lockout key carries a TTL equal to the lockout duration
// so it expires automatically (honored by miniredis FastForward). The breach
// count is tracked in a separate key (TTL = per-phone window) so it survives
// lockout expiry and drives escalation across breaches.
func (s *redisStore) recordBreach(ctx context.Context, phone string) time.Duration {
	// Read persistent breach count.
	bcStr, err := s.rdb.Get(ctx, key("phone", "breachcount", phone)).Result()
	bc := 0
	if err == nil {
		if n, perr := strconv.Atoi(bcStr); perr == nil {
			bc = n
		}
	} else if err != redis.Nil {
		return 0
	}
	// If a lockout is already active (key exists with TTL > 0), do not
	// escalate; return the remaining TTL.
	if val, lerr := s.rdb.Get(ctx, key("phone", "lockout", phone)).Result(); lerr == nil && val != "" {
		if ttl, terr := s.rdb.TTL(ctx, key("phone", "lockout", phone)).Result(); terr == nil && ttl > 0 {
			return ttl
		}
	}
	bc++
	dur := s.cfg.escalationDuration(bc)
	lockedUntil := time.Now().Add(dur)
	pipe := s.rdb.Pipeline()
	pipe.Set(ctx, key("phone", "lockout", phone), compositeLockout(bc, lockedUntil), dur)
	pipe.Incr(ctx, key("phone", "breachcount", phone))
	pipe.Expire(ctx, key("phone", "breachcount", phone), s.cfg.PerPhoneWindow)
	pipe.Exec(ctx)
	return dur
}

func (s *redisStore) lockoutState(ctx context.Context, phone string) (breachCount int, lockedUntil time.Time, err error) {
	return s.stateForKey(ctx, key("phone", "lockout", phone))
}

func (s *redisStore) verifyfailState(ctx context.Context, phone string) (breachCount int, lockedUntil time.Time, err error) {
	return s.stateForKey(ctx, key("phone", "verifyfail", phone))
}

func (s *redisStore) stateForKey(ctx context.Context, k string) (breachCount int, lockedUntil time.Time, err error) {
	val, err := s.rdb.Get(ctx, k).Result()
	if err == redis.Nil {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	bc, lu := parseCompositeLockout(val)
	return bc, lu, nil
}

func (s *redisStore) RecordSend(ctx context.Context, phone, deviceID, ip string) error {
	type counterSpec struct {
		key string
		cap int64
		ttl time.Duration
	}
	counters := make([]counterSpec, 0, 5)
	counters = append(counters, counterSpec{
		key: key("phone", "send", phone), cap: int64(s.cfg.MaxSendsPerPhone), ttl: s.cfg.PerPhoneWindow,
	})
	if strings.TrimSpace(deviceID) != "" {
		counters = append(counters, counterSpec{
			key: key("device", "send", deviceID), cap: int64(s.cfg.MaxSendsPerDevicePerHour), ttl: time.Hour,
		})
	}
	if strings.TrimSpace(ip) != "" {
		counters = append(counters, counterSpec{
			key: key("ip", "send", ip), cap: int64(s.cfg.MaxSendsPerIPPerHour), ttl: time.Hour,
		})
	}
	counters = append(counters,
		counterSpec{key: key("global", "hour"), cap: int64(s.cfg.GlobalMaxPerHour), ttl: time.Hour},
		counterSpec{key: key("global", "day"), cap: int64(s.cfg.GlobalMaxPerDay), ttl: 24 * time.Hour},
	)
	counts := make([]int64, len(counters))
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.IntCmd, len(counters))
	for i, c := range counters {
		cmds[i] = pipe.Incr(ctx, c.key)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		for i := 0; i < len(counters); i++ {
			if cmds[i].Err() == nil {
				s.rdb.Decr(ctx, counters[i].key)
			}
		}
		return err
	}
	// Set expiry on counters that just started a new window.
	expirePipe := s.rdb.Pipeline()
	for i, c := range counters {
		counts[i] = cmds[i].Val()
		if counts[i] == 1 {
			expirePipe.Expire(ctx, c.key, c.ttl)
		}
	}
	expirePipe.Exec(ctx)

	over := -1
	for i, c := range counters {
		if counts[i] > c.cap {
			over = i
			break
		}
	}

	// Distinct phones per IP (only when IP is present).
	if strings.TrimSpace(ip) != "" {
		added, _ := s.rdb.SAdd(ctx, key("ip", "distinct", ip), phone).Result()
		s.rdb.Expire(ctx, key("ip", "distinct", ip), time.Hour)
		distinctCount, _ := s.rdb.SCard(ctx, key("ip", "distinct", ip)).Result()
		if added == 1 && distinctCount > int64(s.cfg.MaxDistinctPhonesPerIP) {
			s.rdb.SRem(ctx, key("ip", "distinct", ip), phone)
			over = len(counters) // mark distinct as the over counter
		}
	}

	if over >= 0 {
		// Roll back every counter touched so none exceed their cap.
		for _, c := range counters {
			s.rdb.Decr(ctx, c.key)
		}
		if over == 0 {
			s.recordBreach(ctx, phone)
		}
		return ErrOverCap
	}

	// Resend cooldown (NX: do not extend an active cooldown).
	s.rdb.SetNX(ctx, key("phone", "cooldown", phone), "1", s.cfg.ResendCooldown)
	return nil
}

func (s *redisStore) RecordVerifyFailure(ctx context.Context, phone string) error {
	val, err := s.rdb.Get(ctx, key("phone", "verifyfail", phone)).Result()
	failCount := 0
	if err == nil {
		failCount, _ = parseCompositeLockout(val)
	} else if err != redis.Nil {
		return err
	}
	failCount++
	if failCount >= s.cfg.VerifyMaxFailures {
		lockedUntil := time.Now().Add(s.cfg.VerifyLockDuration)
		s.rdb.Set(ctx, key("phone", "verifyfail", phone), compositeLockout(failCount, lockedUntil), s.cfg.VerifyLockDuration)
	} else {
		s.rdb.Set(ctx, key("phone", "verifyfail", phone), compositeLockout(failCount, time.Time{}), s.cfg.PerPhoneWindow)
	}
	return nil
}

func (s *redisStore) CheckVerifyAllowed(ctx context.Context, phone string) (Allowed, error) {
	val, err := s.rdb.Get(ctx, key("phone", "verifyfail", phone)).Result()
	if err == redis.Nil {
		return Allowed{Allowed: true}, nil
	}
	if err != nil {
		return Allowed{}, err
	}
	failCount, _ := parseCompositeLockout(val)
	if failCount >= s.cfg.VerifyMaxFailures {
		ttl, _ := s.rdb.TTL(ctx, key("phone", "verifyfail", phone)).Result()
		if ttl > 0 {
			return Allowed{Allowed: false, Reason: "verify locked", RetryAfter: ttl}, nil
		}
		// Key exists but TTL expired → no longer locked.
		return Allowed{Allowed: true}, nil
	}
	return Allowed{Allowed: true}, nil
}

// key builds a limiter counter key from segments.
func key(segments ...string) string {
	return strings.Join(segments, ":")
}
