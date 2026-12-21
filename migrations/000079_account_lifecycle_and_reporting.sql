-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS phone_change_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    old_phone VARCHAR(32) NOT NULL,
    new_phone VARCHAR(32) NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'PENDING_CURRENT_VERIFICATION',
    current_otp_request_id VARCHAR(64),
    new_otp_request_id VARCHAR(64),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_phone_change_requests_user_status
    ON phone_change_requests(user_id, status);
CREATE INDEX IF NOT EXISTS idx_phone_change_requests_expires_at
    ON phone_change_requests(expires_at);

CREATE TABLE IF NOT EXISTS account_deletion_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status VARCHAR(32) NOT NULL DEFAULT 'PENDING_DELETION',
    reason TEXT,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    scheduled_at TIMESTAMPTZ NOT NULL,
    cancelled_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_account_deletion_requests_user_status
    ON account_deletion_requests(user_id, status);
CREATE INDEX IF NOT EXISTS idx_account_deletion_requests_status_scheduled
    ON account_deletion_requests(status, scheduled_at);

CREATE TABLE IF NOT EXISTS reports (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tracking_code VARCHAR(30) UNIQUE NOT NULL,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    report_type VARCHAR(40) NOT NULL,
    category VARCHAR(60) NOT NULL,
    subject VARCHAR(255),
    description TEXT NOT NULL,
    status VARCHAR(40) NOT NULL DEFAULT 'SUBMITTED',
    priority VARCHAR(20) NOT NULL DEFAULT 'NORMAL',
    assigned_to UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_reports_user_created
    ON reports(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_reports_filters
    ON reports(status, report_type, category);
CREATE INDEX IF NOT EXISTS idx_reports_created_at
    ON reports(created_at DESC);

CREATE TABLE IF NOT EXISTS report_targets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    report_id UUID NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    entity_type VARCHAR(30) NOT NULL,
    entity_id VARCHAR(128) NOT NULL,
    field_name VARCHAR(60),
    suggested_value TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_report_targets_report_id
    ON report_targets(report_id);
CREATE INDEX IF NOT EXISTS idx_report_targets_entity
    ON report_targets(entity_type, entity_id);

CREATE TABLE IF NOT EXISTS report_status_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    report_id UUID NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    previous_status VARCHAR(40),
    new_status VARCHAR(40) NOT NULL,
    changed_by UUID,
    public_note TEXT,
    internal_note TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_report_status_history_report_created
    ON report_status_history(report_id, created_at ASC);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS report_status_history;
DROP TABLE IF EXISTS report_targets;
DROP TABLE IF EXISTS reports;
DROP TABLE IF EXISTS account_deletion_requests;
DROP TABLE IF EXISTS phone_change_requests;

-- +goose StatementEnd
