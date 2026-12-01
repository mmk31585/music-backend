-- +goose Up
-- +goose StatementBegin

CREATE TABLE otp_limiter_state (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    key_type VARCHAR NOT NULL,
    key_value VARCHAR NOT NULL,
    window_start TIMESTAMPTZ NOT NULL,
    count INT NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT otp_limiter_state_unique UNIQUE (key_type, key_value, window_start)
);

CREATE INDEX idx_otp_limiter_state_key ON otp_limiter_state(key_type, key_value);
CREATE INDEX idx_otp_limiter_state_locked_until ON otp_limiter_state(locked_until);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS otp_limiter_state;

-- +goose StatementEnd
