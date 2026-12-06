-- +goose Up

-- Listening events: untrusted client-reported playback events.
-- play_session_id is the client-generated idempotency key.
-- CHECK ensures at least one of user_id / anonymous_id is set (authenticated
-- users provide user_id; guests provide anonymous_id).
CREATE TABLE listening_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    play_session_id UUID NOT NULL,
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    anonymous_id UUID,
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    event_type VARCHAR(30) NOT NULL CHECK (event_type IN ('playback_started', 'qualified_play')),
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), -- server time, never client clock
    listened_ms INT CHECK (listened_ms >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(play_session_id, event_type),
    CHECK (user_id IS NOT NULL OR anonymous_id IS NOT NULL)
);

CREATE INDEX idx_listening_events_occurred_at ON listening_events(occurred_at);
CREATE INDEX idx_listening_events_event_type_occurred_track ON listening_events(event_type, occurred_at, track_id);

-- User recent tracks: denormalized per-user most recent played tracks.
-- Replaces GROUP BY queries over raw listening_events for Recently Played.
-- PK guarantees dedupe per (user, track). Pruned to newest 200 per user by
-- retention worker (T-H4/T-H5).
CREATE TABLE user_recent_tracks (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    last_played_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, track_id)
);

CREATE INDEX idx_user_recent_tracks_user_last_played ON user_recent_tracks(user_id, last_played_at DESC);

-- +goose Down

DROP TABLE IF EXISTS user_recent_tracks;
DROP TABLE IF EXISTS listening_events;
