#!/usr/bin/env bash
set -euo pipefail

# One-shot resumable backfill script to enqueue OpenL3 audio embedding jobs
# for all public tracks in Muse into ai-service.
#
# Usage:
#   AI_SERVICE_URL=https://ai-music.example.com \
#   ML_API_KEY=your-token \
#   API_BASE_URL=https://music-mmk31585s-projects.vercel.app/api/v1 \
#   ./backend/scripts/backfill_embeddings.sh [--dry-run] [--limit 300] [--delay-ms 150]

DRY_RUN=false
LIMIT=300
DELAY_MS=150
API_BASE_URL="${API_BASE_URL:-http://localhost:8080/api/v1}"
AI_SERVICE_URL="${AI_SERVICE_URL:-}"
ML_API_KEY="${ML_API_KEY:-}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run)
      DRY_RUN=true
      shift
      ;;
    --limit)
      LIMIT="${2:-300}"
      shift 2
      ;;
    --delay-ms)
      DELAY_MS="${2:-150}"
      shift 2
      ;;
    --api-url)
      API_BASE_URL="${2:-$API_BASE_URL}"
      shift 2
      ;;
    --ai-url)
      AI_SERVICE_URL="${2:-$AI_SERVICE_URL}"
      shift 2
      ;;
    *)
      echo "Unknown argument: $1" >&2
      exit 1
      ;;
  esac
done

if [[ "$DRY_RUN" == "false" && -z "$AI_SERVICE_URL" ]]; then
  echo "ERROR: Set AI_SERVICE_URL (or pass --ai-url) or use --dry-run." >&2
  exit 1
fi

DELAY_SEC="$(python3 -c "print(max(0, int('${DELAY_MS}')) / 1000.0)")"
TRACKS_JSON="$(curl -sf "${API_BASE_URL%/}/tracks?limit=${LIMIT}&offset=0")"

python3 - "$TRACKS_JSON" "$DRY_RUN" "$AI_SERVICE_URL" "$ML_API_KEY" "$DELAY_SEC" <<'PY'
import json
import sys
import time
import urllib.error
import urllib.request

raw_json, dry_run_str, ai_url, token, delay_str = sys.argv[1:6]
dry_run = dry_run_str == "true"
delay_sec = float(delay_str)
ai_url = ai_url.rstrip("/")

data = json.loads(raw_json)
tracks = data if isinstance(data, list) else data.get("data", data.get("items", []))
if isinstance(tracks, dict):
    tracks = tracks.get("items", tracks.get("tracks", []))

print(f"Found {len(tracks)} track(s) (dry_run={dry_run})")
ok = 0
failed = 0

for idx, t in enumerate(tracks, 1):
    track_id = t.get("id") or t.get("track_id") or ""
    title = t.get("title") or ""
    if not track_id:
        continue
    if dry_run:
        print(f"[{idx}/{len(tracks)}] DRY-RUN would enqueue {track_id} ({title})")
        ok += 1
        continue

    body = json.dumps({"track_id": track_id}).encode("utf-8")
    req = urllib.request.Request(
        f"{ai_url}/api/v1/embeddings/jobs",
        data=body,
        method="POST",
        headers={
            "Content-Type": "application/json",
            **({"Authorization": f"Bearer {token}"} if token else {}),
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            print(f"[{idx}/{len(tracks)}] {resp.status} enqueued {track_id} ({title})")
            ok += 1
    except urllib.error.HTTPError as exc:
        print(f"[{idx}/{len(tracks)}] ERROR {exc.code} {track_id}: {exc.read().decode(errors='ignore')[:160]}")
        failed += 1
    except Exception as exc:
        print(f"[{idx}/{len(tracks)}] ERROR {track_id}: {exc}")
        failed += 1

    if delay_sec > 0:
        time.sleep(delay_sec)

print(f"Done: ok={ok}, failed={failed}")
PY
