-- +goose Up
-- +goose StatementBegin

-- Add status lifecycle column for storage/DB consistency.
-- Existing rows default to 'ready' since they were created before this lifecycle.
ALTER TABLE media_assets
    ADD COLUMN IF NOT EXISTS status VARCHAR(20) NOT NULL DEFAULT 'ready';

-- Idempotency key for retried uploads (nullable, unique when set).
ALTER TABLE media_assets
    ADD COLUMN IF NOT EXISTS idempotency_key VARCHAR(255);

CREATE INDEX IF NOT EXISTS idx_media_assets_status ON media_assets(status);
CREATE INDEX IF NOT EXISTS idx_media_assets_idempotency_key ON media_assets(idempotency_key) WHERE idempotency_key IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_media_assets_idempotency_key;
DROP INDEX IF EXISTS idx_media_assets_status;

ALTER TABLE media_assets
    DROP COLUMN IF EXISTS idempotency_key;

ALTER TABLE media_assets
    DROP COLUMN IF EXISTS status;

-- +goose StatementEnd
