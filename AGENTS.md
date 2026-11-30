# Muse Backend — AGENTS.md

Scope: this directory is the Go/Gin backend API (module `music`). Frontend (`frontend/`) and ML service (`moja-ml-service/`) are separate.

## Quick Facts
- Language: Go 1.25.9, module `music`
- HTTP: Gin 1.12; entrypoint `cmd/api/main.go`
- DB: PostgreSQL 17; migrations in `migrations/` (Goose)
- Cache: Redis 8; Search: OpenSearch 3.2; Storage: local or S3
- Auth: JWT HS256 (golang-jwt v5); WebSocket: gorilla/websocket
- Logging: Zap; metrics: Prometheus `/metrics`; docs: Swagger at `/swagger/*`

## Commands (run from `backend/`)
- `make dev` / `make dev-worker` — infra + run
- `make test` — `go test ./... -race -count=1`
- `make lint-go` — golangci-lint; `make fmt` — gofmt
- `make build` / `make build-all`
- `make migrate-up` / `migrate-down` / `migrate-status`
- `make infra-up` / `infra-down` / `docker-up`

## Layout
- `cmd/api`, `cmd/worker`, `cmd/migrate` — entrypoints
- `internal/app` — bootstrap, DI container, routes, lifecycle
- `internal/common` — middleware, errors, pagination, response, validation
- `internal/config` — env/config loading & validation
- `internal/modules/<name>` — domain modules (model, repository, service, handler, dto, routes, tests)
- `internal/platform` — db, redis, opensearch, storage, ws, events, etc.
- `internal/workers` — async workers; import worker lives in `modules/importcmd/worker`
- `internal/pkg/audioinfo` — audio metadata helpers
- `migrations/` — Goose SQL migrations (000001..000066)
- `scripts/` — migrate.sh, dev helpers
- `docs/` — architecture, codebase, agent state, swagger, ADRs

---

## Module Reference: Internal Modules (`internal/modules/`)

Each module follows the standard shape:
```
module/
├── model.go           # DB models, struct tags for sqlx
├── repository.go      # Data access, parameterized SQL
├── service.go         # Business logic, orchestrates repos + events
├── handler.go         # HTTP handlers, binds to service
├── dto.go             # Request/response DTOs, validation tags
├── routes.go          # Route registration (mounted in internal/app/routes.go)
└── *_test.go          # Table-driven tests with testify
```

### Module Catalog (30 modules)

#### 1. `auth` — Authentication & Authorization
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, token.go, password.go
**Tables:** users, refresh_tokens, invite_codes
**Flow:**
- Register: validate invite code → hash password (scrypt) → create user + refresh token → return access+refresh JWT
- Login: verify password → rotate refresh token (revoke old, create new) → return access+refresh JWT
- Refresh: validate refresh token → revoke → issue new pair
- Logout: revoke refresh token (no access token invalidation — stateless)
- Middleware: `auth.RequireAuth` validates JWT, sets user ID in context
**ADRs:**
- ADR-001: JWT HS256 with short-lived access (15m) + long-lived refresh (30d)
- ADR-002: Stateless access tokens; logout only revokes refresh token
- ADR-003: Phone+OTP deferred; invite-code gated registration for closed beta
**Concerns:** Refresh token rotation not atomic (service.go:124-135); no access token blocklist

#### 2. `catalog` — Music Catalog (Artists, Albums, Tracks, Genres)
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, tracks/*.go, genres/*.go, artists/*.go, albums/*.go
**Tables:** artists, albums, tracks, genres, track_artists, track_genres, album_artists
**Flow:**
- CRUD for artists/albums/tracks/genres (admin only)
- Public: list, search, get by ID, get related
- Track credits: many-to-many with roles (primary, featured, producer, writer)
- Embedding generation via ML service (async event)
**ADRs:**
- ADR-004: Separate embedding tables for vector search (migration 000045)
- ADR-005: Credits as separate table with role enum (migration 000014)
**Search:** Persian-aware normalization in `internal/modules/search/persian.go`

#### 3. `library` — User Library (Favorites, Play History)
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, favorites_repo.go
**Tables:** user_favorites, listening_history
**Flow:**
- Favorite toggle: upsert with ON CONFLICT (prevents duplicate 500)
- Play history: record on playback start; update duration/completed on end
- Infinite scroll pagination with cursor
**Concerns:** Two history tables (`listening_history` + `play_history` from migration 000065)

#### 4. `playlist` — Playlists & Collaboration
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, collab_repo.go, collab_dto.go, ws.go
**Tables:** playlists, playlist_tracks, playlist_collaborators
**Flow:**
- CRUD playlists (owner + collaborators)
- Track reorder: position collision handling with retry (repository.go:325-470)
- Collaborative editing: WebSocket sync via `ws.go`
- Public/private visibility
**Concerns:** Position collision retry logic complex; no optimistic locking

#### 5. `upload` — Track Uploads (User Content)
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** uploads, upload_parts
**Flow:**
- Preflight: check quota, validate MIME/size → return presigned S3 URLs
- Multipart upload to S3/MinIO (direct from client)
- Complete: verify parts → create track record → trigger ingestion event
- Discard: cleanup on failure
**Storage:** Switchable local/S3 via `internal/platform/storage`

#### 6. `ingestion` — Admin Catalog Ingestion Pipeline
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, extraction.go, cleanup.go, errors.go, testdata_test.go
**Tables:** ingestion_jobs, ingestion_assets, ingestion_drafts
**Flow:**
- Create job (URL or file) → status: pending
- Extract metadata (ffprobe, yt-dlp) → create draft
- Admin review: confirm/reject each draft → on confirm, create catalog entities
- Finalize: publish to catalog, generate embeddings, cleanup temp files
- Scheduled cleanup of stale jobs (worker)
**ADRs:**
- ADR-006: Multi-step review workflow (draft → confirm → finalize)
- ADR-007: Support YouTube/SoundCloud via yt-dlp + local fallback

#### 7. `player` — Playback & Streaming
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, stream.go
**Tables:** playback_sessions
**Flow:**
- `GET /stream/:trackId`: auth + authorize → 302 redirect to presigned URL (STREAM_MODE=redirect)
- Fallback: `STREAM_MODE=proxy` streams via Go (http.ServeContent + Range)
- Session tracking: create on play start, update position, close on end
- Media Session metadata endpoint
**ADRs:**
- ADR-008: Hybrid streaming — redirect (prod) / proxy (dev) — see `docs/adr/streaming-model.md`
- ADR-009: No audio bytes through API in redirect mode (1h presigned TTL)
**Security Concerns (audit):**
- Stream endpoint missing auth middleware (routes.go:7-13)
- CORS `*` on media responses (handler.go:121)
- Range/206 advertised but not fully implemented (handler.go:98-126)

#### 8. `search` — Full-Text & Vector Search
**Files:** service.go, repository.go, routes.go, handler.go, dto.go, ranking.go, persian.go, persian_test.go
**Tables:** OpenSearch indices (tracks, artists, albums)
**Flow:**
- Index sync: catalog changes → event → async index update
- Query: Persian normalization (NFKC, Arabic→Persian, strip ZWNJ/tatweel/diacritics, digit norm, lowercase, whitespace collapse)
- Ranking: BM25 + vector similarity (hybrid)
- Facets: genre, artist, year, duration
**ADRs:**
- ADR-010: OpenSearch for hybrid search (keyword + vector)
- ADR-011: Persian normalization rules centralized in `persian.go`

#### 9. `social` — Social Features (Clubs, Rooms, Stage, Discussions)
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, club_*.go, discussion_*.go, stage_*.go, room_queue.go, party_room_*.go, follow_*.go, rating_*.go, queue_engine.go, ws.go
**Tables:** clubs, club_members, club_discussions, discussion_replies, live_rooms, room_queue, party_rooms, party_participants, follows, ratings
**Flow:**
- Clubs: CRUD, join/leave, discussions (threaded)
- Live Rooms: host creates → users join → WebSocket for real-time
- Stage: raise hand → host approves → user goes live (WebRTC signaling via WS)
- Party Rooms: synchronized playback queue (queue_engine.go)
- Follows: user-to-user, ON CONFLICT for idempotency
- Ratings: track/album ratings with aggregation
**ADRs:**
- ADR-012: WebSocket for real-time (gorilla/websocket + custom hub)
- ADR-013: Stage uses WebRTC mesh (not SFU) for MVP

#### 10. `recommendation` — AI Recommendations
**Files:** service.go, repository.go, routes.go, handler.go, dto.go
**Tables:** recommendation_cache, daily_discoveries, radio_sessions
**Flow:**
- Daily Discoveries: batch job (worker) → ML service → cache
- Radio: seed track → ML service → session with skip/like feedback
- Mood Explorer: valence/energy seeds → ML recommendations
- AI Playlist Generator: natural language → structured playlist
**Integration:** Calls `moja-ml-service` via HTTP (resilient: circuit breaker, fallback to popular)

#### 11. `media` — Media Assets & Storage
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** media_assets
**Flow:**
- Upload: store file → create media_asset record → return ID
- Serve: presigned URLs (S3) or local file serve
- Variants: generate thumbnails, waveforms (async worker)
- Cleanup: orphaned asset detection

#### 12. `covers` — Cover Art Management
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** cover_art
**Flow:**
- Upload: validate image → normalize (720x720 JPEG q0.88) → store
- Serving: multiple sizes (thumb, medium, large) via CDN
- Placeholder: generated gradient for missing covers

#### 13. `lyrics` — Lyrics Management
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** lyrics, lyrics_sources
**Flow:**
- Sources: embedded (from upload), LRCLIB (auto-fetch), manual (admin)
- Sync: LRC parsing with binary search for active line
- Timing nudge: user offset persisted per track

#### 14. `subscription` — Subscriptions & Payments
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** subscriptions, subscription_plans, payment_transactions
**Flow:**
- Plans: tiered (free, pro, creator) with feature flags
- Checkout: create payment (IDPAY/Zarinpal) → webhook → activate
- Renewal: cron job checks expiring → retry logic
- Webhooks: verify signature → update status
**ADRs:**
- ADR-014: Payment gateway abstraction (IDPAY + Zarinpal)
- ADR-015: Feature flags driven by subscription tier

#### 15. `creator` — Creator Dashboard & Analytics
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** creator_stats, creator_payouts
**Flow:**
- Stats: plays, listeners, revenue (daily aggregation worker)
- Payouts: threshold-based → manual admin approval → transfer
- Track performance: per-track analytics

#### 16. `gamification` — XP, Badges, Challenges
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** user_xp, badges, user_badges, challenges, user_challenges, daily_challenges
**Flow:**
- XP events: play, upload, favorite, share, social actions
- Badges: automatic on thresholds + manual (admin)
- Challenges: daily/weekly → progress tracking → rewards (XP, badges)
- Leaderboards: global, friends, weekly

#### 17. `reputation` — User Reputation System
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** reputation_events, user_reputation
**Flow:**
- Events: quality uploads, helpful reviews, moderation actions
- Score: weighted sum → tier (Newcomer → Legend)
- Gates: upload limits, feature access by tier

#### 18. `contribution` — Community Contributions
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** contributions, contribution_votes
**Flow:**
- Submit: lyrics, metadata corrections, cover art
- Review: community voting + admin approval
- Rewards: XP, reputation, badge on acceptance

#### 19. `follow` — User Follows
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** follows
**Flow:**
- Follow/unfollow (idempotent with ON CONFLICT)
- Feed: aggregated activity from followed users
- Recommendations: "users you may know"

#### 20. `reactions` — Track/Content Reactions
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** reactions
**Flow:**
- Types: like, love, fire, sad, etc. (extensible enum)
- Toggle: upsert with ON CONFLICT
- Aggregation: counts per track, user's reactions

#### 21. `notification` — Notifications
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** notifications, notification_preferences
**Flow:**
- Types: system, social, playback, admin
- Delivery: in-app + push (WebSocket) + email (async)
- Preferences: per-type opt-out

#### 22. `moderation` — Content Moderation
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** moderation_reports, moderation_actions
**Flow:**
- Report: user reports content → queue
- Review: admin views → action (hide, warn, ban)
- Appeal: user appeals → second review

#### 23. `permissions` — RBAC & Feature Flags
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** roles, permissions, user_roles, feature_flags
**Flow:**
- Roles: admin, moderator, creator, user (hierarchical)
- Permissions: resource:action (e.g., track:delete)
- Feature flags: runtime toggles per user/role

#### 24. `queue` — Playback Queue Management
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** queue_items
**Flow:**
- Modes: sequential, shuffle (no immediate repeat), repeat (off/all/one)
- Persistence: per-user queue in DB + Redis cache
- Operations: add, remove, reorder, clear, move next

#### 25. `history` — Listening History
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** listening_history, play_history
**Flow:**
- Record: track, position, duration, completed, source
- Stats: daily/weekly/monthly summaries
- Export: GDPR-compliant data export

#### 26. `analytics` — Platform Analytics
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** analytics_events, daily_metrics
**Flow:**
- Events: page_view, play, search, upload, etc.
- Aggregation: daily rollup worker
- Dashboards: admin + creator views

#### 27. `video` — Video Content
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go, comments_*.go, event_handler.go
**Tables:** videos, video_comments
**Flow:**
- Upload: similar to tracks but video-specific processing
- Comments: threaded, reactions
- Streaming: HLS/DASH via media module
- Live: RTMP ingest → HLS output

#### 28. `ai` — AI Features
**Files:** model.go, repository.go, service.go, handler.go, dto.go, routes.go
**Tables:** ai_jobs, embeddings
**Flow:**
- Embeddings: track/artist/album vectors for search + recs
- Lyrics generation: Whisper (via ML service)
- Mood tagging: audio analysis → valence/energy
- Content moderation: AI-assisted

#### 29. `importcmd` — Bulk Import
**Files:** worker.go, model.go, repository.go, service.go
**Tables:** import_jobs
**Flow:**
- CSV/JSON import → validation → batch create
- Progress tracking via events
- Rollback on partial failure

#### 30. `health` — Health Checks
**Files:** handler.go, routes.go
**Flow:**
- `/api/v1/health`: liveness (DB, Redis, OpenSearch ping)
- `/api/v1/ready`: readiness (migrations applied, config valid)

---

## Platform Layer (`internal/platform/`)

### Database (`db/`)
- `pgx` pool + `sqlx` for struct scanning
- Migrations: Goose (embedded in `cmd/migrate`)
- Connection pool tuned for Vercel/serverless

### Redis (`redis/`)
- Client: go-redis v9
- Uses: cache, pub/sub, rate limiting, WS presence
- Keys: namespaced by module (e.g., `cache:catalog:tracks:`)

### OpenSearch (`opensearch/`)
- Client: opensearch-go v3
- Indices: tracks, artists, albums, users
- Sync: event-driven from catalog changes

### Storage (`storage/`)
- Interface: `StorageProvider` (GetObject, PutObject, GetObjectRange, PresignURL)
- Implementations: LocalFS, S3 (AWS SDK v2 / MinIO)
- Config: `STORAGE_PROVIDER=local|s3`

### WebSocket (`ws/`)
- Hub: connection registry per user
- Presence: online/offline, typing indicators
- Rooms: channel-based broadcast

### Events (`events/`)
- In-process bus: `events.Bus` (pub/sub)
- Transactional outbox: `outbox` table → relay worker → external consumers
- Critical events: track.created, user.registered, payment.completed

---

## Configuration (`internal/config/`)

Each config file owns a domain:
- `app.go` — APP_ENV, APP_HOST, APP_PORT, PORT (Vercel)
- `auth.go` — JWT secrets, token TTLs, password cost
- `db.go` — DATABASE_SOURCE, pool sizes
- `redis.go` — REDIS_ADDR, PASSWORD, DB
- `opensearch.go` — endpoint, auth
- `storage.go` — provider, S3/MinIO creds, local base dir
- `features.go` — feature flags (bool + rollout %)
- `payment.go` — IDPAY, Zarinpal keys
- `ml_service.go` — ML service URL, auth
- `cors.go` — CORS_ALLOWED_ORIGINS (exact, no wildcard)
- `sentry.go`, `log.go`, `enrichment.go`, `ai.go`, `media.go`

Validation: fail fast at startup with readable errors.

---

## ADR Index (`docs/adr/`)

| ADR | Title | Status | Date |
|-----|-------|--------|------|
| 001 | JWT HS256 Access + Refresh Tokens | Accepted | 2025-01 |
| 002 | Stateless Access Tokens | Accepted | 2025-01 |
| 003 | Invite-Code Gated Registration | Accepted | 2025-02 |
| 004 | Separate Embedding Tables | Accepted | 2025-03 |
| 005 | Track Credits Many-to-Many | Accepted | 2025-03 |
| 006 | Ingestion Multi-Step Review | Accepted | 2025-04 |
| 007 | yt-dlp for External Sources | Accepted | 2025-04 |
| 008 | Hybrid Streaming Model | Accepted | 2025-05 |
| 009 | No Audio Through API (Redirect) | Accepted | 2025-05 |
| 010 | OpenSearch Hybrid Search | Accepted | 2025-06 |
| 011 | Persian Normalization Rules | Accepted | 2025-06 |
| 012 | WebSocket for Real-Time | Accepted | 2025-07 |
| 013 | WebRTC Mesh for Stage | Accepted | 2025-07 |
| 014 | Payment Gateway Abstraction | Accepted | 2025-08 |
| 015 | Feature Flags by Subscription | Accepted | 2025-08 |

---

## Deploy

### Docker
- `Dockerfile` (ARG CMD_DIR=api|worker)
- Runtime deps: ffmpeg, yt-dlp, node (for ingestion)
- Healthcheck: `GET /api/v1/health`

### Fly.io (`fly.toml`)
- App: music-api, region: iad, internal_port: 8080
- Secrets: DATABASE_URL, REDIS_URL, JWT_ACCESS_SECRET, JWT_REFRESH_SECRET, SENTRY_DSN, CORS_ALLOWED_ORIGINS, STORAGE_LOCAL_BASE_DIR

### Railway/Render
- See `docs/deploy/`

### Vercel
- Frontend only; backend listens on `PORT` when provided

### Compose (`docker-compose.yml`)
- Services: pg, redis, migrate, api, worker, frontend
- Migrate runs `cmd/migrate` once before api/worker

### Migrations
- Never run inside HTTP request
- `cmd/migrate` embeds `migrations/` FS
- Production: `scripts/migrate.sh` against Neon (human-only)

### Environment Variables
See `.env.example`. Key vars:
- `APP_ENV`, `APP_HOST`, `APP_PORT`, `PORT` (Vercel injects)
- `DATABASE_SOURCE` / `POSTGRES_*`, `REDIS_ADDR`, `REDIS_PASSWORD`
- `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET`
- `CORS_ALLOWED_ORIGINS` (exact origins, no wildcard)
- Payment keys (`IDPAY_*`, `ZARINPAL_*`), ML/external service keys, storage keys
- Tracing/Sentry (`SENTRY_DSN`, OTLP endpoint)

---

## Security Audit (Read-Only, `docs/audit/`)

Full backend security/concurrency audit in `docs/audit/` (no source/tests/migrations modified):

- `00-summary.md` — top 15 risks ranked by severity
- `01-routes.md` — full route inventory + swagger.json diff (~130 code routes undocumented, method/path mismatches)
- `02-middleware.md` — middleware stack, JWT validation, rate limits, CORS
- `03-schema.md` — 15 audited tables, columns, PK/FK/constraints/indexes
- `04-concurrency.md` — read-modify-write audit with races
- `05-player-stream.md` — player/stream end-to-end
- `06-tests.md` — per-package coverage, zero-test modules
- `07-duplicates-and-inconsistencies.md` — duplicates, envelopes, validation gaps

**Top Risks:**
1. Stream endpoint missing auth middleware (`player/routes.go:7-13`)
2. Stateless access tokens, logout doesn't invalidate (`auth/service.go:138`)
3. `Access-Control-Allow-Origin: *` on media (`player/handler.go:121`)
4. No ingress body size limit
5. Possible duplicate active subscriptions on concurrent checkout
6. Two play-history tables (`listening_history` + `play_history`)
7. Duplicate like/follow → 500 (no `ON CONFLICT`)
8. Playlist position collisions → 500, no retry (`playlist/repository.go:325-470`)
9. Play count not atomic with history/analytics
10. Refresh token revoke+create not atomic (`auth/service.go:124-135`)
11. Swagger/code contract drift
12. Range/206 advertised but not implemented (`player/handler.go:98-126`)

---

## Working Rules
- Follow patterns in root `AGENTS.md` §5 (module shape, manual DI, events, response/errors)
- Never edit shipped migrations; add new ones
- Run `make test` + `go vet` before committing
- Persian text rules: NFKC, Arabic→Persian, strip ZWNJ/tatweel/diacritics, digit normalization, lowercase, whitespace collapse
- Keep commits small (<~200 lines), Conventional Commits

---

## Key Files Quick Reference

| Concern | File |
|---------|------|
| Route registration | `internal/app/routes.go` |
| DI wiring | `internal/app/container.go`, `bootstrap.go` |
| Config | `internal/config/*` |
| DB migrations | `migrations/*.sql` |
| Events/outbox | `internal/platform/events`, `internal/modules/...` publishers |
| Search normalization | `internal/modules/search/persian.go` |
| Media/storage | `internal/modules/media`, `internal/platform/storage` |
| Auth/JWT | `internal/modules/auth` |
| Swagger contract | `docs/swagger.json`, `docs/swagger.yaml` |
| Streaming model ADR | `docs/adr/streaming-model.md` |

---

Last updated: 2026-11-30