# LEARNINGS — Muse backend (append-only)

date | symptom | cause | fix | rule
--- | --- | --- | --- | ---
2026-11-30 | Handler-level auth validation rejects whitespace/mixed-case email/username with 422 even though the service later normalizes them | go-playground/validator `email` runs on the raw bound body; service lowercases/trimspaces only after validation | Use clean (already-normalized) values in handler success tests; assert the repo receives normalized values via `mock.MatchedBy` | Characterize handler input validation separately from service normalization
2026-11-30 | `make lint-go` fails with exit 127 | golangci-lint is not installed in this environment | gofmt + `go vet ./...` used as the lint substitute; `lint-go` is a pre-existing env gap, not a code issue | Confirm lint tooling is available before treating `lint-go` as a gate
2026-11-30 | TestLoadAuthConfig_Defaults panics | loadAuthConfig requires AUTH_OTP_PEPPER ≥32 bytes (T-03 intentional change) but test didn't set it | Set AUTH_OTP_PEPPER via t.Setenv in test setup | Required config must be provided in test setup when loadAuthConfig validates at startup |
