package otp

import (
	"context"
	"errors"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var codeRegex = regexp.MustCompile(`^\d{6}$`)

const (
	otpDSNEnv  = "OTP_TEST_DSN"
	testPepper = "pepper-pepper-pepper-pepper-pepper-pepper-pe" // 33 bytes
)

// integrationDSN returns the test Postgres DSN, skipping when unset. DB-backed
// OTP tests cannot run in CI: internal/testutil is stubbed behind the
// `integration` build tag and requires testcontainers-go (not a dependency),
// and migrations must not be run against production. Set OTP_TEST_DSN to a
// throwaway Postgres (e.g. a local docker container) to run them.
func integrationDSN(t *testing.T) (string, bool) {
	t.Helper()
	dsn := os.Getenv(otpDSNEnv)
	if dsn == "" {
		t.Skipf("set %s to run DB-backed OTP integration tests", otpDSNEnv)
	}
	return dsn, true
}

func newIntegrationPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err, "connect to OTP_TEST_DSN")
	t.Cleanup(pool.Close)
	return pool
}

func ensureOTPSchema(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		CREATE EXTENSION IF NOT EXISTS pgcrypto;
		CREATE TABLE IF NOT EXISTS otp_requests (
		    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		    phone VARCHAR NOT NULL,
		    purpose VARCHAR NOT NULL DEFAULT 'login',
		    code_hmac TEXT NOT NULL,
		    expires_at TIMESTAMPTZ NOT NULL,
		    attempts INT NOT NULL DEFAULT 0,
		    max_attempts INT NOT NULL DEFAULT 5,
		    consumed_at TIMESTAMPTZ,
		    invalidated_at TIMESTAMPTZ,
		    device_id VARCHAR,
		    ip VARCHAR,
		    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		    send_state VARCHAR NOT NULL DEFAULT 'queued'
		);
		CREATE TABLE IF NOT EXISTS sms_deliveries (
		    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		    otp_request_id UUID NOT NULL REFERENCES otp_requests(id) ON DELETE CASCADE,
		    provider VARCHAR NOT NULL,
		    provider_message_id VARCHAR,
		    state VARCHAR NOT NULL CHECK (state IN ('queued','sent','failed','unknown')),
		    error_code VARCHAR,
		    attempt_no INT NOT NULL DEFAULT 1,
		    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`)
	require.NoError(t, err)
}

func truncateOTPTables(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(ctx, "TRUNCATE otp_requests, sms_deliveries")
	require.NoError(t, err)
}

func newIntegrationService(t *testing.T, pool *pgxpool.Pool, codeTTL time.Duration, resendMinInterval time.Duration, maxAttempts int) *Service {
	t.Helper()
	return NewService(pool, testPepper, codeTTL, resendMinInterval, maxAttempts)
}

// -------- pure logic tests (no DB) --------

func TestGenerateCode(t *testing.T) {
	for i := 0; i < 1000; i++ {
		code, err := generateCode()
		require.NoError(t, err)
		assert.True(t, codeRegex.MatchString(code), "code %q must match ^\\d{6}$", code)
	}
}

func TestComputeCodeHMAC_BindsAllInputs(t *testing.T) {
	base := ComputeCodeHMAC("123456", "+989123456789", "req-1", "login", testPepper)
	assert.Equal(t, base, ComputeCodeHMAC("123456", "+989123456789", "req-1", "login", testPepper), "HMAC must be deterministic")
	assert.NotEqual(t, base, ComputeCodeHMAC("654321", "+989123456789", "req-1", "login", testPepper), "code-bound")
	assert.NotEqual(t, base, ComputeCodeHMAC("123456", "+989123456790", "req-1", "login", testPepper), "phone-bound")
	assert.NotEqual(t, base, ComputeCodeHMAC("123456", "+989123456789", "req-2", "login", testPepper), "requestID-bound")
	assert.NotEqual(t, base, ComputeCodeHMAC("123456", "+989123456789", "req-1", "reset", testPepper), "purpose-bound")
	assert.NotEqual(t, base, ComputeCodeHMAC("123456", "+989123456789", "req-1", "login", "other-pepper-pepper-pepper-pepper-pe"), "pepper-bound")
}

func TestCompareCodeHMAC(t *testing.T) {
	mac := ComputeCodeHMAC("123456", "+989123456789", "req-1", "login", testPepper)
	assert.True(t, CompareCodeHMAC(mac, mac), "equal MACs must compare equal")
	assert.False(t, CompareCodeHMAC(mac, ComputeCodeHMAC("654321", "+989123456789", "req-1", "login", testPepper)), "different MACs must not compare equal")
}

// -------- DB-backed integration tests (gated) --------

func TestService_IssueVerifyFlows(t *testing.T) {
	dsn, ok := integrationDSN(t)
	if !ok {
		return
	}
	pool := newIntegrationPool(t, dsn)
	ctx := context.Background()
	ensureOTPSchema(t, ctx, pool)
	t.Cleanup(func() { truncateOTPTables(t, ctx, pool) })

	phone := "+989123456789"

	t.Run("issue returns requestID and 6-digit plaintext code; verify succeeds", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 5)
		requestID, code, err := svc.Issue(ctx, phone, "login", "dev-1", "10.0.0.1")
		require.NoError(t, err)
		assert.NotEmpty(t, requestID)
		assert.True(t, codeRegex.MatchString(code), "issued code %q must match ^\\d{6}$", code)

		verified, err := svc.Verify(ctx, requestID, code)
		assert.NoError(t, err)
		assert.True(t, verified)
	})

	t.Run("wrong code verified=false no error attempt incremented", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 5)
		requestID, code, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)

		verified, err := svc.Verify(ctx, requestID, "000000")
		assert.NoError(t, err)
		assert.False(t, verified)
		assert.NotEqual(t, code, "000000")

		req, err := svc.repo.FindByID(ctx, nil, requestID)
		require.NoError(t, err)
		assert.Equal(t, 1, req.Attempts, "one attempt must be consumed")

		// the correct code still works while attempts remain
		verified, err = svc.Verify(ctx, requestID, code)
		assert.NoError(t, err)
		assert.True(t, verified)
	})

	t.Run("TTL=0 expires immediately returns ErrOTPExpired", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 0, time.Minute, 5)
		requestID, code, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)

		verified, err := svc.Verify(ctx, requestID, code)
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPExpired)
	})

	t.Run("consumed code second verify returns ErrOTPConsumed", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 5)
		requestID, code, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)

		verified, err := svc.Verify(ctx, requestID, code)
		assert.NoError(t, err)
		assert.True(t, verified, "first verify of correct code must succeed")

		verified, err = svc.Verify(ctx, requestID, code)
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPConsumed, "second verify of consumed code must fail")
	})

	t.Run("resend invalidates old code new code works", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 5)
		requestID1, code1, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)

		requestID2, code2, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)
		assert.NotEqual(t, requestID1, requestID2, "resend must create a new request")

		_, err = svc.Verify(ctx, requestID1, code1)
		assert.ErrorIs(t, err, ErrOTPInvalidated, "old code must be invalidated by resend")

		verified, err := svc.Verify(ctx, requestID2, code2)
		assert.NoError(t, err)
		assert.True(t, verified, "new code must verify")
	})

	t.Run("attempts exhausted returns ErrOTPMaxAttempts then ErrOTPInvalidated", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 2)
		requestID, code, err := svc.Issue(ctx, phone, "login", "", "")
		require.NoError(t, err)

		// first wrong code: attempt counted, attempts remain (max_attempts=2)
		verified, err := svc.Verify(ctx, requestID, "000000")
		assert.NoError(t, err)
		assert.False(t, verified)

		// second wrong code exhausts attempts -> ErrOTPMaxAttempts, request invalidated
		verified, err = svc.Verify(ctx, requestID, "000000")
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPMaxAttempts)

		// any further verify (wrong or correct) -> ErrOTPInvalidated
		verified, err = svc.Verify(ctx, requestID, "000000")
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPInvalidated)

		verified, err = svc.Verify(ctx, requestID, code)
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPInvalidated)
	})

	t.Run("unknown request returns ErrOTPNotFound", func(t *testing.T) {
		svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 5)
		verified, err := svc.Verify(ctx, "00000000-0000-0000-0000-000000000000", "123456")
		assert.False(t, verified)
		assert.ErrorIs(t, err, ErrOTPNotFound)
	})
}

func TestService_Verify_SameCodeConcurrency(t *testing.T) {
	dsn, ok := integrationDSN(t)
	if !ok {
		return
	}
	pool := newIntegrationPool(t, dsn)
	ctx := context.Background()
	ensureOTPSchema(t, ctx, pool)
	t.Cleanup(func() { truncateOTPTables(t, ctx, pool) })

	// maxAttempts high enough that all 50 guarded increments succeed; the DB's
	// atomic consume decides the single winner.
	svc := newIntegrationService(t, pool, 5*time.Minute, time.Minute, 100)
	requestID, code, err := svc.Issue(ctx, phoneValue, "login", "", "")
	require.NoError(t, err)

	const workers = 50
	var (
		mu        sync.Mutex
		successes int
		consumed  int
		others    int
	)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			verified, err := svc.Verify(ctx, requestID, code)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case verified && err == nil:
				successes++
			case errors.Is(err, ErrOTPConsumed):
				consumed++
			default:
				others++
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, 1, successes, "exactly one goroutine must consume the code")
	assert.Equal(t, workers-1, consumed, "all other goroutines must get ErrOTPConsumed")
	assert.Equal(t, 0, others, "no other outcomes allowed")
}

var phoneValue = "+989123456789"
