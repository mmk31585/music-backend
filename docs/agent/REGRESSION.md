# Regression Ledger

| Task ID | What it guarantees | Test command/file | Last green date |
|---------|--------------------|-------------------|-----------------|
| T-01 | Auth characterization tests (register/login/refresh/logout/me/inactive/role-re-read/admin authz) lock in current behavior; feature flags additive, defaults preserve current behavior | `make test-auth-regression` (and `make test`) | 2026-11-30 |
