-- +goose Up
-- +goose StatementBegin
-- Use Case 16: Gamification ledger idempotency, rule versioning, featured badges, and leaderboard opt-out.
ALTER TABLE xp_transactions ADD COLUMN IF NOT EXISTS idempotency_key TEXT;
ALTER TABLE xp_transactions ADD COLUMN IF NOT EXISTS rule_version VARCHAR(32) NOT NULL DEFAULT 'v1';

CREATE UNIQUE INDEX IF NOT EXISTS idx_xp_transactions_idempotency
    ON xp_transactions(idempotency_key)
    WHERE idempotency_key IS NOT NULL;

ALTER TABLE users ADD COLUMN IF NOT EXISTS leaderboard_opt_out BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_user_badges_featured
    ON user_badges(user_id, is_displayed)
    WHERE is_displayed = TRUE;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_user_badges_featured;
ALTER TABLE users DROP COLUMN IF EXISTS leaderboard_opt_out;
DROP INDEX IF EXISTS idx_xp_transactions_idempotency;
ALTER TABLE xp_transactions DROP COLUMN IF EXISTS rule_version;
ALTER TABLE xp_transactions DROP COLUMN IF EXISTS idempotency_key;
-- +goose StatementEnd
