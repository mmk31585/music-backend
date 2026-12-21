-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS user_onboarding_progress (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    status VARCHAR(24) NOT NULL DEFAULT 'not_started'
        CHECK (status IN ('not_started', 'in_progress', 'completed', 'skipped')),
    current_step VARCHAR(32) NOT NULL DEFAULT 'welcome',
    completed_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS user_preferences (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    discovery_style VARCHAR(24) NOT NULL DEFAULT 'balanced'
        CHECK (discovery_style IN ('familiar', 'balanced', 'experimental')),
    languages TEXT[] NOT NULL DEFAULT '{fa,en}',
    explicit_content BOOLEAN NOT NULL DEFAULT TRUE,
    new_releases BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS user_favorite_artists (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    artist_id UUID NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
    source VARCHAR(30) NOT NULL DEFAULT 'onboarding',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, artist_id)
);

CREATE INDEX IF NOT EXISTS idx_user_favorite_artists_artist_id
    ON user_favorite_artists(artist_id);

CREATE TABLE IF NOT EXISTS user_genres (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    genre_id UUID NOT NULL REFERENCES genres(id) ON DELETE CASCADE,
    source VARCHAR(30) NOT NULL DEFAULT 'onboarding',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, genre_id)
);

CREATE INDEX IF NOT EXISTS idx_user_genres_genre_id
    ON user_genres(genre_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS user_genres;
DROP TABLE IF EXISTS user_favorite_artists;
DROP TABLE IF EXISTS user_preferences;
DROP TABLE IF EXISTS user_onboarding_progress;

-- +goose StatementEnd
