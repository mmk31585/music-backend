-- +goose Up
-- +goose StatementBegin

-- Phone column (nullable for legacy rows; uniqueness enforced only when set).
ALTER TABLE users
    ADD COLUMN phone VARCHAR(32);

ALTER TABLE users
    ADD COLUMN phone_verified_at TIMESTAMPTZ;

-- email / password_hash become nullable (phone-OTP auth path may not have them).
ALTER TABLE users
    ALTER COLUMN email DROP NOT NULL;

ALTER TABLE users
    ALTER COLUMN password_hash DROP NOT NULL;

-- Status replaces is_active as the source of truth; is_active kept in sync by app code.
ALTER TABLE users
    ADD COLUMN status VARCHAR(20) NOT NULL DEFAULT 'active'
        CHECK (status IN ('active','suspended','disabled','deleted'));

-- Backfill status from existing is_active flag.
UPDATE users
    SET status = 'active'
    WHERE is_active;

UPDATE users
    SET status = 'disabled'
    WHERE NOT is_active;

-- Partial unique index: only one user may have a given non-null phone.
CREATE UNIQUE INDEX idx_users_phone_unique
    ON users(phone) WHERE phone IS NOT NULL;

CREATE INDEX idx_users_status
    ON users(status);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_users_phone_unique;
DROP INDEX IF EXISTS idx_users_status;

ALTER TABLE users
    DROP COLUMN IF EXISTS status;

ALTER TABLE users
    DROP COLUMN IF EXISTS phone_verified_at;

ALTER TABLE users
    DROP COLUMN IF EXISTS phone;

-- +goose StatementEnd
