# AUTH_LOOP_LOG — T-01 characterization tests + feature flag

- [x] ORIENT: AGENTS.md, STATE.md, AUTH_LOOP.md, REGRESSION.md read; git status clean on main; make test green; go vet green.
- [ ] PLAN (this log): files to touch — backend/internal/modules/auth/*_test.go (new TestLegacyAuth_* characterization tests), backend/internal/config/auth.go (config flags), backend/Makefile (make test-auth-regression target), backend/docs/agent/REGRESSION.md (register target). Change is well under ~200 changed lines; no split needed.
