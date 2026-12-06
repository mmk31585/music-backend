-- +goose Up

-- Add publish lifecycle columns to tracks.
-- `status` governs the track's publish lifecycle (draft/published/archived).
-- `published_at` is the moment the track becomes discoverable (backfilled from created_at).
-- `deleted_at` enables soft-delete; tracks with a non-null deleted_at are hidden.
ALTER TABLE tracks
    ADD COLUMN IF NOT EXISTS status VARCHAR(50) NOT NULL DEFAULT 'published';
ALTER TABLE tracks
    ADD COLUMN IF NOT EXISTS published_at TIMESTAMPTZ;
ALTER TABLE tracks
    ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

-- Backfill published_at from created_at for existing rows.
UPDATE tracks SET published_at = created_at WHERE published_at IS NULL;

-- Partial index for discoverable tracks: static predicates only (no now()).
CREATE INDEX IF NOT EXISTS idx_tracks_discoverable
    ON tracks (published_at DESC, id DESC)
    WHERE status = 'published' AND is_public = TRUE AND deleted_at IS NULL;

-- Index for soft-delete lookups.
CREATE INDEX IF NOT EXISTS idx_tracks_deleted_at ON tracks (deleted_at);

-- +goose Down

DROP INDEX IF EXISTS idx_tracks_deleted_at;
DROP INDEX IF EXISTS idx_tracks_discoverable;

ALTER TABLE tracks DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE tracks DROP COLUMN IF EXISTS published_at;
ALTER TABLE tracks DROP COLUMN IF EXISTS status;
