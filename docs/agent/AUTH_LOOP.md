# AUTH_LOOP — Orchestrator protocol for auth tasks (T-xx)

This protocol applies to every task prompt named `T-xx`. Follow the roles in sequence inside one session: **BUILDER** (implements) → **VERIFIER** (tests like an adversary/real user) → **REVIEWER** (security + code quality, reads the diff cold).

## 1. ORIENT
Read `AGENTS.md`, `docs/agent/STATE.md`, `docs/agent/AUTH_LOOP.md`, `docs/agent/REGRESSION.md`. Run `git status`, then from `backend/`: `make test`, `go vet ./...`. If not green on `main`, STOP and report.

## 2. PLAN
Write a 5–10 line plan in `docs/agent/AUTH_LOOP_LOG.md` (append-only). List files you will touch. If the change exceeds ~200 changed lines, split it and do only the first slice.

## 3. TEST FIRST
Write failing tests (table-driven, testify; concurrency tests with `-race`). Include failure-path tests, not only happy paths.

## 4. IMPLEMENT
Minimal code. Follow module shape, manual DI, standard response/error envelope, parameterized SQL, validator package. Additive migrations only (never edit shipped migrations). New behavior behind config flags where specified.

## 5. GATES (all must pass, in this order; fix only the first failure then rerun)
a. `gofmt` + `go vet ./...` + `make lint-go`
b. `make test` (race on)
c. REGRESSION: run every command listed in `docs/agent/REGRESSION.md`. A red old test is a blocker for the new task, never "fix the test to pass" unless the old behavior is intentionally changed — then record why in `docs/agent/LEARNINGS.md`.
d. Contract: update `docs/swagger.json` for any API change; if an existing response shape changed, STOP (human-only: frontend contract).

## 6. REVIEWER pass
Re-read `git diff` as a stranger. Checklist:
- no secrets/OTP/tokens/phone numbers in logs
- no plaintext OTP anywhere
- every query parameterized
- every state transition atomic (single SQL statement or transaction)
- authz enforced server-side
- uniform error responses that don't leak account existence
- timeouts on every external call
- context propagation
- no goroutine leaks

## 7. LEDGER
Add this task's guarantees to `docs/agent/REGRESSION.md` with the exact command.

## 8. COMMIT
Conventional Commit, small, only when green. Update `docs/agent/STATE.md`. Append to `docs/agent/LEARNINGS.md` any surprise: `date | symptom | cause | fix | rule`.

## 9. REPORT
In exactly this format:
- DONE / PARTIAL / BLOCKED
- Files changed (list)
- Tests added (names) and results of every gate
- Behavior I can verify manually (curl/UI steps)
- Risks / assumptions / things I deliberately did NOT do
- Next task suggestion

## STOP RULES
- 3 failed attempts on one problem → record in `docs/agent/BACKLOG.md` and report BLOCKED.
- Never run migrations on production, rotate secrets, or change deploy config (human-only).
- Never touch `frontend/` unless the task says so.
- Do not start work outside the current task.

## IRAN CONSTRAINTS (global, always apply)
- Assume SMS delivery is slow/unreliable (operator queues, filtering) and the network is degraded/filtered: no external CDN/fonts/analytics/Google/Firebase in anything we ship; every external call has timeout + bounded retry.
- Many users share one public IP (mobile CGNAT) and many use VPNs: IP-based limits must be lenient and never the only limit.
- Users type Persian/Arabic digits and numbers in forms `09123456789`, `9123456789`, `989123456789`, `+989123456789`, `00989123456789`.
- SMS costs real money: SMS-pumping/flooding protection is a financial control, not just a security one.
- Persian/RTL correctness everywhere (UI strings in Persian).
