package limiter

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mmk31585/music-backend/internal/common/phone"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Allowed is the result of a Check* call.
type Allowed struct {
	Allowed    bool
	RetryAfter time.Duration
	Reason     string
}

// LimiterConfig configures the OTP abuse/cost protection limiter.
type LimiterConfig struct {
	Enabled                  bool
	ResendCooldown           time.Duration
	MaxSendsPerPhone         int
	PerPhoneWindow           time.Duration
	LockoutEscalation        []time.Duration
	MaxSendsPerDevicePerHour int
	MaxSendsPerIPPerHour     int
	MaxDistinctPhonesPerIP   int
	GlobalMaxPerHour         int
	GlobalMaxPerDay          int
	VerifyMaxFailures        int
	VerifyLockDuration       time.Duration
	TrustedProxies           []*net.IPNet
}

var (
	// ErrInvalidPhone is returned when the phone is not a valid Iranian mobile.
	ErrInvalidPhone = phone.ErrInvalidPhone
	// ErrTemporarilyUnavailable is returned when the limiter cannot make a
	// decision (both stores down or global SMS-pumping cap exceeded). Callers
	// must refuse the send — never fail open.
	ErrTemporarilyUnavailable = errors.New("sms: temporarily unavailable")
	// ErrOverCap is returned by RecordSend when a counter would exceed its cap.
	ErrOverCap = errors.New("sms: limit exceeded")
)

// globalCapReason is the denial reason the stores assign to the global cap;
// the Limiter converts it into a generic error + ALERT log so the cap itself
// is never leaked in the error message.
const globalCapReason = "global cap"

// Limiter enforces OTP send/verify rate limits with a Redis primary and a
// Postgres fallback. It never fails open: if both stores are unavailable it
// returns an error and the caller must refuse the send.
type Limiter interface {
	// CheckSend reads counters without incrementing. Returns Allowed{Allowed:true}
	// when the send may proceed, or Allowed{Allowed:false, Reason, RetryAfter}
	// when it must be refused. A non-nil error means the decision could not be
	// made and the send must be refused.
	CheckSend(ctx context.Context, phoneNumber, deviceID, ip, purpose string) (Allowed, error)
	// RecordSend increments all send counters atomically-ish. Returns ErrOverCap
	// (rolled back) when a counter would exceed its cap.
	RecordSend(ctx context.Context, phoneNumber, deviceID, ip, purpose string) error
	// RecordVerifyFailure increments the per-phone verify-failure counter and
	// locks the phone when the cap is reached.
	RecordVerifyFailure(ctx context.Context, phoneNumber string) error
	// CheckVerifyAllowed reports whether verify attempts are allowed for the phone.
	CheckVerifyAllowed(ctx context.Context, phoneNumber string) (Allowed, error)
}

// Store is the storage backend for counter reads/writes. Redis is the primary;
// Postgres is the fallback. Each store fully implements the check/record logic.
type Store interface {
	CheckSend(ctx context.Context, phone, deviceID, ip string) (Allowed, error)
	RecordSend(ctx context.Context, phone, deviceID, ip string) error
	CheckVerifyAllowed(ctx context.Context, phone string) (Allowed, error)
	RecordVerifyFailure(ctx context.Context, phone string) error
}

type limiter struct {
	cfg   LimiterConfig
	redis Store
	pg    Store
}

var _ Limiter = (*limiter)(nil)

// New creates a Limiter backed by Redis (primary) with Postgres fallback.
// Either client may be nil; if both are nil every decision returns an error.
// The Limiter interface value is returned (rather than *Limiter) because a
// pointer to an interface is not directly callable in Go.
func New(rdb *redis.Client, db *pgxpool.Pool, cfg LimiterConfig) Limiter {
	l := &limiter{cfg: cfg}
	if rdb != nil {
		l.redis = newRedisStore(rdb, cfg)
	}
	if db != nil {
		l.pg = newPostgresStore(db, cfg)
	}
	return l
}

func (l *limiter) CheckSend(ctx context.Context, phoneNumber, deviceID, ip, purpose string) (Allowed, error) {
	if !l.cfg.Enabled {
		return Allowed{Allowed: true}, nil
	}
	if !phone.ValidateIranianMobile(phoneNumber) {
		return Allowed{Allowed: false, Reason: "invalid phone"}, ErrInvalidPhone
	}

	a, err := l.decision(ctx, func() (Allowed, error) {
		if l.redis != nil {
			return l.redis.CheckSend(ctx, phoneNumber, deviceID, ip)
		}
		return Allowed{Allowed: false}, ErrTemporarilyUnavailable
	}, func() (Allowed, error) {
		if l.pg != nil {
			return l.pg.CheckSend(ctx, phoneNumber, deviceID, ip)
		}
		return Allowed{Allowed: false}, ErrTemporarilyUnavailable
	})
	if err != nil {
		return Allowed{Allowed: false}, err
	}
	if !a.Allowed && a.Reason == globalCapReason {
		zap.L().Warn("sms pumping global cap exceeded")
		return Allowed{Allowed: false, Reason: "temporarily unavailable", RetryAfter: a.RetryAfter}, ErrTemporarilyUnavailable
	}
	return a, nil
}

func (l *limiter) RecordSend(ctx context.Context, phoneNumber, deviceID, ip, purpose string) error {
	if !l.cfg.Enabled {
		return nil
	}
	if !phone.ValidateIranianMobile(phoneNumber) {
		return ErrInvalidPhone
	}
	return l.recordSend(ctx, phoneNumber, deviceID, ip)
}

func (l *limiter) recordSend(ctx context.Context, phoneNumber, deviceID, ip string) error {
	// Redis primary: a nil error means recorded, ErrOverCap means the send was
	// refused by a cap (and rolled back); anything else is a store failure and
	// falls back to Postgres. ErrOverCap must NOT fall back.
	if l.redis != nil {
		switch err := l.redis.RecordSend(ctx, phoneNumber, deviceID, ip); err {
		case nil:
			return nil
		case ErrOverCap:
			return ErrOverCap
		}
	}
	if l.pg != nil {
		switch err := l.pg.RecordSend(ctx, phoneNumber, deviceID, ip); err {
		case nil:
			return nil
		case ErrOverCap:
			return ErrOverCap
		}
		return ErrTemporarilyUnavailable
	}
	return ErrTemporarilyUnavailable
}

func (l *limiter) RecordVerifyFailure(ctx context.Context, phoneNumber string) error {
	if !l.cfg.Enabled {
		return nil
	}
	if !phone.ValidateIranianMobile(phoneNumber) {
		return ErrInvalidPhone
	}
	if l.redis != nil {
		if err := l.redis.RecordVerifyFailure(ctx, phoneNumber); err == nil {
			return nil
		}
	}
	if l.pg != nil {
		if err := l.pg.RecordVerifyFailure(ctx, phoneNumber); err == nil {
			return nil
		}
		return ErrTemporarilyUnavailable
	}
	return ErrTemporarilyUnavailable
}

func (l *limiter) CheckVerifyAllowed(ctx context.Context, phoneNumber string) (Allowed, error) {
	if !l.cfg.Enabled {
		return Allowed{Allowed: true}, nil
	}
	if !phone.ValidateIranianMobile(phoneNumber) {
		return Allowed{Allowed: false, Reason: "invalid phone"}, ErrInvalidPhone
	}
	a, err := l.decision(ctx, func() (Allowed, error) {
		if l.redis != nil {
			return l.redis.CheckVerifyAllowed(ctx, phoneNumber)
		}
		return Allowed{Allowed: false}, ErrTemporarilyUnavailable
	}, func() (Allowed, error) {
		if l.pg != nil {
			return l.pg.CheckVerifyAllowed(ctx, phoneNumber)
		}
		return Allowed{Allowed: false}, ErrTemporarilyUnavailable
	})
	if err != nil {
		return Allowed{Allowed: false}, err
	}
	return a, nil
}

// decision runs the primary store and, only when it returns an error (store
// unavailable), falls back to the secondary. A denial from the primary is
// honored as-is (never fails open). If both stores error, the secondary's
// error is returned.
func (l *limiter) decision(ctx context.Context, primary, secondary func() (Allowed, error)) (Allowed, error) {
	a, err := primary()
	if err == nil {
		return a, nil
	}
	a2, err2 := secondary()
	if err2 == nil {
		return a2, nil
	}
	return Allowed{Allowed: false}, err2
}

// escalationDuration returns the lockout duration for the given breach count
// (1-based): escalation[min(breachCount-1, len-1)]. If the escalation list is
// empty the last entry (or zero) is used.
func (cfg LimiterConfig) escalationDuration(breachCount int) time.Duration {
	if len(cfg.LockoutEscalation) == 0 {
		return 0
	}
	idx := breachCount - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cfg.LockoutEscalation) {
		idx = len(cfg.LockoutEscalation) - 1
	}
	return cfg.LockoutEscalation[idx]
}

// compile-time check that the config fields are wired.
var _ Limiter = (*limiter)(nil)
