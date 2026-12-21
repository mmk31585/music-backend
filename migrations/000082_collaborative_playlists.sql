-- +goose Up
-- +goose StatementBegin
-- Use Case 17: Collaborative Playlists (roles, invitations, activity history, optimistic versioning, added_by).
ALTER TABLE playlists ADD COLUMN IF NOT EXISTS version INT NOT NULL DEFAULT 1;

ALTER TABLE playlist_tracks ADD COLUMN IF NOT EXISTS added_by UUID REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE playlist_collaborators ADD COLUMN IF NOT EXISTS role VARCHAR(20) NOT NULL DEFAULT 'EDITOR';
ALTER TABLE playlist_collaborators ADD COLUMN IF NOT EXISTS status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE';
ALTER TABLE playlist_collaborators ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

CREATE TABLE IF NOT EXISTS playlist_invitations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    playlist_id UUID NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    inviter_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invitee_id UUID REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT,
    role VARCHAR(20) NOT NULL DEFAULT 'EDITOR',
    status VARCHAR(20) NOT NULL DEFAULT 'INVITED',
    expires_at TIMESTAMPTZ NOT NULL DEFAULT (NOW() + INTERVAL '7 days'),
    accepted_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_playlist_invitations_playlist
    ON playlist_invitations(playlist_id, status);
CREATE INDEX IF NOT EXISTS idx_playlist_invitations_invitee
    ON playlist_invitations(invitee_id, status)
    WHERE invitee_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_playlist_invitations_active_direct
    ON playlist_invitations(playlist_id, invitee_id)
    WHERE invitee_id IS NOT NULL AND status = 'INVITED';

CREATE TABLE IF NOT EXISTS playlist_activities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    playlist_id UUID NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
    actor_id UUID REFERENCES users(id) ON DELETE SET NULL,
    action VARCHAR(64) NOT NULL,
    target_type VARCHAR(32),
    target_id TEXT,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_playlist_activities_playlist
    ON playlist_activities(playlist_id, created_at DESC, id DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_playlist_activities_playlist;
DROP TABLE IF EXISTS playlist_activities;
DROP INDEX IF EXISTS idx_playlist_invitations_active_direct;
DROP INDEX IF EXISTS idx_playlist_invitations_invitee;
DROP INDEX IF EXISTS idx_playlist_invitations_playlist;
DROP TABLE IF EXISTS playlist_invitations;
ALTER TABLE playlist_collaborators DROP COLUMN IF EXISTS updated_at;
ALTER TABLE playlist_collaborators DROP COLUMN IF EXISTS status;
ALTER TABLE playlist_collaborators DROP COLUMN IF EXISTS role;
ALTER TABLE playlist_tracks DROP COLUMN IF EXISTS added_by;
ALTER TABLE playlists DROP COLUMN IF EXISTS version;
-- +goose StatementEnd
