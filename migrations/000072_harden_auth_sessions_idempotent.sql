-- +goose Up

ALTER TABLE auth_sessions
    ADD COLUMN IF NOT EXISTS device_id VARCHAR(64),
    ADD COLUMN IF NOT EXISTS device_name VARCHAR(100),
    ADD COLUMN IF NOT EXISTS platform VARCHAR(50),
    ADD COLUMN IF NOT EXISTS user_agent TEXT,
    ADD COLUMN IF NOT EXISTS ip TEXT,
    ADD COLUMN IF NOT EXISTS masked_ip TEXT,
    ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS revoked_reason VARCHAR(50),
    ADD COLUMN IF NOT EXISTS token_family_id UUID,
    ADD COLUMN IF NOT EXISTS replaced_by UUID REFERENCES auth_sessions(id);

CREATE INDEX IF NOT EXISTS idx_auth_sessions_token_family ON auth_sessions(token_family_id);
CREATE INDEX IF NOT EXISTS idx_auth_sessions_replaced_by ON auth_sessions(replaced_by);
CREATE INDEX IF NOT EXISTS idx_auth_sessions_last_used_at ON auth_sessions(last_used_at);

-- +goose Down

DROP INDEX IF EXISTS idx_auth_sessions_token_family;
DROP INDEX IF EXISTS idx_auth_sessions_replaced_by;
DROP INDEX IF EXISTS idx_auth_sessions_last_used_at;

ALTER TABLE auth_sessions
    DROP COLUMN IF EXISTS device_id,
    DROP COLUMN IF EXISTS device_name,
    DROP COLUMN IF EXISTS platform,
    DROP COLUMN IF EXISTS user_agent,
    DROP COLUMN IF EXISTS ip,
    DROP COLUMN IF EXISTS masked_ip,
    DROP COLUMN IF EXISTS last_used_at,
    DROP COLUMN IF EXISTS revoked_reason,
    DROP COLUMN IF EXISTS token_family_id,
    DROP COLUMN IF EXISTS replaced_by;
