-- +goose Up

-- btree_gist enables exclusion constraints on tstzrange (prevents overlapping
-- live campaigns for the same track). Fallback documented in repository.go if
-- the extension cannot be created.
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE featured_tracks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    title VARCHAR(120),
    description VARCHAR(400),
    priority INT NOT NULL DEFAULT 0 CHECK (priority >= 0 AND priority <= 1000),
    status VARCHAR(20) NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'disabled')),
    start_at TIMESTAMPTZ NOT NULL,
    end_at TIMESTAMPTZ NOT NULL,
    created_by UUID,
    updated_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,
    CHECK (end_at > start_at)
);

-- Prevent overlapping live campaigns for the same track (status='published',
-- not soft-deleted). Exclusion constraint uses tstzrange overlap (&&) plus
-- track_id equality (=).
ALTER TABLE featured_tracks
    ADD CONSTRAINT featured_tracks_no_overlapping_live
    EXCLUDE USING gist (
        track_id WITH =,
        tstzrange(start_at, end_at, '[]') WITH &&
    ) WHERE (status = 'published' AND deleted_at IS NULL);

-- Indexes for public read path.
CREATE INDEX idx_featured_tracks_live
    ON featured_tracks (priority ASC, start_at DESC, id DESC)
    WHERE (status = 'published' AND deleted_at IS NULL);

-- Indexes for admin list path.
CREATE INDEX idx_featured_tracks_track_id ON featured_tracks (track_id);
CREATE INDEX idx_featured_tracks_status ON featured_tracks (status);
CREATE INDEX idx_featured_tracks_deleted_at ON featured_tracks (deleted_at);

-- +goose Down

DROP INDEX IF EXISTS idx_featured_tracks_deleted_at;
DROP INDEX IF EXISTS idx_featured_tracks_status;
DROP INDEX IF EXISTS idx_featured_tracks_track_id;
DROP INDEX IF EXISTS idx_featured_tracks_live;

ALTER TABLE featured_tracks DROP CONSTRAINT IF EXISTS featured_tracks_no_overlapping_live;

DROP TABLE IF EXISTS featured_tracks;

-- btree_gist is left in place (may be used by other extensions).
