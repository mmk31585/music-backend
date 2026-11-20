-- +goose Up
-- Migrate play_history rows into listening_history (the canonical table),
-- then drop the redundant play_history table.
INSERT INTO listening_history (user_id, track_id, played_at, duration, completed)
SELECT user_id, track_id, played_at, duration, completed
FROM play_history
ON CONFLICT DO NOTHING;

DROP TABLE IF EXISTS play_history;

-- +goose Down
CREATE TABLE IF NOT EXISTS play_history (
    id BIGSERIAL PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    played_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    duration INTEGER,
    completed BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_play_history_user_id ON play_history(user_id);
CREATE INDEX IF NOT EXISTS idx_play_history_track_id ON play_history(track_id);
CREATE INDEX IF NOT EXISTS idx_play_history_user_played_at ON play_history(user_id, played_at DESC);

-- Cannot restore original data after drop; this is a best-effort reversal of schema only.
