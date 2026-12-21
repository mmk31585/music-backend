-- +goose Up

-- Create artist_top_tracks table used by catalog/artist repository
-- (ListTopTracks, ReplaceTopTracks, GetOverview).
CREATE TABLE IF NOT EXISTS artist_top_tracks (
    artist_id UUID NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
    track_id  UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    position  INT NOT NULL DEFAULT 1,
    PRIMARY KEY (artist_id, track_id)
);

CREATE INDEX IF NOT EXISTS idx_artist_top_tracks_artist_pos
    ON artist_top_tracks (artist_id, position ASC);

-- +goose Down

DROP INDEX IF EXISTS idx_artist_top_tracks_artist_pos;
DROP TABLE IF EXISTS artist_top_tracks;
