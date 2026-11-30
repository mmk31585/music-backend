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
