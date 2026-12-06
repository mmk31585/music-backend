-- +goose Up
-- +goose StatementBegin

-- anonymous_id lets us attribute events from unauthenticated users without
-- requiring (or storing) any personal identifier.
ALTER TABLE analytics_events
    ADD COLUMN IF NOT EXISTS anonymous_id UUID;

-- Expand the event_type check constraint to cover the home-page analytics
-- events in addition to the existing playback/catalog events.
ALTER TABLE analytics_events
    DROP CONSTRAINT IF EXISTS analytics_events_event_type_check;

ALTER TABLE analytics_events
    ADD CONSTRAINT analytics_events_event_type_check
    CHECK (event_type IN (
        'play',
        'pause',
        'skip',
        'completion',
        'search',
        'playlist_open',
        'home_viewed',
        'home_section_viewed',
        'track_clicked',
        'section_view_all_clicked',
        'featured_track_clicked',
        'history_track_clicked'
    ));

CREATE INDEX IF NOT EXISTS idx_analytics_events_anonymous_id
    ON analytics_events(anonymous_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE analytics_events
    DROP CONSTRAINT IF EXISTS analytics_events_event_type_check;

ALTER TABLE analytics_events
    ADD CONSTRAINT analytics_events_event_type_check
    CHECK (event_type IN (
        'play',
        'pause',
        'skip',
        'completion',
        'search',
        'playlist_open'
    ));

ALTER TABLE analytics_events
    DROP COLUMN IF EXISTS anonymous_id;

-- +goose StatementEnd
