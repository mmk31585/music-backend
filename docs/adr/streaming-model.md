# ADR: Hybrid Streaming Model — Presigned Redirect (Production) / `http.ServeContent` Proxy (Local/Fallback)

**Status:** Proposed
**Date:** 2026-11-22
**Author:** Kilo (Chief Backend/Systems Engineer)
**Scope:** Media stream endpoints (`/player/tracks/:id/stream`, `/admin/player/tracks/:id/stream`, `/public/media/audio/:trackID`, `/public/media/cover/:trackID`)

## 1. Problem

The current codebase proxies audio bytes through the Go backend for all stream endpoints (`player/handler.go`, `public/media/handler.go`). This contradicts AGENTS.md §14 safety note: *"Audio bytes never stream through this API in the intended model (local files + MinIO)."*

Proxying bytes through Go causes:
- **S1/St1:** Full-object buffering into RAM (`io.ReadAll` at `player/handler.go:114,225`), OOM risk under concurrent streams, memory = file size × concurrent listeners.
- **S2:** Range requests silently wrong on S3 because `result.Body` is not seekable (`public/media/handler.go:196-201`).
- **St2:** ~100 lines of duplicated range-parsing code across `StreamTrack`, `StreamAdminTrack`, and `serveAsset`.
- **St5:** `io.Copy` ignores client disconnect / context cancellation.
- Backend egress cost for seeks that storage should handle.

AGENTS.md §13 (human-only tasks) requires a product decision on the streaming model before implementation. This ADR records that decision.

## 2. Decision

Adopt a **hybrid streaming model**:

| Environment | Driver | Mode | Behavior |
|---|---|---|---|
| Production | S3 / MinIO (private bucket) | **redirect** | `GET /stream` authenticates + authorizes, then replies **302** to a short-lived presigned URL (configurable TTL, default 1h). Go server does **not** proxy audio bytes. |
| Local dev / fallback | Local disk | **proxy** | Serve via `http.ServeContent` using a lazy `io.ReadSeeker` backed by `Storage.GetObjectRange`. Never `io.ReadAll` an audio object. |

Config flag `STREAM_MODE=redirect|proxy`. Default: `redirect` when storage supports presign (S3 with `S3_PRESIGN_URLS=true`), otherwise `proxy`.

### Why redirect in production

- Presigned URLs offload byte serving to S3/MinIO directly; Go backend only handles authz + URL generation.
- No full-object buffering in Go (eliminates S1/St1).
- Native HTTP range support from S3 (eliminates S2).
- No duplicated range parsing in Go (S3 handles ranges via `Range` header).
- Client disconnect is S3's problem, not Go's (eliminates St5 for proxy path).

### Why proxy for local/fallback

- Local disk has no presign concept; `http.ServeContent` is the standard Go pattern for ranged file serving.
- `Storage.GetObjectRange` (added in Phase 1) provides the ranged read primitive.
- `http.ServeContent` handles `Range`, `If-Range`, `If-Modified-Since`, `ETag`, `Last-Modified`, `Accept-Ranges`, `Content-Length`, `Content-Type`, and client disconnect natively.

## 3. Shared streaming package

A single shared package `internal/platform/streaming` owns all range serving:

- `RangeReadSeeker`: lazy `io.ReadSeeker`; `Seek` records offset, `Read` opens a ranged storage read via `GetObjectRange`; honors context; closes properly.
- `Serve(w, r, Source{Key, Info}, opts)`: wraps `http.ServeContent`. Sets `Content-Type` (priority: stored DB mime > Stat mime > sniff > extension), `Accept-Ranges`, `ETag`, `Last-Modified`, `X-Content-Type-Options: nosniff`, sane `Cache-Control` (no `immutable` unless URL contains content hash/version). Supports HEAD.
- All three existing range implementations (`StreamTrack`, `StreamAdminTrack`, `serveAsset`) are deleted and replaced by calls to this one helper.

## 4. Redirect handler (production)

- Keeps all existing auth checks (auth + admin/player authorization).
- Resolves storage key, checks existence via `Stat`, generates presigned GET URL (default TTL 1h, configurable `S3_PRESIGN_TTL_SECONDS`).
- Replies `302 Found` with `Location: <presigned URL>`.
- Adds a play-event hook (`TrackPlayedEvent`) so play counting does not depend on byte proxying (Phase 3).
- CORS: expose `Content-Range`, `Accept-Ranges`, `Content-Length`.

## 5. What is NOT in this ADR

- **ClamAV / antivirus:** explicitly out of scope per user input (Phase 6 uses magic-byte validation + size limits + allowlist instead).
- **Body draining on close:** explicitly out of scope per user input (Phase 1 uses `defer Close()` + context propagation instead).
- **httptest-based stream tests:** explicitly out of scope per user input (Phase 2 uses context propagation to storage reads instead).

## 6. Consequences

### Positive
- Eliminates full-object RAM buffering in Go (S1, St1).
- Eliminates S3 range bug (S2) — S3 serves ranges natively.
- Eliminates duplicated range-parsing code (St2) — one shared helper.
- Eliminates client-disconnect connection leaks in Go proxy path (St5) — S3 owns the connection in redirect mode.
- Reduces backend egress cost and CPU.

### Negative / trade-offs
- Redirect mode requires S3 presign support or public bucket; local dev must use proxy mode.
- Presigned URLs are short-lived; clients must re-fetch the playback metadata to get a fresh URL after TTL expiry.
- Play counting moves from "byte proxy saw the request" to "client hit the presigned URL" — requires a play-event hook or client-side pingback (Phase 3).
- Frontend must follow 302 redirects for audio (most `<audio>` elements and media players do this natively).

## 7. Related files

- `internal/platform/storage/storage.go` — add `GetObjectRange` + `Stat` to interface (Phase 1).
- `internal/platform/storage/s3.go` — implement `GetObjectRange`, `Stat`, typed 404 detection (Phase 1).
- `internal/platform/storage/local.go` — implement `GetObjectRange`, `Stat` (Phase 1).
- `internal/platform/streaming/` — new shared streaming package (Phase 2).
- `internal/modules/player/handler.go` — migrate `StreamTrack`, `StreamAdminTrack`, `StreamCoverTrack` to shared helper (Phase 2).
- `internal/modules/public/media/handler.go` — migrate `serveAsset` to shared helper (Phase 2).
- `internal/app/routes.go` — add `STREAM_MODE`-aware redirect route + rate limiting on public media (Phase 3/4).
- `internal/config/storage.go` — startup validation: S3 needs presign or PublicBaseURL (Phase 1).
- `AGENTS.md` — update streaming model section (final deliverable).

## 8. Decision required (human-only, AGENTS.md §13)

Confirm the hybrid redirect/proxy model and the default `STREAM_MODE`. If the user prefers pure proxy for all environments, this ADR must be revised before Phase 1.
