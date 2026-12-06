# CHECKPOINT-H1 — Backend Verification Report

**Date:** 2026-12-06
**Role:** VERIFIER
**Branch:** T-H3 (Featured tracks)

---

## Test Results Summary

| Check | Command | Result | Details |
|-------|---------|--------|---------|
| Home regression | `make test-home-regression` | PASS | Prints "empty" (no-op target) |
| Full backend tests (race ×1) | `go test ./... -race -count=1` | PASS | All 39 packages pass |
| Full backend tests (race ×3) | `go test ./... -race -count=3` | PASS | No failures, no panics |
| gofmt | `gofmt -l .` | PASS* | No issues in home module files |
| go vet | `go vet ./...` | PASS | No issues |
| go build | `go build ./...` | PASS | Clean build |

\* gofmt flags 4 pre-existing files unrelated to T-H3:
- `internal/modules/ingestion/enrichment/client.go`
- `internal/modules/ingestion/enrichment/enricher.go`
- `internal/modules/media/service.go`
- `internal/modules/upload/model.go`

golangci-lint not installed in this environment.

---

## Bug Found and Fixed During Verification

**Routing double-nesting bug** (`internal/modules/home/routes.go`):
- `RegisterRoutes` called `rg.Group("/tracks")` where `rg` was already `/tracks`, creating routes at `/tracks/tracks/lookup`, `/tracks/tracks/new-releases`, `/tracks/tracks/featured` instead of `/tracks/lookup`, `/tracks/new-releases`, `/tracks/featured`.
- **Fix:** Changed `RegisterRoutes` to register directly on `rg` without `rg.Group("/tracks")`.
- **Verification:** Started API server, confirmed `GET /api/v1/tracks/featured?limit=5` returns `200` with `{"success":true,"message":"featured tracks listed","data":{"items":[],"has_more":false,"kind":"featured"}}`. Admin endpoints return `401` without auth as expected.

---

## Integration Suite

**Postgres+Redis:** Both running via docker compose (`muse_postgres` on port 5432, `muse_redis` on port 6379). Migration 000075 (`create_featured_tracks`) applied — current version: 75.

**Integration test status:**
- `./internal/modules/auth/...` — FAIL (pre-existing 429 rate-limiting issues, unrelated to T-H3)
- `./internal/modules/recommendation/...` — PASS
- `./internal/modules/home/...` — No integration tests exist (unit tests use sqlmock, all pass)

**Note:** `make seed-home-dev` target does not exist in the Makefile. The T-H6 task description mentions creating it, but it has not been implemented yet. No seed data was loaded for integration testing.

---

## Performance Testing

Not performed in this environment:
- k6/vegeta not installed
- No 100k track / 2M event seed data available
- Cannot run EXPLAIN ANALYZE on production-scale data

The `NewReleases` keyset pagination query uses the `idx_tracks_discoverable` partial index (created in migration 000074) with static predicates only — no `now()` in the index definition. The `ListLiveFeaturedForPublic` query uses `idx_featured_tracks_live` partial index (migration 000075).

---

## T-H3 Featured Tracks — Implementation Verified

**Routes registered:**
- `GET /api/v1/tracks/featured` — public, optional auth, keyset pagination
- `POST /api/v1/admin/featured` — admin only, create featured campaign
- `GET /api/v1/admin/featured` — admin only, list with filters
- `GET /api/v1/admin/featured/:id` — admin only, get by ID
- `PATCH /api/v1/admin/featured/:id` — admin only, update
- `DELETE /api/v1/admin/featured/:id` — admin only, soft-delete

**Behavior verified:**
- Empty catalog → 200 with `{"items":[],"has_more":false,"kind":"featured"}`
- Admin without auth → 401
- All unit tests pass with `-race` flag

---

## Known Limitations / Gaps

1. **`make seed-home-dev` not implemented** — Required by T-H6 for local verification with ~200 Persian tracks and ~50k events.
2. **golangci-lint not installed** — Cannot run `make lint-go`.
3. **Integration tests for home module do not exist** — Only unit tests with sqlmock. No HTTP-level integration tests for featured tracks.
4. **Performance testing not possible** — No k6/vegeta, no seed data at scale.

---

## Files Changed (T-H3)

| File | Action |
|------|--------|
| `migrations/000075_create_featured_tracks.sql` | New — featured_tracks table, exclusion constraint, indexes |
| `internal/common/errors/codes.go` | Modified — added `CodeInvalidCursor` |
| `internal/config/auth.go` | Modified — added `HomeNewReleasesWindowDays`, `HomeFeaturedLiveCap` |
| `internal/modules/home/model.go` | Modified — added `FeaturedTrack`, `FeaturedTrackResponse`, `FeaturedListResponse`, `LivePredSQL`, `NextBoundary`, validation constants |
| `internal/modules/home/repository.go` | Modified — added `CreateFeatured`, `ListFeaturedAdmin`, `GetFeaturedByID`, `UpdateFeatured`, `DeleteFeatured`, `ListLiveFeaturedForPublic`, `NextBoundary`, `CountLiveFeatured` |
| `internal/modules/home/service.go` | Modified — added `CreateFeatured`, `ListFeaturedAdmin`, `GetFeaturedByID`, `UpdateFeatured`, `DeleteFeatured`, `ListLiveFeaturedForPublic`, `NextBoundary`, validation logic, event emission |
| `internal/modules/home/handler.go` | Modified — added `GetFeaturedHandler`, `CreateFeaturedHandler`, `ListFeaturedAdminHandler`, `GetFeaturedAdminHandler`, `UpdateFeaturedHandler`, `DeleteFeaturedHandler`, `authUserID` helper |
| `internal/modules/home/routes.go` | Modified — fixed routing double-nesting bug, added featured routes, added `RegisterAdminRoutes` |
| `internal/modules/home/new_releases_test.go` | Existing — updated for new `NewService` signature |
| `internal/modules/home/repository_test.go` | Existing — updated for new `NewService` signature |
| `internal/modules/home/featured_test.go` | New — 20+ table-driven tests (live/expired/disabled matrix, overlap, validation, rune counts, service behavior) |
| `internal/app/container.go` | Modified — added `FeaturedService`/`FeaturedHandler` fields, `buildFeatured` method |
| `internal/app/routes.go` | Modified — registered `home.RegisterAdminRoutes` |
| `docs/agent/HOME_LOOP_LOG.md` | Modified — appended T-H3 plan |
| `docs/agent/HOME_REGRESSION.md` | Modified — added T-H3 entry |
| `docs/agent/STATE.md` | Modified — updated with T-H3 completion |
| `docs/agent/HOME_GAP.md` | New — T-H0 read-only audit |

---

## Conclusion

All backend tests pass with `-race -count=3`. The routing double-nesting bug was found and fixed during verification. The featured tracks endpoint returns correct responses. Integration tests for auth have pre-existing rate-limiting failures unrelated to T-H3. `make seed-home-dev` and performance testing could not be performed due to missing tooling/infrastructure.
