-- +goose Up
-- +goose StatementBegin

CREATE TABLE otp_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    phone VARCHAR NOT NULL,
    purpose VARCHAR NOT NULL DEFAULT 'login',
    code_hmac TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    consumed_at TIMESTAMPTZ,
    invalidated_at TIMESTAMPTZ,
    device_id VARCHAR,
    ip VARCHAR,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    send_state VARCHAR NOT NULL DEFAULT 'queued'
);

CREATE INDEX idx_otp_requests_active_phone_purpose
    ON otp_requests(phone, purpose)
    WHERE consumed_at IS NULL AND invalidated_at IS NULL;

CREATE INDEX idx_otp_requests_expires_at ON otp_requests(expires_at);

CREATE TABLE sms_deliveries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    otp_request_id UUID NOT NULL REFERENCES otp_requests(id) ON DELETE CASCADE,
    provider VARCHAR NOT NULL,
    provider_message_id VARCHAR,
    state VARCHAR NOT NULL CHECK (state IN ('queued','sent','failed','unknown')),
    error_code VARCHAR,
    attempt_no INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_sms_deliveries_otp_request_id ON sms_deliveries(otp_request_id);
CREATE INDEX idx_sms_deliveries_state ON sms_deliveries(state);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS sms_deliveries;
DROP TABLE IF EXISTS otp_requests;

-- +goose StatementEnd
