-- +goose Up
-- +goose StatementBegin

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'xp_transactions_source_check') THEN
        ALTER TABLE xp_transactions DROP CONSTRAINT xp_transactions_source_check;
    END IF;
END $$;

ALTER TABLE xp_transactions
    ADD CONSTRAINT xp_transactions_source_check
    CHECK (source IN (
        'stream', 'like', 'share', 'contribution', 'translation', 'login',
        'challenge_stream', 'challenge_streams', 'challenge_like', 'challenge_likes',
        'challenge_share', 'challenge_shares', 'challenge_login',
        'challenge_upload', 'challenge_contribute', 'challenge_review', 'challenge_publish',
        'upload', 'upload_published', 'contribution_accepted',
        'review', 'streak', 'badge', 'level_up',
        'co_upload', 'club_submit'
    ));

-- Deactivate old English-only expired challenges cleanly so auto-rotating Persian missions take over.
UPDATE daily_challenges
SET is_active = FALSE
WHERE valid_until < CURRENT_DATE;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE xp_transactions DROP CONSTRAINT IF EXISTS xp_transactions_source_check;

ALTER TABLE xp_transactions
    ADD CONSTRAINT xp_transactions_source_check
    CHECK (source IN (
        'stream', 'like', 'share', 'contribution', 'translation', 'login',
        'challenge_stream', 'challenge_like', 'challenge_share',
        'upload', 'upload_published', 'contribution_accepted',
        'review', 'streak', 'badge', 'level_up',
        'co_upload', 'club_submit'
    ));

-- +goose StatementEnd
