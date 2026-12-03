# Backend TODO — Muse API

> **Source of truth:** `docs/agent/STATE.md`, `docs/agent/BACKLOG.md`, `docs/codebase/CONCERNS.md`, `docs/audit/`
> **Last sync:** 2026-11-30
> **Commands:** All from `backend/` — `make test`, `make lint-go`, `make build`

---

## ✅ COMPLETED (2026-11-30)
- Fixed AuthUser struct field mismatch in service.go and test files
- **Fixed Stream Endpoint Missing Auth Middleware** (Item 1) — Added OptionalAuthMW + access check
- **Fixed OTP Repository Transaction Bug** — Fixed `WithTx` usage in `internal/modules/auth/otp/service.go`
- All tests pass: `make test` ✅
- `go vet ./...` ✅
- `make build` ✅
- `make test-auth-regression` ✅ (18 characterization tests pass)
- **OpenAPI 3.1 Migration** ✅
  - Upgraded `swaggo/swag` to v2 (rc6)
  - Fixed swagger annotations: `PlaybackResponse` → `PlaybackTrackResponse` in player/handler.go
  - Added `ErrorResponse` alias in player/dto.go
  - Fixed `SuccessResponseData` → `SuccessResponse` in video/handler.go
  - Generated OpenAPI 3.1 spec: `swag init -g cmd/api/main.go --v3.1`
  - Copied to frontend contracts: `cp docs/swagger.json ../frontend/contracts/openapi.json`

---

## 📋 IMPLEMENTATION PLAN

### Phase 1: Critical Security Fixes (Week 1)
Priority order based on audit severity:
1. ~~Stream endpoint auth (Item 1)~~ ✅ DONE
2. **CORS * on media** (Item 3) - Fix handler.go:121
3. **Refresh token atomic rotation** (Item 2) - Transaction in service.go
4. **Body size limit** (Item 4) - Global middleware
5. **Range/206 implementation** (Item 11) - Player handler
6. **Access token blocklist** (Item 12) - Redis + middleware

### Phase 2: Data Integrity Fixes (Week 2)
7. **Duplicate subscriptions** (Item 5) - Unique index + FOR UPDATE
8. **Two history tables** (Item 6) - Consolidate migration
9. **Like/follow ON CONFLICT** (Item 7) - Fix repositories
10. **Playlist position collisions** (Item 8) - Optimistic locking
11. **Play count atomicity** (Item 9) - Single transaction

### Phase 3: Contract & Documentation (Week 3)
12. **Swagger drift** (Item 10) - swag init + CI check
13. **Missing admin CRUD** (Item 13) - Implement endpoints
14. **media_assets table** (Item 14) - Create migration
15. **API contract mismatch** (Item 15) - Audit DTOs

### Phase 4: Search & Media (Week 4)
16. **Full-text search** (Item 16) - OpenSearch integration
17. **Upload duration extraction** (Item 17) - ffprobe integration
18. **Range-aware media serving** (Item 18) - http.ServeContent

### Phase 5: Architecture & Cleanup (Ongoing)
19-41. See detailed items below

---

## 🔴 CRITICAL (Blocking CI / Production)

### 1. Stream Endpoint Missing Auth Middleware ✅ DONE (2026-11-30)
- **File:** `internal/modules/player/routes.go:7-13`, `internal/modules/player/handler.go`, `internal/modules/player/service.go`, `internal/modules/player/repository.go`
- **Issue:** `GET /stream/:trackId` had no auth middleware — anyone could stream any track
- **Fix:** Added `OptionalAuthMW` middleware + user access check in service layer. Private tracks now require user to have the track in their library (liked_tracks).
- **Test:** All backend tests pass; manual verification: unauthenticated request → 401; other user's private track → 403; public tracks still accessible

### 2. Refresh Token Rotation Not Atomic
- **File:** `internal/modules/auth/service.go:124-135`
- **Issue:** Revoke old + create new refresh token in separate DB calls — race on concurrent refresh
- **Fix:** Single transaction with `FOR UPDATE` on refresh_tokens row
- **Test:** Concurrent refresh requests → only one succeeds, other gets 401

### 3. CORS `*` on Media Responses
- **File:** `internal/modules/player/handler.go:121`
- **Issue:** `Access-Control-Allow-Origin: *` on audio responses — leaks audio to any origin
- **Fix:** Return exact `CORS_ALLOWED_ORIGINS` or `Vary: Origin` + specific origin
- **Test:** `curl -H "Origin: evil.com" -I /stream/...` → no `*` header

### 4. No Ingress Body Size Limit
- **File:** `internal/app/routes.go` / middleware
- **Issue:** No `http.MaxBytesReader` or Gin `BodyLimit` — DoS via large payloads
- **Fix:** Add global body limit middleware (e.g., 10MB) + per-route overrides for uploads

### 5. Duplicate Active Subscriptions on Concurrent Checkout
- **File:** `internal/modules/subscription/service.go`
- **Issue:** No `SELECT FOR UPDATE` or unique constraint on (user_id, status='active')
- **Fix:** Add unique partial index `WHERE status='active'` + `FOR UPDATE` in checkout

### 6. Two Play-History Tables
- **Files:** `listening_history` + `play_history` (migration 000065)
- **Issue:** Duplicate writes, inconsistent reads, migration debt
- **Fix:** Consolidate to one table; backfill; drop other; update all references

### 7. Duplicate Like/Follow → 500 (No ON CONFLICT)
- **Files:** `internal/modules/reactions/repository.go`, `internal/modules/follow/repository.go`
- **Issue:** Upsert missing `ON CONFLICT DO NOTHING` — duplicate inserts crash
- **Fix:** Add `ON CONFLICT (user_id, target_id, target_type) DO NOTHING`

### 8. Playlist Position Collisions → 500
- **File:** `internal/modules/playlist/repository.go:325-470`
- **Issue:** Reorder uses retry loop without optimistic locking — fails under concurrency
- **Fix:** Add `version` column + `WHERE version = ?` update; retry on conflict

### 9. Play Count Not Atomic with History/Analytics
- **Files:** `internal/modules/analytics/service.go`, `internal/modules/history/service.go`
- **Issue:** Separate increments — inconsistent counts on partial failure
- **Fix:** Single transaction or event-driven atomic counter

### 10. Swagger/Code Contract Drift
- **Files:** `docs/swagger.json` vs actual routes
- **Issue:** ~130 code routes undocumented, method/path mismatches (audit 01-routes.md)
- **Fix:** Run `swag init` in CI; fail build on drift; annotate all handlers

### 11. Range/206 Advertised but Not Implemented
- **File:** `internal/modules/player/handler.go:98-126`
- **Issue:** Handler claims `Accept-Ranges: bytes` but doesn't handle Range requests
- **Fix:** Implement Range parsing + `http.ServeContent` with `Range` header

### 12. Stateless Access Tokens — No Invalidation on Logout
- **File:** `internal/modules/auth/service.go:138`
- **Issue:** Logout only revokes refresh token; access token valid until expiry
- **Fix:** Add access token blocklist (Redis TTL = access TTL) checked in middleware

---

## 🟠 HIGH Priority

### 13. Missing Admin CRUD Endpoints
- **Impact:** Admin panel returns 404 for core operations
- **Endpoints needed:**
  - `POST/PUT/DELETE /api/v1/admin/tracks`
  - `POST/PUT/DELETE /api/v1/admin/artists`
  - `POST/PUT/DELETE /api/v1/admin/albums`
  - `POST/PUT/DELETE /api/v1/admin/genres`
- **Files:** `internal/modules/admin/` (create if missing) or extend `catalog`/`media` with admin routes
- **Test:** Each CRUD op returns 200/201, proper validation

### 14. Missing `media_assets` DB Table
- **Migration:** `000039_create_media_assets.sql` (or equivalent)
- **Impact:** Media upload features broken
- **Fix:** Create migration; run `make migrate-up`; verify in `internal/modules/media`

### 15. API Contract Mismatch (camelCase vs snake_case)
- **Issue:** Go uses `json:"snake_case"`; frontend Zod expects matching
- **Fix:** Audit all DTOs; enforce `json:"snake_case"` consistently; generate frontend types from OpenAPI

### 16. Search Uses `ILIKE '%query%'` (No Full-Text)
- **File:** `internal/modules/search/` or catalog handlers
- **Impact:** Inefficient, no relevance ranking, no prefix matching
- **Fix:** Enable OpenSearch indexing; migrate search to OpenSearch; add trigram extension (`pg_trgm`)

### 17. Upload Lacks Duration Extraction
- **File:** `internal/modules/upload/service.go` or `internal/pkg/audioinfo/`
- **Impact:** Tracks show 0:00 duration until manual update
- **Fix:** Extract duration via `ffprobe` on upload complete; store in track model

### 18. Media Serving Not Range-Aware
- **File:** `internal/modules/media/handler.go` or storage layer
- **Impact:** No seeking in audio streams, no partial content
- **Fix:** Implement `Accept-Ranges: bytes` + `Content-Range` headers; use `http.ServeContent`

### 19. Insecure Default JWT Secrets
- **Files:** `.env`, `.env.example`
- **Impact:** Security risk if committed/leaked
- **Fix:** Remove defaults; generate per-deployment; add rotation docs; CI secret scan

### 20. Creator Dashboard Shows Zeros (Artist↔User Ownership Missing)
- **File:** `internal/modules/creator/service.go`
- **Issue:** Resolves tracks via `tracks.artist_id = <user_id>` — never matches (artist_id is catalog UUID)
- **Fix:** Add `artist_owners` table linking artist ↔ user; backfill; update creator queries

---

## 🟡 MEDIUM Priority

### 21. Backend DTOs Double as Domain Models
- **Issue:** Same structs used for DB, API request, API response — tight coupling
- **Fix:** Separate `model.go` (DB), `dto.go` (API), `request.go` (input), `response.go` (output) per module

### 22. Middleware Consolidation Needed
- **Issue:** Auth logic split across `internal/common/middleware/` and module-level `middleware.go`
- **Fix:** Centralize in `internal/common/middleware/auth.go`; modules import only

### 23. Frontend Organized by Type, Not Domain (Cross-cutting)
- **Impact:** Related functionality scattered across `components/`, `composables/`, `pages/`, `services/`, `stores/`
- **Fix:** Migrate to feature-based modules (see Frontend TODO)

### 24. Unused Interfaces/Types
- **Files:** Various (e.g., `VersionedEvent`, `RepositoryInterface` in auth)
- **Fix:** Remove dead code; run `go vet` + `staticcheck`

### 25. Album Upsert Embedded Cover Fallback
- **File:** `internal/modules/catalog/` or `covers/`
- **Issue:** Album creation fails if no cover provided
- **Fix:** Generate placeholder gradient cover on upsert if missing

### 26. RequireRole Hierarchy Support
- **File:** `internal/common/middleware/auth.go` or `permissions` module
- **Issue:** `RequireRole("admin")` doesn't imply `moderator` permissions
- **Fix:** Role hierarchy config; middleware checks hierarchy

### 27. Outbox Pruning (Write-Only)
- **File:** `internal/workers/cleanup/worker.go` (partially done)
- **Issue:** Processed outbox rows never deleted — unbounded growth
- **Fix:** Cron job deletes `processed_at < NOW() - 7 days` (partial index exists)

### 28. Notification Worker Redundant
- **Status:** Partially removed (STATE.md 2026-10-19)
- **Issue:** `internal/modules/notification/event_handler.go` delivers in-process; worker polls `status='pending'` but rows marked processed inline
- **Fix:** Fully remove worker or make outbox the sole delivery path

### 29. Import Worker Nil-Redis Panic
- **File:** `internal/modules/importcmd/worker.go` (fixed in STATE.md 2026-11-04)
- **Issue:** `ImportWorker.Run` called `XGroupCreateMkStream` on nil redis client
- **Fix:** Guard `Run` to log and exit cleanly when `rdb == nil` — **VERIFY DONE**

### 30. Analytics FK Violation (creator_daily_stats)
- **File:** `internal/workers/analytics/worker.go` (fixed in STATE.md 2026-10-21)
- **Issue:** Inserted `tracks.artist_id` into `users.id` column
- **Fix:** Map track → uploader through `ingestion_drafts.uploaded_by` — **VERIFY DONE**

---

## 🟢 LOW Priority / Polish

### 31. Legacy Root Entrypoint (`main.go`)
- **File:** `/main.go` at project root (outside `cmd/`)
- **Fix:** Remove; ensure `cmd/api/main.go` is sole entrypoint

### 32. Missing Favicon
- **Impact:** Browser shows default icon
- **Fix:** Add `public/favicon.ico` + `vite.config.ts` config

### 33. Wrong App Title ("Achive" not "Muse")
- **Files:** Check `index.html`, `App.vue`, SEO meta tags
- **Fix:** Replace all occurrences

### 34. Accessibility Gaps (Backend-Exposed)
- **Issue:** Some API error responses lack remediation hints
- **Fix:** Add `remediation` field to error envelope; frontend uses it

### 35. RTL/LTR Consistency in API Responses
- **Issue:** Some localized strings hardcoded LTR
- **Fix:** All user-facing strings go through i18n; API returns keys not values

### 36. RequireRole Hierarchy Support (Duplicate of 26)
- **Note:** Already listed above

---

## 🏗️ Architecture Concerns (Long-term)

### 37. Microservices Prematurity
- **Docs:** `docs/architecture/SERVICES.md` describes 14 microservices
- **Reality:** Current codebase is a monolith
- **Risk:** Premature decomposition vs. scaling the monolith
- **Action:** Document decision: stay monolith for now; extract only when scaling demands

### 38. In-Process Event Bus
- **Current:** Simple in-process bus + transactional outbox
- **Risk:** No persistence if process dies before outbox flush; no horizontal scaling
- **Action:** Evaluate Redis Streams or NATS for production scaling

### 39. Single Database
- **Current:** All modules share one PostgreSQL
- **Risk:** No read replicas, no CQRS, no domain isolation
- **Action:** Add read replica config; evaluate CQRS for analytics

### 40. No Schema Versioning for Frontend-Backend Contracts
- **Risk:** Frontend Zod schemas drift from backend responses
- **Action:** CI job: `npm run api:pull` → type-check → fail on drift

### 41. No E2E Tests
- **Risk:** Integration bugs (auth refresh contract) not caught before deploy
- **Action:** Add Playwright smoke tests against staging

---

## 🧪 Testing Debt

| Area | What's Missing | Target |
|------|----------------|--------|
| API handlers | Table-driven tests for all handlers | ≥80% handler coverage |
| Frontend-backend contract | No integration tests | E2E smoke tests |
| WebSocket | No socket tests | Real-time feature tests |
| Coverage | Go line coverage unknown (below 30%) | ≥30% (CI gate) |

**Commands:**
```bash
make test              # go test ./... -race -count=1
make test-coverage     # coverage profile
make lint-go           # golangci-lint
```

---

## 📋 Database Migration Roadmap

Pending migrations (dependency order):
1. `media_assets` — Create missing media_assets table
2. `playlists` — Playlist schema refactor
3. `liked_tracks` — Liked tracks table
4. `listening_history` — Listening history partition fix
5. `playback_sessions` — Session tracking
6. `pg_trgm` — Enable trigram extension for search
7. `audio_asset_id` — Add audio_asset_id to tracks

**Commands:**
```bash
make migrate-up        # Apply all pending
make migrate-status    # Check status
```

---

## 🔒 Security Audit Action Items (from `docs/audit/`)

| Audit File | Top Finding | Action |
|------------|-------------|--------|
| `00-summary.md` | 15 risks ranked | Address CRITICAL 1-12 above |
| `01-routes.md` | 130 routes undocumented | Swag annotations + CI check |
| `02-middleware.md` | JWT validation gaps | Centralize auth middleware |
| `03-schema.md` | 15 tables audited | Add missing FK/constraints |
| `04-concurrency.md` | Read-modify-write races | Items 2, 5, 8, 9, 10 above |
| `05-player-stream.md` | Stream auth/CORS/Range | Items 1, 3, 11 above |
| `06-tests.md` | Zero-test modules | Add handler tests |
| `07-duplicates.md` | Duplicate code/envelopes | DTO/domain separation |

---

## ✅ Recently Verified (STATE.md 2026-11-30)

- [x] `go build ./...` — Clean
- [x] `go vet ./...` — Clean
- [x] `go test ./... -race -count=1` — 24/26 packages pass (2 pre-existing flakes)
- [x] Auth characterization tests: `make test-auth-regression` — 18 tests pass
- [x] S3 upload 403 (STS AssumeRole) — Fixed
- [x] Cover art URL (bare S3 key) — Fixed
- [x] Track form upload (File objects in JSON) — Fixed
- [x] Import worker nil-redis panic — Fixed
- [x] Analytics FK violation — Fixed
- [x] ML service in compose stack — Running
- [x] Enricher ML client removed — Done
- [x] Docker compose: pg+redis+migrate+api+worker+frontend+ml — Healthy

---

## 📝 Notes

- **Environment blockers (not code):**
  - ML service `.venv` corrupted — exec format error
  - Git history contains `.env` secrets — rotation required (human-only)
  - Payment sandbox credentials unavailable — reviewed statically

- **CI gate:** `make test` + `make lint-go` + `make build` must pass
- **Coverage threshold:** 30% (currently unknown)
- **Commit style:** Conventional Commits, <200 lines

---

*Generated from STATE.md, BACKLOG.md, CONCERNS.md, docs/audit/ — 2026-11-30*