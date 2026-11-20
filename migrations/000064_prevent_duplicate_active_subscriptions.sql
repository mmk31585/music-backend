-- +goose Up
CREATE UNIQUE INDEX IF NOT EXISTS idx_subscriptions_user_active ON subscriptions(user_id) WHERE status IN ('active', 'trialing', 'pending');

-- +goose Down
DROP INDEX IF EXISTS idx_subscriptions_user_active;
