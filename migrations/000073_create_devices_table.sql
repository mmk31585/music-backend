-- +goose Up

CREATE TABLE devices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id VARCHAR(128) NOT NULL,
    session_id UUID NOT NULL REFERENCES auth_sessions(id) ON DELETE CASCADE,
    device_name VARCHAR(100),
    device_type VARCHAR(20) NOT NULL DEFAULT 'web',
    capabilities TEXT,
    last_seen_at TIMESTAMPTZ,
    online BOOLEAN NOT NULL DEFAULT false,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(user_id, device_id)
);

CREATE INDEX idx_devices_user_id ON devices(user_id);
CREATE INDEX idx_devices_device_id ON devices(device_id);
CREATE INDEX idx_devices_online ON devices(online) WHERE online = true;

-- +goose Down

DROP TABLE IF EXISTS devices;
