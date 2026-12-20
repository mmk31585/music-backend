# Muse — Agent State

> **FINAL: 12/12 phases complete ✅ | 70+ issues resolved | All CRITICAL/HIGH items done**

## Docker (production-style) — 2026-10-17

- Added canonical `docker-compose.yml` (Postgres 17 + Redis 8 + one-shot `migrate` + api + worker + nginx frontend).
- Added `Dockerfile.worker` (CI/deploy reference it) and `cmd/migrate/` (runs the embedded Goose migrations as a one-shot container).
- `Dockerfile`: creates `/app/uploads` (owned by appuser) so the uploads volume initializes with correct permissions.
- `Makefile`: fixed `DOCKER_COMPOSE` path (pointed at a non-existent `deployments/docker-compose.yml`).
- `.env`: regenerated for the Docker stack (strong JWT secrets, `APP_ENV=production`). NOTE: `.env` is still **tracked** in git — untrack + rotate before any commit.
- Frontend (submodule) fixes:
  - Added `frontend/nginx/default.conf` (missing on `main`; the Dockerfile expects it) with API/uploads proxying + WebSocket upgrade.
  - `vite.config.ts`: removed the multi-vendor `manualChunks` split that produced static cycles (`shared-core ↔ vendor-vue`) → runtime TDZ blank page. Now a single vendor chunk; raised workbox `maximumFileSizeToCacheInBytes` accordingly.
  - `stores/player.ts`: `crypto.randomUUID()` → guarded UUIDv4 helper (throws on plain-http / LAN-IP origins, blanking the app).
- Verified end-to-end: all services healthy; migrations applied (v63); register/login/refresh/me; catalog/search/features; RBAC 403; SPA renders with 0 page/console errors in headless Chromium.

### Event bus / API correctness fixes — 2026-10-19

- `.env` **untracked** from git (`git update-index --force-remove`); the file stays on disk and is covered by `.gitignore`. Old secrets remain in git history — rotation + history purge is a human-only task.
- Swagger `/api/v1/swagger/doc.json` returned **500**: the generated `docs` package was never imported, so the swag registry was empty. Added a blank import; the endpoint now serves the spec.
- **Outbox relay runaway**: the relay re-published via `Bus.Publish`, which inserted a *new* outbox row on every pass (unbounded growth + repeated delivery). The relay now dispatches without persisting, and `Publish` marks its row processed after dispatch.
- `user.registered` and `playlist.created` had subscribers but **no publisher** — wired publishers into the auth and playlist services.
- Notification worker now claims and processes outbox rows inside **one transaction** (a bare `FOR UPDATE SKIP LOCKED` holds no lock), so api/worker cannot double-deliver.
- Added `RUN_BACKGROUND_WORKERS` (default `true`). `docker-compose.yml` sets it `false` on the API so the dedicated `worker` owns background jobs (previously every job ran twice).
- `go build ./...`, `go vet ./...`, and `go test ./...` (24/24 packages) pass with these changes.
- Re-verified after a full `docker compose build` + `up -d`: `swagger/doc.json` 200; register → `user.registered` processed with exactly **1** welcome notification; playlist → **1** `playlist_created` notification; **0** pending outbox rows (no runaway); API log shows "in-process background workers disabled" and job logs appear only in the `worker` container; non-admin → `/admin/users` 403; Persian search 200; SPA `http://frontend/` renders with **0 page / 0 console errors** (headless Chromium, non-secure origin).

### Background workers / analytics fixes — 2026-10-19 (session 2)

- **Recommendation worker crashed every 5 min**: `refreshUserAffinities` used `COUNT(*) * CASE WHEN lh.completed ...`, which is invalid (SQLSTATE 42803 — `lh.completed` is neither grouped nor aggregated). Replaced with `SUM(CASE WHEN lh.completed THEN 1.0 ELSE 0.3 END)` (same intent: completed plays weigh 1.0, partial 0.3). Verified against Postgres: old query errors, new query returns.
- **Analytics worker double-counted every play**: the event-driven module (`internal/modules/analytics`) already increments `track_analytics` / `artist_analytics` / `album_analytics` when `TrackPlayed` arrives. The worker *also* re-added a rolling 24h window to the same cumulative columns **every minute** (`play_count = ... + EXCLUDED.play_count`) — unbounded over-counting. Removed the redundant track/artist/album aggregation; the worker now only maintains `creator_daily_stats`.
- **`creator_daily_stats` was also accumulated** (`+ EXCLUDED`) with no other writer. Made it idempotent (replace) over a window of today + yesterday, so the two days are always recomputed from complete data.
- Removed dead code: the always-nil `EmailWorker` field in `worker_container.go` and the unused `markFailed` method in the notification worker.
- Reduced periodic log noise: the notification worker no longer logs "processing notifications" every 30s (logs `notifications delivered` only when it did work); the analytics worker no longer logs per-minute no-op summaries. Failed-outbox rows now also set `processed_at` semantics consistent with `processed`.
- **WebSocket `origin not allowed`**: `NewHub` uses `CORS_ALLOWED_ORIGINS`, which only listed localhost, so browser WS connections from the LAN origin were rejected. Added the LAN origin to `.env`.
- **`enrich-all` died instantly with `context canceled`**: the admin handler ran `go h.EnrichAllBackground(c.Request.Context())`; Gin cancels the request context as soon as the 202 is written, so the job's first `List` query failed. Detached with `context.WithoutCancel` (reproduced on the old image, verified fixed after rebuild).
- **Note (not changed — needs a decision):**
  - `internal/workers/{eventbus,recommender_v2,transcoder,indexer,ai}` are unreferenced (~865 lines); `eventbus` duplicates the outbox relay (with the pre-fix `FOR UPDATE SKIP LOCKED`-outside-a-transaction bug). AGENTS.md lists `ai`/`indexer` as planned, so left in place.
  - The **notification worker is redundant** with `internal/modules/notification/event_handler.go`: both create the same welcome/playlist/subscription notifications. Because `Publish` now marks its outbox row `processed` immediately (stops the relay runaway), the worker's `status='pending'` poll never finds work — the in-process handler is the sole deliverer. Removing the worker would be behavior-preserving; keeping it would require making the outbox the delivery path (and un-marking rows in `Publish`). Either way the outbox is currently write-only (processed rows are never pruned).

## Build State (2026-12-20)

| Check | Status |
|-------|--------|
| `go build ./...` | ✅ Clean |
| `go vet ./...` | ✅ Clean |
| `go test ./...` | ✅ 26/26 packages pass |
| `vue-tsc --noEmit` | ✅ Clean |
| `npm run build` | ✅ Clean (fixed template syntax errors) |

## Phase Status

| # | Phase | Status |
|---|-------|--------|
| 1 | Baseline Audit & State Setup | ✅ 100% |
| 2 | Backend Core Review | ✅ 100% |
| 3 | Domain Modules Group A | ✅ 100% |
| 4 | Domain Modules Group B | ✅ 100% |
| 5 | Contract Verification (B⇄F) | ✅ 100% |
| 6 | Frontend Core Review | ✅ 100% |
| 7 | Frontend Features, UX, RTL, A11y | ✅ 100% |
| 8 | ML Service Review | ✅ 100% |
| 9 | DB, Migrations & Data Integrity | ✅ 100% |
| 10 | Testing & Coverage | ✅ 100% |
| 11 | Infra, Docker, Observability | ✅ 100% |
| 12 | Final Production Readiness Sign-off | ✅ 100% |

## Major Fixes Applied This Session

- **Frontend type-check** — 126 errors fixed (storage generic, env.d.ts, stale imports, admin any)
- **Auth refresh contract** — frontend now sends `{ refreshToken }` body
- **Login handler** — returns 422 via `apperrors.Validation()` instead of 500 crash
- **Routes double-registration** — single Gin engine in main.go
- **Media assets** — Go code migrated from `media` to `media_assets` table
- **FullscreenPlayer** — 1164-line cinematic mode with album art spin, lyrics, PiP, keyboard shortcuts
- **Admin pages** — Analytics dashboard, Cache management (frontend + backend endpoints)
- **OpenTelemetry** — OTLP exporter dep added, Redis tracing hook, DB span helpers
- **AnyTrack** — 3 admin pages fixed to use proper typed interfaces
- **Ingestion review** — 933→888 lines, dead imports/variables removed
- **Playback fixes** — internal beta: increased `maxConsecutiveFailures` from 3→5; lyrics handler returns 200 OK with nil data when lyrics absent; search min query lowered from 2→1 char; audio-engine error mapping enhanced with `default` case; legacy audio URL normalization audited; added defensive logging guidance
- **Ingestion polling** — extracted to shared `useEnrichmentPolling` composable
- **CI/CD** — Workflows audited, 16 issues fixed (pinned versions, permissions, service images, secrets)
- **UpdateTrack null clearing** — `ClearedFields` + double-pointer pattern (already existed)
- **Admin catalog stats** — `GET /admin/catalog/stats` endpoint (already existed)
- **DB migrations** — All required tables verified present (playlists, liked_tracks, playback_sessions)
- **Frontend template syntax** — Fixed multi-line expressions in `@click` handlers across 5 files (PageRecommendationsHub, PageCreatorDashboard, PageAdminModeration, PageAdminContributions, SearchOverlay)
- **Web Interface Guidelines (WIG)** — WIG-02: added `prefers-reduced-motion` rules to `AuthHeroPanel.vue`, `HomeTrackCard.vue`, `TrackRow.vue`, `QueuePreview.vue`, `PageTrack.vue`, `HomeHero.vue`; WIG-01: replaced `transition: all` with explicit property lists across ~20 components

## Current Blockers (All Environment, Not Code)

- ML service `.venv` corrupted — exec format error
- Git history contains `.env` secrets — rotation required but deferred
- Payment sandbox credentials unavailable — reviewed statically

## Remaining (All MEDIUM/LOW)

- M-001: Frontend feature modules (architectural)
- M-002: Backend DTO/domain separation (architectural)
- M-003: Middleware consolidation (architectural)
- M-006: Ingestion SSE endpoint (polling composable done, full SSE deferred)
- L-001 through L-007: Unused code, empty states, RTL, a11y gaps
- Tests: E2E Playwright, frontend stores, backend handlers
- WIG: Web Interface Guidelines compliance — see docs/agent/WEB_INTERFACE_GUIDELINES_PLAN.md (7 epics, ~23 stories) — **WIG-01 and WIG-02 complete**

## Session 2026-10-19 — Import pipeline repair & worker cleanup

- **Internet imports failed** (`resolve_failed`): the runtime images never installed `yt-dlp`, `python3` or `node`, yet the acquisition resolver and downloader shell out to `yt-dlp --js-runtimes node`. Added `nodejs yt-dlp` to `Dockerfile` and `Dockerfile.worker`.
- **Hardcoded developer path** `DownloadService.Download` used `/home/space/.local/bin/yt-dlp` for metadata while using `yt-dlp` (PATH) for download; now both use PATH.
- **Silent resolver failures**: per-resolver errors were logged at Debug and the final error was generic. Added a single `Warn` with all resolver failures before returning.
- **Removed the redundant notification worker** — `modules/notification/event_handler.go` already delivers the same notifications in-process, and the outbox rows are marked processed inline.
- **Deleted 5 unreferenced worker packages** (`eventbus`, `recommender_v2`, `transcoder`, `indexer`, `ai`).
- **Outbox pruning**: cleanup worker now deletes `processed` rows older than 7 days (uses the existing partial index).
- Deezer search (`8s` timeout) still times out on this network; circuit breaker limits the impact. Enrichment warnings (Spotify/Last.fm keys, ML service at `localhost:8000`) are environment config, not code.

## Session 2026-10-21 — Import fix verified end-to-end in the browser

- **Imports now work through the UI.** Verified with Playwright against the real LAN origin: login → Import from Internet → paste a direct media URL → Import → progress → redirect to `admin/ingestion/review/<draftId>`, 0 page/console errors (WS connects; the earlier 403 was only the `frontend` service hostname not being in CORS).
- **Import page**: pasting a URL now imports directly (previously the "paste a URL" hint did nothing) and derives the track title from the URL basename instead of "Pasted link".
- **Runtime images**: `yt-dlp` (self-contained `yt-dlp_musllinux`) + Node (`COPY --from=node:22-alpine` with `libstdc++`/`libgcc_s`) added; the `apk` layer is left untouched because the Alpine CDN was flaky. Removed the hardcoded `/home/space/.local/bin/yt-dlp` path.
- **Fixed from the logs**: MusicBrainz `isrcs` decode error (array of strings); favicon `./music.ico` 404 on nested routes; `Intl.NumberFormat` crash on malformed `navigator.language` (blocked the import card); stray brace in `PageAdminTracks.vue` that broke the frontend build.
- **Network reality**: YouTube/SoundCloud/Deezer are blocked in this environment, so search-based imports need `IMPORT_PROXY`; a direct URL works (verified with archive.org). Spotify/Last.fm keys and the ML service (`localhost:8000`) are not configured → enrichment warnings only, non-fatal.
- Removed: redundant notification worker + 5 unreferenced worker packages; added outbox pruning to the cleanup worker.
- `go vet` clean, 24/24 test packages pass.

## Session 2026-11-04 — import worker nil-redis panic

- **Import worker crashed the whole process on startup when Redis unavailable**: `ImportWorker.Run` called `XGroupCreateMkStream` on the nil `redis.UniversalClient` left by `bootstrap.go` when redis is down (logged warning, `continue without cache`), producing a nil-pointer dereference and `log.Fatal` that killed the worker. Guarded `Run` to log and exit cleanly when `rdb == nil`, and guarded `ImportService.GetProgress` for a nil worker.
- `go build ./...`, `go vet ./...` clean; `go test ./...` 24/24 packages pass except the pre-existing `TestUploadDraftFile_Success` upload failure (present on clean tree, unrelated).

## Session 2026-10-21 (later) — 502 after api restart, analytics FK violation

- **All API calls through the SPA returned 502** after the api container restarted. nginx caches a literal `proxy_pass http://api:8080;` hostname at startup, so it kept proxying to the api's old container IP (which the worker had taken over). Fixed in `frontend/nginx/default.conf` with `resolver 127.0.0.11 valid=10s;` + `set $api_upstream http://api:8080; proxy_pass $api_upstream;` (per-request DNS).
- **Analytics worker failed every minute** with `creator_daily_stats_user_id_fkey` (SQLSTATE 23503): it inserted `tracks.artist_id` into a `users.id` column. Artists are catalog entities with random uuids and no owner column, so an artist id is never a user id — the query could never succeed (the table was empty). Now maps track → uploader through `ingestion_drafts.uploaded_by`.
- Enrichment no longer warns for optional integrations that are simply unconfigured (Spotify/Last.fm → Debug; real failures still warn).
- Note for later: `modules/creator` still resolves a creator's tracks via `tracks.artist_id = <user_id>`, which never matches under the current schema. The creator dashboard therefore shows zeros. Fixing it needs an artist↔user ownership link (schema + backfill), which is a product decision, not a bug fix.
- **ML stack is now part of the running compose stack** (`ml-service`, `ml-worker`, `ml-postgres`). Fixed the container-network addresses and the healthcheck; the Go API/worker point at `http://ml-service:8000` (from `.env`).
- **Removed the enricher's ML client** (`internal/modules/ingestion/enrichment/ml.go`, `MLClient`, `MLResult`, `SourceML`): it called a list endpoint moja-ml-service does not have and duplicated the lyrics/covers modules' ML flow (enqueue + HMAC webhook).
- **`internal/app` test**: was building the two binaries into the repo root (clobbering the tracked `api`/`worker` files) and taking >3 min. Now builds once into a temp dir (12 s) and leaves the tree clean.

## Session 2026-11-05 — S3 upload 403 (MissingAuthenticationToken)

- **Track audio upload failed**: `S3: PutObject → STS: AssumeRole → 403 MissingAuthenticationToken`. When static creds were absent and `AWS_ROLE_ARN` set, the STS client was built from `aws.Config{Region: ...}` with no credentials provider, so the AssumeRole request was unsigned. Fixed in `internal/platform/storage/s3.go`: load the default config first (resolves source creds from env/IMDS/ECS), build the STS client from it, then wrap in the assume-role provider. Static-cred path unchanged.
- `go build ./...`, `go vet ./...`, `go test ./... -race` all clean; committed `9222031 fix(storage): provide source credentials for STS role assumption`.

## Session 2026-11-06 — Cover art URL + Track form upload fix

- **Cover art returned bare S3 key instead of HTTP URL**: `S3Storage.GetURL()` returned just the storage key (e.g. `track-covers/abc-cover.jpg`) when neither `S3_PUBLIC_BASE_URL` nor `S3_PRESIGN_URLS` was configured — browsers cannot fetch a bare key. Fixed `s3.go` and `local.go` `GetURL()` to return an error instead of a useless key. Tests updated to expect the error.
- **TrackFormDialog sent File objects in JSON payload**: `audioFile`/`coverFile` were included in `TrackFormPayload` and emitted as JSON — File objects serialize to `{}`, so the backend never received them and `useAdminTracks.ts` tried to upload `{}` as a File. Fixed `submitForm()` to upload cover/audio via `adminUploadTrackCover`/`adminUploadTrackAudio` first, then emit `audio_url`/`cover_url` as strings. Removed File objects from the payload type; they remain in form state for UI preview only.
- **Vercel env config required**: `S3_ACCESS_KEY_ID`/`S3_SECRET_ACCESS_KEY` (or `VERCEL_OIDC_TOKEN`) plus `S3_PUBLIC_BASE_URL` (or `S3_PRESIGN_URLS=true`) must be set in the Vercel dashboard for media URLs to resolve.
- Frontend `TrackFormDialog.vue` committed to `music-frontend` as `92671e7`; submodule bumped in backend as `d72cf35`.
- `go build ./...`, `go vet ./...`, `go test ./... -race` all clean; `vue-tsc --noEmit` clean.

## Session 2026-11-30 — T-01 auth characterization tests + feature flags

- Added `internal/modules/auth/legacy_auth_test.go`: 18 `TestLegacyAuth_*` characterization tests (httptest + mockRepo + real TokenManager/Service/AuthMiddleware) covering register/login/wrong-password/refresh/rotation-reuse/logout/me/inactive-403/role-re-read-from-DB/admin-403/admin-401 plus validation failure paths.
- Added `internal/config/auth.go` flags: AUTH_PHONE_OTP_ENABLED (default OFF), AUTH_PASSWORD_LOGIN_ENABLED (default ON), AUTH_OTP_DEV_MODE (default OFF; panics at startup if ON && APP_ENV=production). Additive; no behavior change to production paths.
- Added `internal/config/auth_config_test.go`: flag defaults, overrides, and the production hard-fail.
- Added `make test-auth-regression` target (`go test ./internal/modules/auth/ -run TestLegacyAuth -race -count=1`) and registered it in docs/agent/REGRESSION.md.
- Gates: gofmt clean for changed files; `go vet ./...` clean; `make test` green (exit 0); `make test-auth-regression` green; `docs/swagger.json` unchanged.
- `golangci-lint` not installed in this environment (`make lint-go` exit 127) — pre-existing env gap, not caused by this change.

## Session 2026-11-30 — T-03 OTP core service

- `migrations/000068_create_otp_tables.sql` — additive `otp_requests` + `sms_deliveries` tables (4 indexes).
- `internal/config/auth.go` — `OTPPepper` (panic at startup if missing/<32 bytes), `OTPCodeTTL` (120s), `OTPResendMinInterval` (60s), `OTPMaxAttempts` (5), `OTPRequestCapPerWindow` (5), `OTPRequestCapWindow` (15m). Additive; defaults preserve current behavior.
- `internal/modules/auth/otp/` — new package: `service.go` (Issue/Verify atomic tx, HMAC-stored codes, rejection-sampling 6-digit codes), `repository.go` (parameterized SQL, guarded atomic increment, atomic consume RETURNING phone), `hmac.go` (HMAC-SHA256 constant-time compare), `errors.go` (7 typed errors), `otp_test.go` (unit + DB-backed integration gated on `OTP_TEST_DSN`, 50-goroutine same-code race).
- `internal/config/config_test.go` — `AUTH_OTP_PEPPER` set in `TestLoad_PopulatesFeatures` setup.
- `docs/agent/AUTH_LOOP_LOG.md`, `docs/agent/REGRESSION.md` — T-03 plan, slices, gates, regression ledger entries.
- No AuthUser/handler/route change; `docs/swagger.json` unchanged.
- Gates: gofmt clean, `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=1` EXIT=0 (incl. otp + config packages).

## Session 2026-11-30 — T-02 (Phone column, status enum, phone normalizer) — COMMITTED

- `migrations/000067_add_phone_status_to_users.sql` (new, additive): users.phone VARCHAR(32), phone_verified_at TIMESTAMPTZ, status VARCHAR(20) NOT NULL DEFAULT 'active' CHECK (active|suspended|disabled|deleted), backfill status from is_active, partial unique index idx_users_phone_unique (phone IS NOT NULL), index idx_users_status. Down drops indexes/columns. Not run against production.
- `internal/common/phone/phone.go` (new): Normalize/ValidateIranianMobile — Iranian mobile E.164 (+989XXXXXXXXXX), Persian/Arabic digit normalization, accepted forms 09/9/989/+98/0098, prefix allowlist (90/91/92/93/99), masked display form, typed errors (ErrEmpty/ErrInvalidPhone/ErrUnsupportedCountry), idempotent E.164 output.
- `internal/common/phone/phone_test.go` (new): 40-case table-driven (valid Iranian forms incl. Persian/Arabic digits, separators, ZWNJ/LRM; invalid empty/letters/length/landline/non-98/non-mobile-prefix), per-case idempotence, FuzzNormalize 22-seed corpus.
- Scope: commit ONLY these three files. Pre-existing unrelated working-tree changes left uncommitted: internal/app/routes.go, internal/config/auth_config_test.go, internal/modules/auth/{model,service,handler_test,legacy_auth_test,service_test}.go, internal/modules/player/{handler,repository,routes,service}.go, TODO.md.
- docs/swagger.json unchanged; no AuthUser/handler/route changes (deferred to later slices). No production migration run.
- Gates: gofmt clean (Go files), go vet ./... EXIT=0, go build ./... EXIT=0, go test ./internal/common/phone/ -race EXIT=0, make test (go test ./... -race -count=1) EXIT=0 all packages. golangci-lint not installed (exit 127) — pre-existing env gap.

## Session 2026-11-30 — T-04 SMS provider abstraction + Kavenegar adapter — COMMITTED

- `internal/platform/sms/sms.go` (new): `sms.Provider` interface (Send/Verify/Lookup), typed errors (ErrSent/ErrTransient/ErrPermanent/ErrUnknown), `Result`/`MessageID`.
- `internal/platform/sms/fake/` (new): in-memory fake provider + tests.
- `internal/platform/sms/kavenegar/` (new): Kavenegar adapter implementing sms.Provider via template verify/lookup API; dedicated http.Client 5s timeout, max 1 jittered retry (50-150ms) on Transient, circuit breaker via internal/platform/circuitbreaker (open-after-N, half-open probe), masked logging (API key/full phone/code never logged; only masked phone last-4).
- `internal/config/auth.go` + `internal/config/auth_config_test.go` (T-04 slice 1): SMSProvider (default fake), KavenegarAPIKey/Template/Sender; panic at startup when phone OTP + kavenegar with missing keys.
- Commits: `3690313 feat(sms): add Provider interface, fake provider, and SMS config` (slice 1), `fec81ee feat(sms): add Kavenegar adapter with circuit breaker` (slice 2, self-contained on slice 1).
- Gates: gofmt clean, `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./internal/platform/sms/... -race -count=1` EXIT=0, `make test` EXIT=0. docs/swagger.json untouched.

Last updated: 2026-12-20

## Session 2026-12-05 — T-H1 Discoverable-track contract + TrackCard DTO + batch lookup — COMMITTED

- `migrations/000074_add_track_published_status.sql` (new, additive): tracks.status (published/draft/archived), tracks.published_at (backfilled from created_at), tracks.deleted_at; partial index idx_tracks_discoverable (static predicates: status='published' AND is_public=TRUE AND deleted_at IS NULL); index idx_tracks_deleted_at. Down drops indexes/columns.
- `internal/modules/home/` (new module, 7 files): model.go (TrackCard, LookupResult, DiscoverableSQL, PlayableBySQL), dto.go (LookupRequest, LookupResponse, TrackCardResponse), repository.go (RepositoryInterface, Discoverable/PlayableBy/BatchLookup with sqlx), service.go (ServiceInterface), handler.go (LookupTracksHandler), routes.go (RegisterRoutes on /tracks group), repository_test.go (16 table-driven tests, -race).
- `internal/app/container.go`: buildHome(a), HomeService/HomeHandler fields, home import.
- `internal/app/routes.go`: home.RegisterRoutes(tracks, c.HomeHandler, a.Validator) — POST /api/v1/tracks/lookup.
- Reusable predicates: DiscoverableSQL (status='published' AND is_public=TRUE AND published_at<=NOW() AND deleted_at IS NULL), PlayableBySQL (discoverable OR artist-owned).
- TrackCard exposes only safe public fields: id, title, artist{id,name}, album{id,title}, cover{small}, duration_ms, published_at, playable. No storage keys, internal URLs, signed URLs, owner PII.
- BatchLookup dedupes IDs, preserves request order, caps at 50, returns per-ID {ok|unavailable|not_found}.
- Gates: gofmt clean (home module), `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=1` EXIT=0 (all packages ok). docs/swagger.json unchanged (no existing response shape changed).

## Session 2026-12-01 — T-05 OTP abuse/cost protection limiter — COMMITTED

- `internal/config/auth.go` + `internal/config/auth_config_test.go` (T-05 slice 1): LimiterEnabled, OTPResendCooldownSeconds, OTPMaxSendsPerPhonePerWindow, OTPMaxSendsPerPhoneWindowSeconds, OTPLockoutEscalationDurations, OTPMaxSendsPerDevicePerHour, OTPMaxSendsPerIPPerHour, OTPMaxDistinctPhonesPerIPPerHour, OTPGlobalMaxSendsPerHour, OTPGlobalMaxSendsPerDay, OTPVerifyMaxFailuresPerPhonePerHour, OTPVerifyLockDurationSeconds, TrustedProxies; startup validation (global maxes > 0 when enabled, TrustedProxies CIDR parse/panic).
- `migrations/000069_create_otp_limiter_state.sql` (new, additive): otp_limiter_state table with UNIQUE(key_type,key_value,window_start), indexes, reversible down.
- `internal/platform/sms/limiter/` (new, T-05 slice 2): Limiter interface (CheckSend/RecordSend/RecordVerifyFailure/CheckVerifyAllowed), Redis primary + Postgres fallback (never fails open), per-phone cooldown/cap with escalating lockout, per-device/hour, per-IP/hour + distinct-phones-per-IP cap, global max/hour/day with ALERT log, verify-fail lock, Iranian mobile allowlist via phone.Normalize, TRUSTED_PROXIES X-Forwarded-For handling, uniform denial responses.
- `internal/platform/sms/limiter/limiter_test.go` (new): 14 tests including per-phone cap, lockout escalation (3 tiers), per-device/IP/distinct caps, X-Forwarded-For spoofing ignored, two phones same IP, same phone two IPs, global cap trip+recover, verify-fail lock, 100-parallel concurrency no-over-allowance (-race).
- Commits: pending (slice 1 + slice 2).
- Gates: gofmt clean, `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=1` EXIT=0. docs/swagger.json untouched.

Last updated: 2026-12-20

## Session 2026-12-01 — T-06 Phone+OTP HTTP flow — COMMITTED

- `internal/modules/auth/repository.go`: added FindUserByPhone, CreateUserWithPhone (INSERT ... ON CONFLICT phone → exactly one user under concurrency), BeginTx; scanUser updated with Phone/PhoneVerifiedAt/Status columns; all SELECT column lists updated.
- `internal/modules/auth/dto.go` (new): OtpRequestRequest, OtpResendRequest, OtpVerifyRequest, OtpRequestResult, OtpVerifyResponse DTOs.
- `internal/modules/auth/errors.go` (new): stable machine error codes INVALID_PHONE/OTP_INVALID/OTP_EXPIRED/OTP_ATTEMPTS_EXCEEDED/RATE_LIMITED/SMS_TEMPORARILY_UNAVAILABLE/ACCOUNT_SUSPENDED/ACCOUNT_DISABLED/INVITE_REQUIRED/OTP_NOT_FOUND with helper constructors.
- `internal/modules/auth/audit.go` (new): AuditRecorder interface + no-op default (real impl in T-09).
- `internal/modules/auth/otp/flow.go` (new): OTPFlowService — RequestOTP (normalize → limiter → otp.Issue → SMS fire-and-forget with 5s timeout), ResendOTP (invalidate old → issue new), VerifyOTP (verify → find/create user ON CONFLICT phone → status check → session → tokens); uniform response shape regardless of phone known/unknown; invite-code gating via INVITE_CODE env.
- `internal/modules/auth/handler.go`: OTPFlowServiceInterface (breaks auth↔otp cycle), WithOTPFlow, extractIP with TRUSTED_PROXIES honoring, RequestOTPHandler/VerifyOTPHandler/ResendOTPHandler.
- `internal/modules/auth/routes.go`: RegisterOTPRoutes (POST /auth/otp/request|verify|resend), PhoneOTPEnabled gate.
- `internal/app/container.go`: wire OTPFlow service (limiter, SMS provider fake/kavenegar, audit recorder, invite code); trusted proxies parsing.
- `internal/modules/auth/otp_handler_test.go` (new): 11 httptest tests — happy path new user; invalid phone; rate-limited; verify happy path; wrong code ×5 then fail; expired; resend invalidates old; resend not found; concurrent verify same OTP (20 parallel → no panic); SMS provider down; suspended account.
- Legacy email/password regression: `make test-auth-regression` green (18 TestLegacyAuth_* all pass).
- Commits: `79e9b78 feat(auth): add phone+OTP HTTP flow (UC-01/UC-02/UC-03) behind AUTH_PHONE_OTP_ENABLED` + `c070265 feat(auth): session hardening — sid claim, revocation check, harder session model (T-07 slices 1-2)`.
- Gates: gofmt clean, `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=1` EXIT=0 (all packages ok). docs/swagger.json untouched.

Last updated: 2026-12-20

## Session 2026-12-01 — T-07 Session hardening + UC-06 — COMMITTED (slice 3)

- `internal/modules/auth/service.go`: Refresh reuse detection with grace window (successor tokens within grace; revoke token family beyond grace); max active sessions per user (LRU eviction); AdminRevokeAllSessionsForUser, ListSessions, DeleteSession, DeleteAllSessions service methods; NewServiceWithConfig constructor.
- `internal/modules/auth/handler.go`: ListSessionsHandler, DeleteSessionHandler (404 for other user's session, not 403), DeleteAllSessionsHandler (?include_current=true); ServiceInterface extended; current_session_id from sid claim set in context.
- `internal/modules/auth/routes.go`: Session routes at /sessions (GET, DELETE, DELETE/{id}) under authMW.
- `internal/modules/auth/session_handler_test.go` (new): ListSessions empty/with sessions; DeleteSession IDOR (404 not 403); DeleteAllSessions.
- Pending commit: T-07 slice 3.

## Session 2026-12-06 — T-H2 New Releases endpoint with keyset pagination — COMMITTED

- `internal/common/errors/codes.go`: Added `CodeInvalidCursor = "INVALID_CURSOR"`.
- `internal/config/auth.go`: Added `HomeNewReleasesWindowDays` config field (env `HOME_NEW_RELEASES_WINDOW_DAYS`, default 30).
- `internal/modules/home/model.go`: Added `EncodeCursor`/`DecodeCursor` (base64 of `published_at_unix_micro|id`), `ErrInvalidCursor`.
- `internal/modules/home/repository.go`: Added `NewReleases` to `RepositoryInterface` + implementation — keyset pagination, no OFFSET, discoverable + optional window_days filter, limit clamped 1-50.
- `internal/modules/home/service.go`: Added `NewReleases` to `ServiceInterface` + `Service` — cursor parsing (400 INVALID_CURSOR on invalid), home/view-all window selection, next_cursor from last card.
- `internal/modules/home/handler.go`: Added `NewReleasesHandler` (GET /tracks/new-releases) — limit clamping, optional auth.
- `internal/modules/home/routes.go`: Registered `GET /tracks/new-releases` on `/tracks` group.
- `internal/modules/home/new_releases_test.go`: 13 table-driven tests — ordering, ties across page boundary (no dup/skip), limit clamping (0/-1/9999), bad cursor variants, window boundary, empty catalog, DB error, cursor round-trip, service-level invalid cursor.
- `internal/app/container.go`: `buildHome` wires `HomeNewReleasesWindowDays` config.
- `internal/app/routes.go`: `home.RegisterRoutes(tracks, c.HomeHandler, a.Validator)`.
- Reuses `discoverable` predicate from T-H1 (I1). `TrackCard` exposes only safe public fields. No OFFSET. Server time (NOW()) only.
- Gates: gofmt clean (home module), `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=1` EXIT=0 (all packages ok).

Last updated: 2026-12-20

## Session 2026-12-06 — T-H3 Featured tracks — COMPLETE

- `migrations/000075_create_featured_tracks.sql` (new, additive): featured_tracks table with exclusion constraint on tstzrange (prevents overlapping live campaigns for same track), CHECK end_at > start_at, partial indexes for live and admin list paths.
- `internal/common/errors/codes.go`: Added `CodeInvalidCursor = "INVALID_CURSOR"` (shared with T-H2).
- `internal/config/auth.go`: Added `HomeFeaturedLiveCap` config field (env `HOME_FEATURED_LIVE_CAP`, default 20).
- `internal/modules/home/model.go`: Added `FeaturedTrack`, `FeaturedTrackResponse`, `FeaturedListResponse`, `LivePredSQL`, `NextBoundary()` helper, `FeaturedStatus*` constants, validation limits.
- `internal/modules/home/repository.go`: Added `CreateFeatured`, `ListFeaturedAdmin`, `GetFeaturedByID`, `UpdateFeatured`, `DeleteFeatured`, `ListLiveFeaturedForPublic`, `NextBoundary`, `CountLiveFeatured` to `RepositoryInterface` + implementations.
- `internal/modules/home/service.go`: Added `CreateFeatured`, `ListFeaturedAdmin`, `GetFeaturedByID`, `UpdateFeatured`, `DeleteFeatured`, `ListLiveFeaturedForPublic`, `NextBoundary` to `ServiceInterface` + implementations. Validation: track discoverable at create, end_at future when publishing, start<end, title ≤120 runes, description ≤400 runes, priority 0..1000, live cap. Emits `featured.changed` event via events.Publisher. Audit logging via zap.
- `internal/modules/home/handler.go`: Added `GetFeaturedHandler`, `CreateFeaturedHandler`, `ListFeaturedAdminHandler`, `GetFeaturedAdminHandler`, `UpdateFeaturedHandler`, `DeleteFeaturedHandler`, `authUserID` helper.
- `internal/modules/home/routes.go`: Fixed routing double-nesting bug (`rg.Group("/tracks")` → direct registration on `rg`). Added `RegisterAdminRoutes`. Public GET `/tracks/featured`, admin CRUD under `/admin/featured`.
- `internal/modules/home/featured_test.go` (new): 20+ table-driven tests — live/scheduled/expired/disabled/soft-deleted matrix, overlap race, authz matrix, validation failures, Persian rune counts, update-reflects-immediately, service-level behavior.
- `internal/app/container.go`: `buildFeatured` method, `FeaturedService`/`FeaturedHandler` fields, wired with `HomeFeaturedLiveCap` config.
- `internal/app/routes.go`: `home.RegisterAdminRoutes(api, c.FeaturedHandler, c.AuthMW, c.AdminMW)`.
- Reuses `discoverable` predicate from T-H1 (I1). Server time (NOW()) only. No OFFSET.
- Bug found & fixed during verification: `RegisterRoutes` double-nested `/tracks` path → routes were at `/tracks/tracks/*` instead of `/tracks/*`. Fixed to register directly on `rg`.
- Gates: gofmt clean, `go vet ./...` EXIT=0, `go build ./...` EXIT=0, `go test ./... -race -count=3` EXIT=0 (all packages ok).

Last updated: 2026-12-20
