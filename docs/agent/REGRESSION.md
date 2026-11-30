# Regression Ledger

| Task ID | What it guarantees | Test command/file | Last green date |
|---------|--------------------|-------------------|-----------------|
| T-01 | Auth characterization tests (register/login/refresh/logout/me/inactive/role-re-read/admin authz) lock in current behavior; feature flags additive, defaults preserve current behavior | `make test-auth-regression` (and `make test`) | 2026-11-30 |

| T-02 | Phone normalizer (internal/common/phone): Normalize, ValidateIranianMobile, idempotence, fuzz | `go test ./internal/common/phone/ -race -count=1` (covered by `make test`) | 2026-11-30 |

| T-03 (slice 1) | OTP core: migration + config pepper validation + otp package (Issue/Verify, HMAC, atomic SQL); no AuthUser/handler change | `make test` + `go vet ./...` + `go build ./...`; pepper validation panics at startup when AUTH_OTP_PEPPER missing/<32 bytes | 2026-11-30 |

| T-03 (slice 2) | OTP core tests: Issue returns requestID + 6-digit code matching `^\d{6}$`; verify correct/wrong/expired/consumed; resend invalidation; max-attempts lockout (ErrOTPMaxAttempts then ErrOTPInvalidated); not-found; wrong-purpose/wrong-phone HMAC binding; TTL=0 expiry; 50-goroutine same-code race → exactly 1 verified=true, 49 ErrOTPConsumed (-race) | `go test ./internal/modules/auth/otp/ -race -count=1` (DB-backed subtests skip unless `OTP_TEST_DSN` set; covered by `make test`) | 2026-11-30 |
