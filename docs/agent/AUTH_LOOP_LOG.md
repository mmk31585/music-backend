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

## T-02 Commit session (2026-11-30) — BUILDER/COMMITTER

Scope committed (this session): only the three T-02 files — migration + phone normalizer + tests.
- `migrations/000067_add_phone_status_to_users.sql` — additive: users.phone VARCHAR(32), phone_verified_at TIMESTAMPTZ, status VARCHAR(20) NOT NULL DEFAULT 'active' CHECK (active|suspended|disabled|deleted), backfill from is_active, partial unique index on phone, index on status. Down drops indexes/columns.
- `internal/common/phone/phone.go` — Normalize/ValidateIranianMobile, Persian/Arabic digit normalization, +98/98/0098/09 national forms, prefix allowlist (90/91/92/93/99), masked form, typed errors (ErrEmpty/ErrInvalidPhone/ErrUnsupportedCountry), idempotent E.164 output.
- `internal/common/phone/phone_test.go` — 40-case table-driven (valid Iranian forms incl. Persian/Arabic digits, separators, ZWNJ/LRM; invalid empty/letters/length/landline/non-98/non-mobile-prefix), idempotence per valid case, FuzzNormalize 22-seed corpus.

NOT committed (pre-existing unrelated working-tree changes, left untouched): internal/app/routes.go, internal/config/auth_config_test.go, internal/modules/auth/{model,service,handler_test,legacy_auth_test,service_test}.go, internal/modules/player/{handler,repository,routes,service}.go.

AuthUser/repository changes from AUTH_LOOP_LOG.md slices are NOT part of this commit (user-scoped to the three files above); docs/swagger.json unchanged; no production migration run.

## T-04 Plan (SMS provider abstraction + Kavenegar adapter + fake provider) — BUILDER

Orientation: GREEN on main per prior verification (T-03 committed 2026-11-30). `git status` clean except pre-existing uncommitted T-01/T-02/T-03 working-tree changes (left untouched). `go vet ./...` EXIT=0. `make test` green per STATE.md (2026-11-30).

## Files to touch (T-04)

1. `internal/platform/sms/sms.go` (new) — `Provider` interface (`Send(ctx, req) (*SendResult, error)`), `SendResult{MessageID, Status}`, `VerifyRequest{Phone, Code, Purpose}`, typed error classification: transient/permanent/unknown (wrapped `*errors.AppError` or sentinel errors).
2. `internal/platform/sms/fake/fake.go` (new) — in-memory provider; records every send; `LastCode(phone)` test-only accessor for dev-mode OTP retrieval; NOT an HTTP endpoint.
3. `internal/config/auth.go` — add `SMSProvider`, `KavenegarAPIKey`, `KavenegarTemplate`, `KavenegarSender`; validate KAVENEGAR_* at startup when `AUTH_PHONE_OTP_ENABLED=true` (panic otherwise); default provider `fake`.
4. `internal/platform/sms/kavenegar/kavenegar.go` (new) — adapter: template-based verify API (`KAVENEGAR_TEMPLATE` with code token), `http.Client{Timeout: 5s}`, max 1 retry on Transient with jitter, circuit breaker via `internal/platform/circuitbreaker` (open-after-N, half-open probe), env config read in constructor.
5. `internal/platform/sms/kavenegar/kavenegar_test.go` (new) — httptest server: 200 ok, provider error codes, 5xx, timeout, malformed JSON, slow response, breaker open/half-open, zap observer (no secrets in logs).
6. `internal/platform/sms/fake/fake_test.go` (new) — record capture, LastCode accessor.
7. `internal/config/auth_config_test.go` — SMS config validation tests.
8. `docs/agent/REGRESSION.md` — register T-04 test command.

## Estimated changed lines

~400-500 lines (> ~200). Splitting into slices:

- Slice 1: interface + fake + config (~180 lines)
- Slice 2: Kavenegar adapter (~160 lines)
- Slice 3: tests (~120-160 lines)

Doing only Slice 1 now, awaiting go-ahead per AUTH_LOOP.

## T-04 Slice 1 (SMS interface + fake provider + config) — complete (2026-11-30)

Files:
1. `internal/platform/sms/sms.go` (new) — `Provider` interface (`SendOTP`), `SendResult{ProviderMessageID, State}`, `VerifyRequest` input struct, `SendState` consts (queued/sent/failed/unknown), typed errors `ErrTransient`/`ErrPermanent`/`ErrUnknown` wrapping underlying errors with `IsTransient`/`IsPermanent`/`IsUnknown` predicates + `errors.Is`/`errors.As` unwrapping.
2. `internal/platform/sms/fake/fake.go` (new) — `Fake` with mutex-guarded in-memory `[]FakeMessage`; `SendOTP` appends and returns Sent + fake message ID; optional `SetFail` (returns ErrPermanent, records nothing); `LastCode(phone)` test-only accessor (last send wins, ok=false when absent); `Messages()` returns a defensive copy; `Clear()` for test isolation.
3. `internal/config/auth.go` — added `SMSProvider` (default "fake", env SMS_PROVIDER), `KavenegarAPIKey`, `KavenegarTemplate`, `KavenegarSender`. Startup validation: invalid provider panics; when `AUTH_PHONE_OTP_ENABLED=true` && `SMS_PROVIDER=kavenegar`, all three KAVENEGAR_* fields required or panic. No-op (no panic) when phone OTP is off.

Tests:
- `internal/platform/sms/sms_test.go` — SendState constants, SendResult, error classification (transient/permanent/unknown), unwrap chain, nil/non-sms error handling, nested wrapping.
- `internal/platform/sms/fake/fake_test.go` — SendOTP records message, LastCode per phone + last-wins + miss, Messages() copy isolation, Clear + reuse, SetFail permanent error, 200-goroutine concurrent SendOTP (-race).
- `internal/config/auth_config_test.go` — SMSProvider defaults to fake, explicit fake/kavenegar accepted, invalid provider panics, kavenegar missing key/template/sender each panic when phone OTP enabled, kavenegar allowed without keys when phone OTP off.

Gates: gofmt clean; go vet ./... EXIT=0; go build ./... EXIT=0; go test ./internal/platform/sms/... ./internal/config/ -race -count=1 EXIT=0; make test EXIT=0 (31 packages ok); docs/swagger.json not touched by this slice (pre-existing working-tree modification only).

No HTTP wiring, no handlers touched, no migrations (slice 1 is config+interface only). Next: slice 2 (Kavenegar adapter).

# T-05 Plan (OTP abuse/cost protection limiter) — BUILDER — 2026-12-01 (slice 2 in progress)

Orientation: T-02/T-03/T-04 committed; tree green (make test/go vet/go build EXIT=0). T-05 gates OTP Issue before the SMS provider call: per-phone cooldown/cap, lockout escalation, per-device, per-IP (CGNAT-lenient + distinct-phones cap), global max/hour+day, verify-fail lock, TRUSTED_PROXIES, limiter enabled flag default OFF.

Files to touch: internal/config/auth.go; migrations/000069_create_otp_limiter_state.sql; internal/platform/sms/limiter/limiter.go (+redis.go, postgres.go); internal/platform/sms/limiter/limiter_test.go; internal/app/container.go; internal/modules/auth/otp/service.go.

Slices (>200 lines total → split; doing Slice 1 first, awaiting go-ahead):
- Slice 1 (~200 lines): config fields in internal/config/auth.go + migration 000069.
- Slice 2 (~250 lines): limiter package — interface (CheckSend/RecordSend/RecordVerifyFailure/RetryAfter), Redis INCR+EXPIRE impl, Postgres fallback, IP extraction honoring TRUSTED_PROXIES, phone allowlist via internal/common/phone.
- Slice 3 (~200 lines): limiter tests — each limit boundary, fake-clock window expiry, Redis-down fallback, spoofed XFF ignored, two phones same IP, same phone two IPs, global cap trip+recover, 100-parallel concurrency.
- Slice 4 (~150 lines): wire limiter into otp.Service.Issue, register config in container.go, REGRESSION.md + STATE.md entries.

Estimated total: ~800 lines. No implementation yet — awaiting go-ahead.

## T-05 Status (2026-12-01) — COMPLETE, committed as 9c12326 (slice 1: config + migration) + ab2c908 (slice 2: limiter package + tests).

## T-06 Plan (HTTP flow: OTP request/verify/resend) — BUILDER

Orientation: GREEN on main. T-02/T-03/T-04/T-05 committed. `make test` EXIT=0 (all packages ok), `go vet ./...` EXIT=0, `go build ./...` EXIT=0.

## Files to touch (T-06)

1. `internal/modules/auth/repository.go` — add `FindUserByPhone(ctx, phone)`, `CreateUserWithPhone(ctx, user)` (INSERT ... ON CONFLICT on phone), `BeginTx(ctx) (pgx.Tx, error)`; extend `scanUser` to scan Phone/PhoneVerifiedAt/Status.
2. `internal/modules/auth/otp/flow_service.go` (new) — `RequestOTP`/`ResendOTP`/`VerifyOTP` business logic: limiter → otp.Issue → SMS send (async-with-timeout) → verify-in-tx → find/create user (ON CONFLICT phone) → status check → create session → commit → sign tokens. Invite-code gating via INVITE_CODE env.
3. `internal/modules/auth/dto.go` — `OtpRequestRequest`, `OtpVerifyRequest`, `OtpResendRequest`, `OtpResponse` DTOs.
4. `internal/modules/auth/errors.go` (new) — OTP error codes: INVALID_PHONE, OTP_INVALID, OTP_EXPIRED, OTP_ATTEMPTS_EXCEEDED, RATE_LIMITED(retry_after), SMS_TEMPORARILY_UNAVAILABLE, ACCOUNT_SUSPENDED, ACCOUNT_DISABLED, INVITE_REQUIRED.
5. `internal/modules/auth/audit.go` (new) — `AuditRecorder` interface + no-op impl (real in T-09).
6. `internal/modules/auth/handler.go` — `RequestOTPHandler`/`VerifyOTPHandler`/`ResendOTPHandler` HTTP handlers.
7. `internal/modules/auth/routes.go` — OTP routes (`/auth/otp/request`, `/auth/otp/verify`, `/auth/otp/resend`) gated by `AUTH_PHONE_OTP_ENABLED`.
8. `internal/app/container.go` — wire OTP flow service (limiter, SMS provider, audit recorder, invite code).
9. `internal/modules/auth/otp_handler_test.go` (new) — httptest + fake SMS tests.

## Estimated changed lines

~700-900 lines total (> ~200). Splitting into slices:

- Slice 1 (~200 lines): repository.go additions + errors.go + audit.go (+ mockRepo updates in test files)
- Slice 2 (~200 lines): otp/flow_service.go + dto.go additions
- Slice 3 (~200 lines): handler.go + routes.go + container.go wiring
- Slice 4 (~200 lines): otp_handler_test.go + REGRESSION.md + STATE.md

Tests (httptest, fake SMS): happy path new user; existing user (no duplicate); suspended; wrong code ×5 then correct (must fail); expired; resend then old code fails; 20 concurrent verifies same OTP → 1 session; 20 concurrent first-logins same phone → 1 user; DB error mid-transaction → no user/no session/OTP not consumed; SMS provider down; legacy email/password still passes `make test-auth-regression`.

Invite-code: if `INVITE_CODE` env set (non-empty), new user creation via phone requires `invite_code` field matching it; existing users unaffected.

Doing Slice 1 now: write failing tests + implement repository additions + errors.go + audit.go.

## Slice 1 gates (pending)

- gofmt, go vet ./..., go build ./..., make test (race)
- Contract: docs/swagger.json unchanged (no API route yet in slice 1)

## T-07 Plan (Session hardening + UC-06) — BUILDER

Orientation: GREEN on main. T-02/T-03/T-04/T-05/T-06 committed. `make test` EXIT=0, `go vet ./...` EXIT=0, `go build ./...` EXIT=0.

## Files to touch (T-07)

1. `migrations/000070_harden_auth_sessions.sql` (new additive): auth_sessions additions — device_id, device_name, platform, user_agent, ip, last_used_at, revoked_reason, token_family_id, replaced_by; indexes on token_family_id, replaced_by.

2. `internal/modules/auth/model.go` — AuthSession model fields (DeviceID, DeviceName, Platform, UserAgent, IP, LastUsedAt, RevokedReason, TokenFamilyID, ReplacedBy); SessionStatus consts.

3. `internal/modules/auth/repository.go` — CreateSessionWithFamily, FindSessionByID, RevokeSession, RevokeAllSessionsForUser, RevokeTokenFamily, UpdateLastUsed, ListSessionsForUser, CountActiveSessions, MarkSessionReplaced; scanSession extended.

4. `internal/modules/auth/token.go` — Add `sid` (session ID) to access token claims; verify sid matches session in middleware.

5. `internal/modules/auth/middleware.go` — AuthMiddleware: after JWT validation, check session not revoked (Redis revoked-set first, DB fallback); per-request is_active/status + role re-read.

6. `internal/modules/auth/service.go` — Refresh rotation with reuse detection + 10s grace window; max 5 active sessions per user (evict LRU); AdminRevokeAllSessionsForUser; session creation with token family.

7. `internal/modules/auth/handler.go` — GET /sessions, DELETE /sessions/{id}, DELETE /sessions handlers; Logout idempotent.

8. `internal/modules/auth/routes.go` — Session routes (GET /sessions, DELETE /sessions/{id}, DELETE /sessions).

9. `internal/app/container.go` — Wire session repository methods; pass Redis to auth middleware for revoked-set check.

10. `internal/modules/auth/session_handler_test.go` (new): IDOR on session id; revoke other device → refresh fails + access token rejected within one request; concurrent refresh ×10; reuse after grace window; 6th session eviction; Redis down fallback; expired refresh; logout twice.

## Estimated changed lines

~600-700 lines total (> ~200). Splitting into slices:

- Slice 1 (~200 lines): migration + model.go + repository.go session methods
- Slice 2 (~200 lines): token.go sid claim + middleware revocation check
- Slice 3 (~200 lines): service.go refresh rotation + max sessions + admin revoke all
- Slice 4 (~200 lines): handler.go + routes.go session endpoints + container wiring
- Slice 5 (~200 lines): session_handler_test.go + REGRESSION.md + STATE.md

Tests (httptest): IDOR on session id; revoke other device → that device's refresh fails and its access token is rejected within one request; concurrent refresh ×10; reuse after grace; 6th session eviction; Redis down fallback; expired refresh; logout twice.

Doing Slice 1 now: migration + model + repository session methods.

## Slice 1 gates (pending)

- gofmt, go vet ./..., go build ./..., make test (race)
- Contract: docs/swagger.json unchanged (no API yet in slice 1)

## T-08 Plan (Account lifecycle + audit_logs) — BUILDER

Orientation: GREEN on main. T-02/T-03/T-04/T-05/T-06/T-07 committed. `make test` EXIT=0, `go vet ./...` EXIT=0, `go build ./...` EXIT=0.

## Files to touch (T-08)

1. `migrations/000071_create_audit_logs.sql` (new additive): audit_logs table (id UUID PK, user_id nullable FK users, actor_id nullable FK users, event_type VARCHAR NOT NULL, ip VARCHAR, user_agent TEXT, metadata JSONB, created_at TIMESTAMPTZ); indexes on user_id, actor_id, event_type, created_at.

2. `internal/modules/auth/audit.go` — extend existing AuditRecorder interface with `RecordWithTx(ctx, tx, eventType, userID, actorID, details)`; add `auditLogsRecorder` struct implementing it via DB insert; config flag `AuditLogEnabled` (default ON). Sanitization: metadata allowlist only; phone stored masked/HMAC never plaintext.

3. `internal/config/auth.go` — add `AuditLogEnabled bool` (default true) field.

4. `internal/modules/auth/repository.go` — `FindUserByID` already exists; add `UpdateUserStatus(ctx, id, status, reason)`; keep `is_active` in sync with `status`.

5. `internal/modules/auth/service.go` — `AdminUpdateUserStatus(ctx, actorID, targetID, status, reason)`: validate actor != target, not last admin, status valid; revoke all sessions on suspend/disable; update is_active to match status; audit-log in same tx; return error codes. `AdminChangeUserRole(ctx, actorID, targetID, role)`: audit-log role change.

6. `internal/modules/auth/handler.go` — `AdminUpdateStatusHandler`, `AdminChangeRoleHandler`, `AdminAuditLogsHandler`; ServiceInterface extended.

7. `internal/modules/auth/routes.go` — `PATCH /admin/users/{id}/status`, `PATCH /admin/users/{id}/role`, `GET /admin/audit-logs`.

8. `internal/app/container.go` — wire audit recorder (tx-aware variant for admin).

9. `internal/modules/auth/phone_link.go` (new) — `LinkPhoneHandler`: POST /auth/phone/link, requires authenticated user, OTP verify, links phone to existing account; never auto-merge by guessing.

10. `internal/modules/auth/audit_test.go` + `session_handler_test.go` additions + `phone_link_test.go` — transition matrix, sessions revoked on suspend, admin self-lockout prevention, audit rows created, no sensitive data in metadata.

## Estimated changed lines

~600-800 lines total (> ~200). Splitting into slices:

- Slice 1 (~200 lines): migration 000071 + audit.go recorder + config flag + repository UpdateUserStatus
- Slice 2 (~200 lines): service.go admin status/role methods + phone link service
- Slice 3 (~200 lines): handler.go + routes.go admin endpoints + phone link endpoint + container wiring
- Slice 4 (~200 lines): tests (transition matrix, self-lockout, audit rows, no sensitive data) + REGRESSION.md + STATE.md

Tests (httptest): each transition matrix (allowed/forbidden), sessions revoked on suspend, admin self-lockout prevention, audit rows created, no sensitive data in audit metadata (scan test).

Doing Slice 1 now: migration + audit recorder + config flag + repository status update.

## Slice 1 gates (pending)

- gofmt, go vet ./..., go build ./..., make test (race)
- Contract: docs/swagger.json unchanged (no API yet in slice 1)
