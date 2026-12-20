package otp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// codeDigits is the length of the numeric OTP code.
	codeDigits = 6
	// codeMax is the exclusive upper bound for the code (10^codeDigits).
	codeMax = 1000000
	// randLimit is the largest multiple of codeMax not exceeding 2^32, used for
	// rejection sampling so the code is uniform with no modulo bias.
	randLimit = 4294000000
)

// Service performs OTP issue and verify operations.
type Service struct {
	db                *pgxpool.Pool
	repo              *Repository
	pepper            string
	codeTTL           time.Duration
	resendMinInterval time.Duration
	maxAttempts       int
}

// NewService constructs an OTP service. maxAttempts defaults to the configured
// OTPMaxAttempts; codeTTL defaults to OTPCodeTTL; resendMinInterval defaults
// to OTPResendMinInterval.
func NewService(db *pgxpool.Pool, pepper string, codeTTL time.Duration, resendMinInterval time.Duration, maxAttempts int) *Service {
	return &Service{
		db:                db,
		repo:              NewRepository(db),
		pepper:            pepper,
		codeTTL:           codeTTL,
		resendMinInterval: resendMinInterval,
		maxAttempts:       maxAttempts,
	}
}

// CodeTTL returns the OTP code time-to-live.
func (s *Service) CodeTTL() time.Duration { return s.codeTTL }

// ResendMinInterval returns the minimum interval between OTP resends.
func (s *Service) ResendMinInterval() time.Duration { return s.resendMinInterval }

// FindRequest returns the OTP request by ID (read-only).
func (s *Service) FindRequest(ctx context.Context, requestID string) (*OTPRequest, error) {
	return s.repo.FindByID(ctx, nil, requestID)
}

// FindRequestsByPhone returns recent OTP requests for a phone number.
func (s *Service) FindRequestsByPhone(ctx context.Context, phone string) ([]*OTPRequest, error) {
	return s.repo.FindByPhone(ctx, nil, phone)
}

// Issue creates a new OTP request for (phone, purpose), returns the request ID
// and the plaintext code exactly once (the caller is responsible for SMS
// delivery). All previous active requests for (phone, purpose) are invalidated
// in the same transaction.
//
// The plaintext code MUST NOT be logged or persisted; only its HMAC is stored.
func (s *Service) Issue(ctx context.Context, phone, purpose, deviceID, ip string) (requestID, codePlain string, err error) {
	codePlain, err = generateCode()
	if err != nil {
		return "", "", err
	}

	requestID = uuid.New().String()
	codeHMAC := ComputeCodeHMAC(codePlain, phone, requestID, purpose, s.pepper)

	var deviceIDPtr, ipPtr *string
	if deviceID != "" {
		deviceIDPtr = &deviceID
	}
	if ip != "" {
		ipPtr = &ip
	}

	var insertedID string
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Invalidate all prior active requests for (phone, purpose) so only the
	// newest request remains verifiable.
	repo := s.repo.WithTx(tx)
	if _, err = repo.InvalidateOlder(ctx, nil, phone, purpose, ""); err != nil {
		return "", "", err
	}

	insertedID, err = repo.Create(ctx, nil, requestID, phone, purpose, codeHMAC, int64(s.codeTTL.Seconds()), s.maxAttempts, deviceIDPtr, ipPtr)
	if err != nil {
		return "", "", err
	}

	if err = tx.Commit(ctx); err != nil {
		return "", "", err
	}

	return insertedID, codePlain, nil
}

// Verify validates the code for the request. Exactly one concurrent caller can
// consume a given request (atomic UPDATE ... RETURNING phone). Returns
// verified=true only for the winning caller with a matching code.
//
// Typed errors: ErrOTPExpired, ErrOTPConsumed, ErrOTPInvalidated,
// ErrOTPMaxAttempts, ErrOTPNotFound. A wrong code returns verified=false with
// no error and consumes one attempt; when attempts reach max the request is
// invalidated.
func (s *Service) Verify(ctx context.Context, requestID, code string) (verified bool, err error) {
	return s.verifyTx(ctx, requestID, code)
}

func (s *Service) verifyTx(ctx context.Context, requestID, code string) (verified bool, err error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	repo := s.repo.WithTx(tx)

	// Step 1: single guarded atomic increment. Only proceeds when the request
	// is unconsumed, uninvalidated, unexpired and below max_attempts. Uses DB
	// NOW() for the expiry check.
	req, err := repo.IncrementAttemptsGuarded(ctx, tx, requestID)
	switch {
	case err == nil:
		// Attempt counted; fall through to code comparison.
	case errors.Is(err, pgx.ErrNoRows):
		return false, s.classifyNotIncremented(ctx, tx, requestID)
	default:
		return false, err
	}

	// Step 2: compare HMAC in constant time. Plaintext code never stored.
	expected := ComputeCodeHMAC(code, req.Phone, requestID, req.Purpose, s.pepper)
	if !CompareCodeHMAC(expected, req.CodeHMAC) {
		// Wrong code: attempt already counted. Persist the increment. When
		// attempts reach max, invalidate the request and report exhaustion.
		if req.Attempts >= req.MaxAttempts {
			if _, ierr := repo.Invalidate(ctx, tx, requestID); ierr != nil {
				return false, ierr
			}
			if err = tx.Commit(ctx); err != nil {
				return false, err
			}
			return false, ErrOTPMaxAttempts
		}
		if err = tx.Commit(ctx); err != nil {
			return false, err
		}
		return false, nil // verified=false, wrong code (attempt counted, attempts remain)
	}

	// Step 3: consume — exactly one concurrent winner.
	if _, err := repo.Consume(ctx, tx, requestID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Lost the consume race or already consumed/expired.
			return false, ErrOTPConsumed
		}
		return false, err
	}

	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// classifyNotIncremented determines why the guarded increment affected zero rows.
func (s *Service) classifyNotIncremented(ctx context.Context, tx pgx.Tx, requestID string) error {
	repo := s.repo.WithTx(tx)
	req, err := repo.FindByID(ctx, tx, requestID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOTPNotFound
		}
		return err
	}
	if req.InvalidatedAt != nil {
		return ErrOTPInvalidated
	}
	if req.ConsumedAt != nil {
		return ErrOTPConsumed
	}
	if req.Attempts >= req.MaxAttempts {
		return ErrOTPMaxAttempts
	}
	// Remaining guard that can fail is expires_at > NOW() (DB clock).
	return ErrOTPExpired
}

// generateCode returns a uniformly distributed zero-padded 6-digit code using
// rejection sampling to avoid modulo bias.
func generateCode() (string, error) {
	var b [4]byte
	v := uint32(0)
	for {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		v = binary.BigEndian.Uint32(b[:])
		if v < randLimit {
			break
		}
	}
	return fmt.Sprintf("%06d", v%codeMax), nil
}

// WithTx returns a repository bound to tx for compile-time clarity.
func (r *Repository) WithTx(tx pgx.Tx) *Repository {
	return &Repository{db: tx}
}
