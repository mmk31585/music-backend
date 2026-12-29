package limiter

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// epochWindow is the fixed window_start used for singleton rows (lockout,
	// cooldown) that are keyed only by (key_type, key_value).
	epochWindow = time.Unix(0, 0).UTC()
)

type postgresStore struct {
	db  *pgxpool.Pool
	cfg LimiterConfig
}

func newPostgresStore(db *pgxpool.Pool, cfg LimiterConfig) *postgresStore {
	return &postgresStore{db: db, cfg: cfg}
}

// windowStart returns the epoch-aligned fixed window start for a duration.
func windowStart(d time.Duration) time.Time {
	secs := int64(d.Seconds())
	if secs <= 0 {
		secs = 3600
	}
	return time.Unix((time.Now().Unix()/secs)*secs, 0).UTC()
}

func (s *postgresStore) getCounter(ctx context.Context, keyType, keyValue string, window time.Time) (int64, error) {
	var count int64
	err := s.db.QueryRow(ctx,
		`SELECT count FROM otp_limiter_state WHERE key_type=$1 AND key_value=$2 AND window_start=$3`,
		keyType, keyValue, window).Scan(&count)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (s *postgresStore) incrCounter(ctx context.Context, keyType, keyValue string, window time.Time) (int64, error) {
	var count int64
	err := s.db.QueryRow(ctx,
		`INSERT INTO otp_limiter_state (key_type, key_value, window_start, count)
		 VALUES ($1, $2, $3, 1)
		 ON CONFLICT (key_type, key_value, window_start)
		 DO UPDATE SET count = otp_limiter_state.count + 1, updated_at = now()
		 RETURNING count`,
		keyType, keyValue, window).Scan(&count)
	return count, err
}

func (s *postgresStore) rollbackCounter(ctx context.Context, keyType, keyValue string, window time.Time) {
	_, _ = s.db.Exec(ctx,
		`UPDATE otp_limiter_state SET count = count - 1, updated_at = now()
		 WHERE key_type=$1 AND key_value=$2 AND window_start=$3 AND count > 0`,
		keyType, keyValue, window)
}

func (s *postgresStore) getLockout(ctx context.Context, phone string) (breachCount int, lockedUntil time.Time, err error) {
	var bc int
	var lu *time.Time
	err = s.db.QueryRow(ctx,
		`SELECT count, locked_until FROM otp_limiter_state
		 WHERE key_type='phone:lockout' AND key_value=$1 AND window_start=$2`,
		phone, epochWindow).Scan(&bc, &lu)
	if err == pgx.ErrNoRows {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	if lu != nil {
		lockedUntil = *lu
	}
	return bc, lockedUntil, nil
}

func (s *postgresStore) setLockout(ctx context.Context, phone string, breachCount int, lockedUntil time.Time) error {
	_, err := s.db.Exec(ctx,
		`INSERT INTO otp_limiter_state (key_type, key_value, window_start, count, locked_until, updated_at)
		 VALUES ('phone:lockout', $1, $2, $3, $4, now())
		 ON CONFLICT (key_type, key_value, window_start)
		 DO UPDATE SET count = $3, locked_until = $4, updated_at = now()`,
		phone, epochWindow, breachCount, lockedUntil)
	return err
}

func (s *postgresStore) getCooldown(ctx context.Context, phone string) (time.Time, error) {
	var lu *time.Time
	err := s.db.QueryRow(ctx,
		`SELECT locked_until FROM otp_limiter_state
		 WHERE key_type='phone:cooldown' AND key_value=$1 AND window_start=$2`,
		phone, epochWindow).Scan(&lu)
	if err == pgx.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if lu != nil {
		return *lu, nil
	}
	return time.Time{}, nil
}

func (s *postgresStore) setCooldownNX(ctx context.Context, phone string, ttl time.Duration) error {
	lockedUntil := time.Now().Add(ttl)
	_, err := s.db.Exec(ctx,
		`INSERT INTO otp_limiter_state (key_type, key_value, window_start, count, locked_until, updated_at)
		 VALUES ('phone:cooldown', $1, $2, 1, $3, now())
		 ON CONFLICT (key_type, key_value, window_start)
		 DO UPDATE SET locked_until = CASE
			 WHEN otp_limiter_state.locked_until > now() THEN otp_limiter_state.locked_until
			 ELSE $3
		 END, count = 1, updated_at = now()`,
		phone, epochWindow, lockedUntil)
	return err
}

func (s *postgresStore) recordBreach(ctx context.Context, phone string) time.Duration {
	bc, _, err := s.getLockout(ctx, phone)
	if err != nil {
		return 0
	}
	bc++
	dur := s.cfg.escalationDuration(bc)
	lockedUntil := time.Now().Add(dur)
	_ = s.setLockout(ctx, phone, bc, lockedUntil)
	return dur
}

func (s *postgresStore) CheckSend(ctx context.Context, phone, deviceID, ip string) (Allowed, error) {
	now := time.Now()

	// 1. Lockout (escalating).
	_, lockedUntil, err := s.getLockout(ctx, phone)
	if err != nil {
		return Allowed{}, err
	}
	if !lockedUntil.IsZero() && lockedUntil.After(now) {
		return Allowed{Allowed: false, Reason: "locked out", RetryAfter: lockedUntil.Sub(now)}, nil
	}

	// 2-7. Caps (checked before cooldown).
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
	// Distinct phones per IP: not representable in the count-based Postgres
	// fallback table; skipped in fallback mode (Redis is authoritative).
	if denied, err := s.globalCapHour(ctx); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}
	if denied, err := s.globalCapDay(ctx); err != nil {
		return Allowed{}, err
	} else if !denied.Allowed {
		return denied, nil
	}

	// 8. Resend cooldown (last).
	cooldownUntil, err := s.getCooldown(ctx, phone)
	if err != nil {
		return Allowed{}, err
	}
	if !cooldownUntil.IsZero() && cooldownUntil.After(now) {
		return Allowed{Allowed: false, Reason: "resend cooldown", RetryAfter: cooldownUntil.Sub(now)}, nil
	}

	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) phoneCap(ctx context.Context, phone string) (Allowed, error) {
	phoneCount, err := s.getCounter(ctx, "phone:send", phone, windowStart(s.cfg.PerPhoneWindow))
	if err != nil {
		return Allowed{}, err
	}
	if phoneCount >= int64(s.cfg.MaxSendsPerPhone) {
		dur := s.recordBreach(ctx, phone)
		return Allowed{Allowed: false, Reason: "per-phone cap exceeded", RetryAfter: dur}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) deviceCap(ctx context.Context, deviceID string) (Allowed, error) {
	if strings.TrimSpace(deviceID) == "" {
		return Allowed{Allowed: true}, nil
	}
	deviceCount, err := s.getCounter(ctx, "device:send", deviceID, windowStart(time.Hour))
	if err != nil {
		return Allowed{}, err
	}
	if deviceCount >= int64(s.cfg.MaxSendsPerDevicePerHour) {
		return Allowed{Allowed: false, Reason: "device cap exceeded",
			RetryAfter: time.Until(windowStart(time.Hour).Add(time.Hour))}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) ipCap(ctx context.Context, ip string) (Allowed, error) {
	if strings.TrimSpace(ip) == "" {
		return Allowed{Allowed: true}, nil
	}
	ipCount, err := s.getCounter(ctx, "ip:send", ip, windowStart(time.Hour))
	if err != nil {
		return Allowed{}, err
	}
	if ipCount >= int64(s.cfg.MaxSendsPerIPPerHour) {
		return Allowed{Allowed: false, Reason: "ip cap exceeded",
			RetryAfter: time.Until(windowStart(time.Hour).Add(time.Hour))}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) globalCapHour(ctx context.Context) (Allowed, error) {
	globalHour, err := s.getCounter(ctx, "global:hour", "global", windowStart(time.Hour))
	if err != nil {
		return Allowed{}, err
	}
	if globalHour >= int64(s.cfg.GlobalMaxPerHour) {
		return Allowed{Allowed: false, Reason: globalCapReason,
			RetryAfter: time.Until(windowStart(time.Hour).Add(time.Hour))}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) globalCapDay(ctx context.Context) (Allowed, error) {
	globalDay, err := s.getCounter(ctx, "global:day", "global", windowStart(24*time.Hour))
	if err != nil {
		return Allowed{}, err
	}
	if globalDay >= int64(s.cfg.GlobalMaxPerDay) {
		return Allowed{Allowed: false, Reason: globalCapReason,
			RetryAfter: time.Until(windowStart(24 * time.Hour).Add(24 * time.Hour))}, nil
	}
	return Allowed{Allowed: true}, nil
}

func (s *postgresStore) RecordSend(ctx context.Context, phone, deviceID, ip string) error {
	type counterSpec struct {
		keyType  string
		keyValue string
		window   time.Time
		cap      int64
	}
	counters := make([]counterSpec, 0, 5)
	counters = append(counters, counterSpec{
		"phone:send", phone, windowStart(s.cfg.PerPhoneWindow), int64(s.cfg.MaxSendsPerPhone),
	})
	if strings.TrimSpace(deviceID) != "" {
		counters = append(counters, counterSpec{
			"device:send", deviceID, windowStart(time.Hour), int64(s.cfg.MaxSendsPerDevicePerHour),
		})
	}
	if strings.TrimSpace(ip) != "" {
		counters = append(counters, counterSpec{
			"ip:send", ip, windowStart(time.Hour), int64(s.cfg.MaxSendsPerIPPerHour),
		})
	}
	counters = append(counters,
		counterSpec{"global:hour", "global", windowStart(time.Hour), int64(s.cfg.GlobalMaxPerHour)},
		counterSpec{"global:day", "global", windowStart(24 * time.Hour), int64(s.cfg.GlobalMaxPerDay)},
	)
	counts := make([]int64, len(counters))
	for i, c := range counters {
		n, err := s.incrCounter(ctx, c.keyType, c.keyValue, c.window)
		if err != nil {
			return err
		}
		counts[i] = n
	}

	over := -1
	for i, c := range counters {
		if counts[i] > c.cap {
			over = i
			break
		}
	}

	if over >= 0 {
		for _, c := range counters {
			s.rollbackCounter(ctx, c.keyType, c.keyValue, c.window)
		}
		if over == 0 {
			s.recordBreach(ctx, phone)
		}
		return ErrOverCap
	}

	_ = s.setCooldownNX(ctx, phone, s.cfg.ResendCooldown)
	return nil
}

func (s *postgresStore) RecordVerifyFailure(ctx context.Context, phone string) error {
	window := windowStart(time.Hour)
	count, err := s.getCounter(ctx, "phone:verifyfail", phone, window)
	if err != nil {
		return err
	}
	count++
	lockedUntil := time.Time{}
	if count >= int64(s.cfg.VerifyMaxFailures) {
		lockedUntil = time.Now().Add(s.cfg.VerifyLockDuration)
	}
	_, err = s.db.Exec(ctx,
		`INSERT INTO otp_limiter_state (key_type, key_value, window_start, count, locked_until, updated_at)
		 VALUES ('phone:verifyfail', $1, $2, $3, $4, now())
		 ON CONFLICT (key_type, key_value, window_start)
		 DO UPDATE SET count = $3, locked_until = $4, updated_at = now()`,
		phone, window, count, lockedUntil)
	return err
}

func (s *postgresStore) CheckVerifyAllowed(ctx context.Context, phone string) (Allowed, error) {
	now := time.Now()
	window := windowStart(time.Hour)
	var lockedUntil *time.Time
	err := s.db.QueryRow(ctx,
		`SELECT locked_until FROM otp_limiter_state
		 WHERE key_type='phone:verifyfail' AND key_value=$1 AND window_start=$2`,
		phone, window).Scan(&lockedUntil)
	if err == pgx.ErrNoRows {
		return Allowed{Allowed: true}, nil
	}
	if err != nil {
		return Allowed{}, err
	}
	if lockedUntil != nil && lockedUntil.After(now) {
		return Allowed{Allowed: false, Reason: "verify locked", RetryAfter: lockedUntil.Sub(now)}, nil
	}
	return Allowed{Allowed: true}, nil
}
