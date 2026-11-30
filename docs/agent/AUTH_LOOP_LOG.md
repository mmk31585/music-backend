# T-02 Plan (Phone column, status enum, phone normalizer) — BUILDER

Orientation: GREEN on main. `git status` clean except pre-existing root AGENTS.md / backend AGENTS.md modifications (T-01, left untouched) and untracked AUTH_LOOP.md / AUTH_LOOP_LOG.md. `make test` EXIT=0 (all packages ok), `go vet ./...` EXIT=0.

## Files to touch (T-02)

1. `migrations/000067_add_phone_status_to_users.sql` (new additive migration)
   - `ALTER TABLE users ADD COLUMN phone VARCHAR(32)`, `ADD COLUMN phone_verified_at TIMESTAMPTZ`, `ADD COLUMN status VARCHAR(20) NOT NULL DEFAULT 'active'`, `CREATE UNIQUE INDEX` on phone (partial where not null), `CHECK` constraint on status in ('active','suspended','banned','pending').
2. `internal/modules/auth/model.go` — add `Phone *string`, `PhoneVerifiedAt *time.Time`, `Status string` to `User`; add `UserStatus` consts (active/suspended/banned/pending).
3. `internal/common/phone/phone.go` (new normalizer package) — `Normalize(input string) (string, error)`, `ValidateIranianMobile`, constants for Iranian mobile (09/98/+98/0098 prefixes, 11 digits), Persian/Arabic digit normalization.
4. `internal/common/phone/phone_test.go` — table-driven ≥40 cases (Iranian formats, invalid, empty, non-numeric, too short/long, Persian digits, +98, 0098, leading 0) + fuzz test.
5. `internal/modules/auth/repository.go` — `FindByPhone(ctx, phone)`, `CreateWithPhone(ctx, user)`, `SetStatus(ctx, id, status)`; extend `scanUser`/select columns.
6. `internal/modules/auth/repository_test.go` — extend with tests for the three new methods (mock sqlmock or real DB per existing patterns).
7. `docs/agent/REGRESSION.md` — register new test command `make test-auth-phone-regression` (or extend Makefile target).

## Estimated changed lines

~560 lines total (> ~200). Splitting into slices:

- Slice 1: migration + model.go (~60 lines)
- Slice 2: phone package + phone_test.go (~370 lines)
- Slice 3: repository methods + repository_test.go (~120 lines)
- Slice 4: REGRESSION.md (+Makefile target if needed) (~10 lines)

Doing only Slice 1 now, awaiting go-ahead per AUTH_LOOP (one task at a time).

## Slice 1 (this session) — migration + model only

- `migrations/000067_add_phone_status_to_users.sql` — additive up/down per T-02 spec.
- `internal/modules/auth/model.go` — User.Phone *string, PhoneVerifiedAt *time.Time, Status string; UserStatus consts (Active/Suspended/Disabled/Deleted). No repository/handler/query changes (slice 3).

Gates pending: gofmt, go vet, go build, make test.

## Slice 1 gates (2026-11-30)

- gofmt: my changed files clean (pre-existing unformatted files untouched, out of scope).
- go vet ./...: EXIT=0.
- go build ./...: EXIT=0.
- make test (go test ./... -race -count=1): EXIT=0, all packages ok. Regression: auth package unchanged, green.

Slice 1 complete. Awaiting go-ahead for slice 2 (phone normalizer).

## Slice 2 (phone normalizer) — complete

- `internal/common/phone/phone.go` (new): Normalize, ValidateIranianMobile, digit normalization (Persian/Arabic -> ASCII), prefix stripping (09/9/989/+989/0098 -> +989), allowlist of Iranian mobile prefixes (90/91/92/93/99 default, +98 only), masked form, typed errors (ErrEmpty/ErrInvalidPhone/ErrUnsupportedCountry).
- `internal/common/phone/phone_test.go` (new): table-driven 40 cases (valid Iranian forms incl. Persian/Arabic digits, spaces/dashes/parens/ZWNJ/LRM; invalid empty/letters/wrong-length/landline/non-98-country/non-mobile-prefix), idempotence for every valid case, FuzzNormalize with 22-seed corpus.
- No changes to repository/handlers/migration; login behavior unchanged; docs/swagger.json unchanged.

## Slice 2 gates (2026-11-30)

- gofmt: changed files clean (pre-existing unformatted files untouched).
- go vet ./...: EXIT=0.
- go build ./...: EXIT=0.
- go test ./internal/common/phone/ -race -count=1: EXIT=0 (incl. FuzzNormalize).
- make test (go test ./... -race -count=1): EXIT=0, all packages ok.
- Contract: docs/swagger.json unchanged.
- Idempotence verified for every valid case. Fuzz corpus size: 22 seeds.

Next: slice 3 (repository methods FindByPhone/CreateWithPhone/SetStatus).

## T-03 Plan (OTP core) — BUILDER

Orientation: GREEN on main. `git status` clean (only pre-existing submodule untracked content). `make test` EXIT=0 (all packages ok), `go vet ./...` EXIT=0, `make test-auth-regression` EXIT=0.

## Files to touch (T-03)

1. `migrations/000068_create_otp_tables.sql` (new additive migration)
   - `otp_requests` table: id PK, phone VARCHAR(32) NOT NULL, purpose VARCHAR(16) NOT NULL CHECK ('register','login','reset'), code_hash TEXT NOT NULL (HMAC of code+pepper), attempts INT NOT NULL DEFAULT 0, max_attempts INT NOT NULL DEFAULT 5, expires_at TIMESTAMPTZ NOT NULL, verified_at TIMESTAMPTZ, created_at TIMESTAMPTZ NOT NULL DEFAULT now(); indexes on phone+purpose, expires_at.
   - `sms_deliveries` table: id PK, otp_request_id UUID FK ON DELETE CASCADE, phone VARCHAR(32) NOT NULL, provider VARCHAR(32) NOT NULL, status VARCHAR(16) NOT NULL CHECK ('queued','sent','delivered','failed','undelivered'), message_id TEXT, error_code TEXT, error_message TEXT, created_at TIMESTAMPTZ NOT NULL DEFAULT now(); index on otp_request_id.
2. `internal/config/auth.go` — add `OTPPepper string` (validated ≥32 bytes at startup; empty → panic unless dev mode), `OTPCodeTTL time.Duration`, `OTPResendMinInterval time.Duration`, `OTPMaxAttempts int`, `OTPRequestCapPerHour int`.
3. `internal/modules/auth/otp/service.go` (new package `otp`) — `Issue(ctx, phone, purpose) (requestID, error)`, `Verify(ctx, requestID, code) error`, HMAC(code+pepper) using crypto/hmac + sha256, pepper from config; rate limiting via otp_requests row (atomic increment+comparison), resend interval check, max-attempts lockout, TTL expiry.
4. `internal/modules/auth/otp/repository.go` (new package `otp`) — atomic SQL: INSERT ... ON CONFLICT for request creation, `UPDATE otp_requests SET attempts = attempts + 1 WHERE id = $1 AND attempts < max_attempts AND ...` guarded, verified_at set atomically; sms_deliveries INSERT.
5. `internal/modules/auth/otp/otp_test.go` (new) — table-driven ≥ cases: valid verify, wrong code, expired, max-attempts lockout, resend interval enforcement, HMAC mismatch, missing pepper error; ≥50-goroutine race test on concurrent Issue/Verify of same phone.
6. `internal/modules/auth/model.go` — AuthUser change (remove Email/EmailVerified/DisplayName; keep ID/Phone/Username/AvatarURL/Role). FLAG: frontend contract change (/auth/me, register, login). SLICE 3 only; do NOT touch unless human approves.

## Contract-change flag (AUTH_LOOP §5d)

Changing `AuthUser` (model.go:49-55) alters `/auth/me`, register, and login response shapes — an existing response shape changed → STOP for that part. FLAGGED as decision point: BLOCKED-for-that-part unless human confirms the frontend contract change is approved. Everything else (migration, OTP tables, HMAC storage, issue/verify logic, tests) proceeds WITHOUT touching AuthUser.

## Estimated changed lines

~450–550 lines total (> ~200). Splitting into slices:

- Slice 1: migration + config + otp service/repository (~300 lines, NO AuthUser change)
- Slice 2: otp_test.go (~150–200 lines)
- Slice 3: model.go AuthUser change ONLY if human approves contract change (~10 lines)

Doing Slice 1 now; tests in Slice 2; awaiting human approval for Slice 3.

## Gates pending

- gofmt, go vet ./..., go build ./..., make test (race).
- Contract: docs/swagger.json unchanged in Slice 1 & 2 (no AuthUser change → no response shape change).

## T-03 Slice 1 (OTP core) — complete (2026-11-30)

- `migrations/000068_create_otp_tables.sql` — additive up/down per spec (otp_requests, sms_deliveries, 4 indexes).
- `internal/config/auth.go` — OTPPepper (≥32 bytes, panics at startup if missing/short), OTPCodeTTL (120s), OTPResendMinInterval (60s), OTPMaxAttempts (5), OTPRequestCapPerWindow (5), OTPRequestCapWindow (15m).
- `internal/modules/auth/otp/` — new package: errors.go (7 typed errors), hmac.go (HMAC-SHA256 code||phone||requestID||purpose, constant-time compare), repository.go (parameterized SQL: Create/InvalidateOlder/FindByID/IncrementAttemptsGuarded/Consume/Invalidate/FindActive/CleanupExpired), service.go (Issue: 6-digit uniform code via crypto/rand rejection sampling, single tx invalidate+insert; Verify: guarded atomic increment + atomic consume RETURNING phone, max-attempts invalidation, DB now()).
- `internal/config/config_test.go` — added AUTH_OTP_PEPPER to TestLoad_PopulatesFeatures setup (new required startup field).
- No AuthUser change; no handler/route changes; docs/swagger.json unchanged.

Gates: gofmt clean, go vet ./... EXIT=0, go build ./... EXIT=0, make test (race) EXIT=0 all packages.

Tests = slice 2 (otp_test.go). AuthUser change = blocked pending human contract approval.

## T-03 Slice 2 (OTP core tests) — BUILDER (this session)

- `internal/modules/auth/otp/otp_test.go` (new) — table-driven + race tests.
- Unit tests (always run, no DB): TestGenerateCode (`^\d{6}$`, 1000 samples), TestComputeCodeHMAC_BindsInputs (code/phone/requestID/purpose/pepper binding), TestCompareCodeHMAC.
- DB-backed integration tests (gated on env `OTP_TEST_DSN`, `t.Skip` otherwise): TestService_IssueVerifyFlows (issue+verify happy, wrong-code attempt increment, TTL=0 ErrOTPExpired, consumed ErrOTPConsumed, resend invalidation ErrOTPInvalidated, max-attempts ErrOTPMaxAttempts+invalidated, not-found) and TestService_Verify_SameCodeConcurrency (50 goroutines, maxAttempts=100 → exactly 1 verified=true, 49 ErrOTPConsumed).
- Real-DB race test requires a throwaway Postgres (docker) because `internal/testutil` is stubbed behind the `integration` tag and testcontainers-go is not a dependency; production migrations are off-limits. Committed test skips without DSN so `make test` stays green.
- Test 12 (missing pepper panics) is covered by `internal/config/auth_config_test.go` (TestLoadAuthConfig_OTP{PepperMissing,PepperTooShort}Panics); no otp-package change needed.
- No production code touched (slice 1 untouched); docs/swagger.json unchanged.

Files to touch: only `internal/modules/auth/otp/otp_test.go`.

Gates: gofmt, go vet ./..., go build ./..., go test ./internal/modules/auth/otp/ -race -count=1, make test (full), docs/swagger.json unchanged.
