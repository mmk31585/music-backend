package gamification

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

var (
	ErrUserNotFound      = errors.New("user not found")
	ErrBadgeNotFound     = errors.New("badge not found")
	ErrChallengeNotFound = errors.New("challenge not found")
)

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetUserXP(ctx context.Context, userID string) (int64, error) {
	query := `SELECT COALESCE(SUM(amount), 0) FROM xp_transactions WHERE user_id = $1`
	var total int64
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&total)
	return total, err
}

func (r *Repository) AddXP(ctx context.Context, userID string, amount int, source string, metadata *string) (int64, error) {
	balance, _, err := r.AddXPLedger(ctx, userID, amount, source, nil, DefaultRuleVersion, metadata)
	return balance, err
}

// AddXPLedger records an XP transaction with optional idempotency key, rule version,
// and per-source daily cap enforcement. Returns (newBalance, awarded, error).
func (r *Repository) AddXPLedger(
	ctx context.Context,
	userID string,
	amount int,
	source string,
	idempotencyKey *string,
	ruleVersion string,
	metadata *string,
) (int64, bool, error) {
	if ruleVersion == "" {
		ruleVersion = DefaultRuleVersion
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("failed to begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var currentTotal int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM xp_transactions WHERE user_id = $1`, userID).Scan(&currentTotal)
	if err != nil {
		return 0, false, err
	}

	if idempotencyKey != nil && *idempotencyKey != "" {
		var exists bool
		err = tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM xp_transactions WHERE idempotency_key = $1)`,
			*idempotencyKey,
		).Scan(&exists)
		if err != nil {
			return 0, false, err
		}
		if exists {
			return currentTotal, false, nil
		}
	}

	if cap := DailyXPCapForSource(source); cap > 0 && amount > 0 {
		var todayTotal int
		err = tx.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(amount), 0) FROM xp_transactions WHERE user_id = $1 AND source = $2 AND created_at >= date_trunc('day', NOW() AT TIME ZONE 'UTC')`,
			userID, source,
		).Scan(&todayTotal)
		if err != nil {
			return 0, false, err
		}
		remaining := cap - todayTotal
		if remaining <= 0 {
			return currentTotal, false, nil
		}
		if amount > remaining {
			amount = remaining
		}
	}

	newBalance := currentTotal + int64(amount)

	res, err := tx.ExecContext(ctx,
		`INSERT INTO xp_transactions (user_id, amount, balance_after, source, rule_version, idempotency_key, metadata)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING`,
		userID, amount, newBalance, source, ruleVersion, idempotencyKey, metadata,
	)
	if err != nil {
		return 0, false, fmt.Errorf("failed to insert xp: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return currentTotal, false, nil
	}

	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return newBalance, true, nil
}

func (r *Repository) GetXPHistory(ctx context.Context, userID string, limit, offset int) ([]XPTransaction, int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM xp_transactions WHERE user_id = $1`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT id, user_id, amount, balance_after, source, COALESCE(rule_version, 'v1'), idempotency_key, metadata, created_at
		 FROM xp_transactions
		 WHERE user_id = $1
		 ORDER BY created_at DESC, id DESC
		 LIMIT $2 OFFSET $3`,
		userID, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	var items []XPTransaction
	for rows.Next() {
		var item XPTransaction
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Amount, &item.BalanceAfter,
			&item.Source, &item.RuleVersion, &item.IdempotencyKey, &item.Metadata, &item.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (r *Repository) SetFeaturedBadges(ctx context.Context, userID string, badgeIDs []string) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE user_badges SET is_displayed = FALSE WHERE user_id = $1`, userID); err != nil {
		return err
	}

	for _, badgeID := range badgeIDs {
		if _, err := tx.ExecContext(ctx,
			`UPDATE user_badges SET is_displayed = TRUE WHERE user_id = $1 AND badge_id = $2`,
			userID, badgeID,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *Repository) GetLeaderboardOptOut(ctx context.Context, userID string) (bool, error) {
	var optOut bool
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(leaderboard_opt_out, FALSE) FROM users WHERE id = $1`, userID).Scan(&optOut)
	return optOut, err
}

func (r *Repository) SetLeaderboardOptOut(ctx context.Context, userID string, optOut bool) error {
	_, err := r.db.ExecContext(ctx, `UPDATE users SET leaderboard_opt_out = $2 WHERE id = $1`, userID, optOut)
	return err
}

func (r *Repository) GetUserBadges(ctx context.Context, userID string) ([]UserBadge, error) {
	query := `
		SELECT ub.user_id, ub.badge_id, ub.earned_at, ub.is_displayed,
			b.id, b.name, COALESCE(b.description, ''), COALESCE(b.icon_url, ''), b.category, b.rarity, b.criteria, b.xp_reward, b.is_hidden
		FROM user_badges ub
		JOIN badges b ON b.id = ub.badge_id
		WHERE ub.user_id = $1
		ORDER BY ub.earned_at DESC
	`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []UserBadge
	for rows.Next() {
		var ub UserBadge
		var b Badge
		if err := rows.Scan(&ub.UserID, &ub.BadgeID, &ub.EarnedAt, &ub.IsDisplayed,
			&b.ID, &b.Name, &b.Description, &b.IconURL, &b.Category, &b.Rarity, &b.Criteria, &b.XPReward, &b.IsHidden,
		); err != nil {
			return nil, err
		}
		ub.Badge = &b
		items = append(items, ub)
	}
	return items, rows.Err()
}

func (r *Repository) AwardBadge(ctx context.Context, userID, badgeID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO user_badges (user_id, badge_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		userID, badgeID,
	)
	return err
}

func (r *Repository) GetAllBadges(ctx context.Context) ([]Badge, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, COALESCE(description, ''), COALESCE(icon_url, ''), category, rarity, criteria, xp_reward, is_hidden FROM badges ORDER BY rarity, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []Badge
	for rows.Next() {
		var b Badge
		if err := rows.Scan(&b.ID, &b.Name, &b.Description, &b.IconURL, &b.Category, &b.Rarity, &b.Criteria, &b.XPReward, &b.IsHidden); err != nil {
			return nil, err
		}
		items = append(items, b)
	}
	return items, rows.Err()
}

func (r *Repository) EnsureActiveMissions(ctx context.Context) error {
	now := time.Now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)

	weekday := int(now.Weekday())
	// Start week on Saturday (Iranian week) or Monday (ISO); Monday is fine for UTC consistency.
	daysSinceMonday := (weekday + 6) % 7
	weekStart := dayStart.AddDate(0, 0, -daysSinceMonday)
	weekEnd := weekStart.AddDate(0, 0, 7)

	for _, tpl := range DefaultMissionTemplates() {
		validFrom, validUntil := dayStart, dayEnd
		if tpl.Window == "weekly" {
			validFrom, validUntil = weekStart, weekEnd
		}

		var exists bool
		err := r.db.QueryRowContext(ctx,
			`SELECT EXISTS(
				SELECT 1 FROM daily_challenges
				WHERE title = $1 AND valid_from = $2::date AND valid_until = $3::date AND is_active = TRUE
			)`,
			tpl.Title, validFrom.Format("2006-01-02"), validUntil.Format("2006-01-02"),
		).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}

		_, err = r.db.ExecContext(ctx,
			`INSERT INTO daily_challenges (title, description, challenge_type, target_count, xp_reward, is_active, valid_from, valid_until)
			 VALUES ($1, $2, $3, $4, $5, TRUE, $6::date, $7::date)`,
			tpl.Title, tpl.Description, tpl.ChallengeType, tpl.TargetCount, tpl.XPReward,
			validFrom.Format("2006-01-02"), validUntil.Format("2006-01-02"),
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) GetCheckInStreak(ctx context.Context, userID string) (streakDays int, checkedInToday bool, err error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT (created_at AT TIME ZONE 'UTC')::date AS day
		FROM xp_transactions
		WHERE user_id = $1 AND source = 'login'
		ORDER BY day DESC
		LIMIT 60
	`, userID)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = rows.Close() }()

	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	yesterday := today.AddDate(0, 0, -1)

	var days []time.Time
	for rows.Next() {
		var d time.Time
		if err := rows.Scan(&d); err != nil {
			return 0, false, err
		}
		days = append(days, time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC))
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	if len(days) == 0 {
		return 0, false, nil
	}

	if days[0].Equal(today) {
		checkedInToday = true
	} else if !days[0].Equal(yesterday) {
		return 0, false, nil
	}

	streakDays = 1
	expected := days[0].AddDate(0, 0, -1)
	for i := 1; i < len(days); i++ {
		if days[i].Equal(expected) {
			streakDays++
			expected = expected.AddDate(0, 0, -1)
		} else if days[i].Before(expected) {
			break
		}
	}
	return streakDays, checkedInToday, nil
}

func (r *Repository) GetActiveChallenges(ctx context.Context) ([]DailyChallenge, error) {
	query := `SELECT id, title, COALESCE(description, ''), challenge_type, target_count, xp_reward, badge_reward_id, is_active, valid_from, valid_until FROM daily_challenges WHERE is_active = true AND valid_from <= NOW() AND valid_until >= NOW() ORDER BY valid_until ASC`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []DailyChallenge
	for rows.Next() {
		var c DailyChallenge
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.ChallengeType, &c.TargetCount, &c.XPReward, &c.BadgeRewardID, &c.IsActive, &c.ValidFrom, &c.ValidUntil); err != nil {
			return nil, err
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

func (r *Repository) GetUserChallenges(ctx context.Context, userID string) ([]UserChallenge, error) {
	query := `
		SELECT uc.user_id, uc.challenge_id, uc.progress, uc.is_completed, uc.completed_at,
			dc.id, dc.title, COALESCE(dc.description, ''), dc.challenge_type, dc.target_count, dc.xp_reward, dc.badge_reward_id, dc.is_active, dc.valid_from, dc.valid_until
		FROM user_challenges uc
		JOIN daily_challenges dc ON dc.id = uc.challenge_id
		WHERE uc.user_id = $1 AND dc.is_active = true AND dc.valid_from <= NOW() AND dc.valid_until >= NOW()
		ORDER BY dc.valid_until ASC
	`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []UserChallenge
	for rows.Next() {
		var uc UserChallenge
		var dc DailyChallenge
		if err := rows.Scan(&uc.UserID, &uc.ChallengeID, &uc.Progress, &uc.IsCompleted, &uc.CompletedAt,
			&dc.ID, &dc.Title, &dc.Description, &dc.ChallengeType, &dc.TargetCount, &dc.XPReward, &dc.BadgeRewardID, &dc.IsActive, &dc.ValidFrom, &dc.ValidUntil,
		); err != nil {
			return nil, err
		}
		uc.Challenge = &dc
		items = append(items, uc)
	}
	return items, rows.Err()
}

func (r *Repository) GetActiveChallengesByType(ctx context.Context, challengeType string) ([]DailyChallenge, error) {
	query := `SELECT id, title, COALESCE(description, ''), challenge_type, target_count, xp_reward, badge_reward_id, is_active, valid_from, valid_until FROM daily_challenges WHERE is_active = true AND valid_from <= NOW() AND valid_until >= NOW() AND challenge_type = $1 ORDER BY valid_until ASC`
	rows, err := r.db.QueryContext(ctx, query, challengeType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []DailyChallenge
	for rows.Next() {
		var c DailyChallenge
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.ChallengeType, &c.TargetCount, &c.XPReward, &c.BadgeRewardID, &c.IsActive, &c.ValidFrom, &c.ValidUntil); err != nil {
			return nil, err
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

func (r *Repository) IncrementChallengeProgress(ctx context.Context, userID string, challengeIDs []string) error {
	for _, challengeID := range challengeIDs {
		_, err := r.db.ExecContext(ctx, `
			INSERT INTO user_challenges (user_id, challenge_id, progress) VALUES ($1, $2, 1)
			ON CONFLICT (user_id, challenge_id) DO UPDATE SET progress = user_challenges.progress + 1
		`, userID, challengeID)
		if err != nil {
			return fmt.Errorf("failed to increment challenge progress: %w", err)
		}
	}
	return nil
}

func (r *Repository) IsChallengeCompleted(ctx context.Context, userID, challengeID string, targetCount int) (bool, error) {
	var progress int
	err := r.db.QueryRowContext(ctx,
		`SELECT progress FROM user_challenges WHERE user_id = $1 AND challenge_id = $2`,
		userID, challengeID,
	).Scan(&progress)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return progress >= targetCount, nil
}

func (r *Repository) UpsertChallengeProgress(ctx context.Context, userID, challengeID string, progress int) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO user_challenges (user_id, challenge_id, progress) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, challenge_id) DO UPDATE SET progress = GREATEST(user_challenges.progress, $3)
	`, userID, challengeID, progress)
	return err
}

func (r *Repository) CompleteChallenge(ctx context.Context, userID, challengeID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE user_challenges SET is_completed = true, completed_at = NOW() WHERE user_id = $1 AND challenge_id = $2`,
		userID, challengeID,
	)
	return err
}

func (r *Repository) GetLeaderboard(ctx context.Context, lbType string, limit int, userID string) ([]LeaderboardEntry, error) {
	var query string
	var args []any

	switch lbType {
	case "weekly", "xp_weekly":
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COALESCE(SUM(xt.amount), 0) AS score
			FROM users u
			JOIN xp_transactions xt ON xt.user_id = u.id
			WHERE xt.created_at >= NOW() - INTERVAL '7 days'
			  AND COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit}
	case "monthly", "xp_monthly":
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COALESCE(SUM(xt.amount), 0) AS score
			FROM users u
			JOIN xp_transactions xt ON xt.user_id = u.id
			WHERE xt.created_at >= NOW() - INTERVAL '30 days'
			  AND COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit}
	case "streams":
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COUNT(lh.id) AS score
			FROM users u
			JOIN listening_history lh ON lh.user_id = u.id
			WHERE lh.played_at >= NOW() - INTERVAL '7 days'
			  AND COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit}
	case "contributions":
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COUNT(c.id) AS score
			FROM users u
			JOIN contributions c ON c.contributor_id = u.id
			WHERE c.status = 'approved' AND c.created_at >= NOW() - INTERVAL '30 days'
			  AND COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit}
	case "friends":
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COALESCE(SUM(xt.amount), 0) AS score
			FROM users u
			LEFT JOIN xp_transactions xt ON xt.user_id = u.id
			WHERE u.id IN (
				SELECT followee_id FROM user_follows WHERE follower_id = $2
			)
			  AND COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit, userID}
	default:
		query = `
			SELECT u.id AS user_id, u.username, COALESCE(u.avatar_url, ''), COALESCE(SUM(xt.amount), 0) AS score
			FROM users u
			LEFT JOIN xp_transactions xt ON xt.user_id = u.id
			WHERE COALESCE(u.leaderboard_opt_out, FALSE) = FALSE
			GROUP BY u.id, u.username, u.avatar_url, u.created_at
			ORDER BY score DESC, u.created_at ASC LIMIT $1
		`
		args = []any{limit}
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var items []LeaderboardEntry
	rank := 1
	for rows.Next() {
		var e LeaderboardEntry
		if err := rows.Scan(&e.UserID, &e.Username, &e.AvatarURL, &e.Score); err != nil {
			return nil, err
		}
		e.Rank = rank
		rank++
		items = append(items, e)
	}
	return items, rows.Err()
}

func (r *Repository) GetUserRank(ctx context.Context, userID string) (int, error) {
	query := `
		SELECT COUNT(*) + 1 FROM (
			SELECT user_id, SUM(amount) as total FROM xp_transactions GROUP BY user_id HAVING SUM(amount) > (
				SELECT COALESCE(SUM(amount), 0) FROM xp_transactions WHERE user_id = $1
			)
		) ranked
	`
	var rank int
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&rank)
	if err != nil {
		return 0, err
	}
	return rank, nil
}

func (r *Repository) CheckAndAwardBadges(ctx context.Context, userID string) ([]Badge, error) {
	var newBadges []Badge

	badges, err := r.GetAllBadges(ctx)
	if err != nil {
		return nil, err
	}

	for _, badge := range badges {
		var earned bool
		err := r.db.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM user_badges WHERE user_id = $1 AND badge_id = $2)`,
			userID, badge.ID,
		).Scan(&earned)
		if err != nil || earned {
			continue
		}

		// Check criteria using raw SQL for each badge type
		var met bool
		switch badge.Name {
		case "First Stream":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 1 FROM listening_history WHERE user_id = $1`, userID).Scan(&met)
		case "Night Owl":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 100 FROM listening_history WHERE user_id = $1 AND EXTRACT(HOUR FROM played_at)::int BETWEEN 0 AND 5`, userID).Scan(&met)
		case "Explorer":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT g.id) >= 20 FROM listening_history lh JOIN tracks t ON t.id = lh.track_id JOIN track_genres tg ON tg.track_id = t.id JOIN genres g ON g.id = tg.genre_id WHERE lh.user_id = $1`, userID).Scan(&met)
		case "Marathon":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 1000 FROM listening_history WHERE user_id = $1 AND played_at >= NOW() - INTERVAL '7 days'`, userID).Scan(&met)
		case "Wordsmith":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 10 FROM contributions WHERE contributor_id = $1 AND status = 'approved' AND contribution_type = 'lyrics'`, userID).Scan(&met)
		case "Polyglot":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 5 FROM contributions WHERE contributor_id = $1 AND status = 'approved' AND contribution_type = 'translation'`, userID).Scan(&met)
		case "Curator":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 10 FROM playlists WHERE owner_id = $1`, userID).Scan(&met)
		case "Networker":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 100 FROM user_follows WHERE followee_id = $1`, userID).Scan(&met)
		case "Community Hero":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 50 FROM content_reports WHERE moderator_id = $1 AND status = 'resolved'`, userID).Scan(&met)
		case "Chart Climber":
			rank, _ := r.GetUserRank(ctx, userID)
			met = rank <= 10
		// Upload badges
		case "First Upload":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 1 FROM ingestion_drafts WHERE uploaded_by = $1 AND status = 'accepted'`, userID).Scan(&met)
		case "Prolific Uploader":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 5 FROM ingestion_drafts WHERE uploaded_by = $1 AND status = 'accepted'`, userID).Scan(&met)
		case "Upload Master":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 25 FROM ingestion_drafts WHERE uploaded_by = $1 AND status = 'accepted'`, userID).Scan(&met)
		case "Upload Legend":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 100 FROM ingestion_drafts WHERE uploaded_by = $1 AND status = 'accepted'`, userID).Scan(&met)
		// Contribution badges
		case "First Contribution":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 1 FROM contributions WHERE contributor_id = $1 AND status = 'approved'`, userID).Scan(&met)
		case "Community Helper":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 10 FROM contributions WHERE contributor_id = $1 AND status = 'approved'`, userID).Scan(&met)
		case "Community Pillar":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 50 FROM contributions WHERE contributor_id = $1 AND status = 'approved'`, userID).Scan(&met)
		// Review badges
		case "Trusted Reviewer":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 25 FROM ingestion_drafts WHERE reviewed_by = $1`, userID).Scan(&met)
		// Published badge
		case "Track Published":
			_ = r.db.QueryRowContext(ctx, `SELECT COUNT(*) >= 1 FROM tracks WHERE uploaded_by = $1`, userID).Scan(&met)
		// Streak badges
		case "7-Day Streak":
			_ = r.db.QueryRowContext(ctx, `SELECT contribution_streak_days >= 7 FROM user_reputation WHERE user_id = $1`, userID).Scan(&met)
		case "30-Day Streak":
			_ = r.db.QueryRowContext(ctx, `SELECT contribution_streak_days >= 30 FROM user_reputation WHERE user_id = $1`, userID).Scan(&met)
		// Level badges
		case "Rising Star":
			totalXP, _ := r.GetUserXP(ctx, userID)
			level, _, _, _ := CalculateLevel(totalXP)
			met = level >= 5
		case "Music Expert":
			totalXP, _ := r.GetUserXP(ctx, userID)
			level, _, _, _ := CalculateLevel(totalXP)
			met = level >= 10
		case "Music Master":
			totalXP, _ := r.GetUserXP(ctx, userID)
			level, _, _, _ := CalculateLevel(totalXP)
			met = level >= 15
		// Auto-publish badge
		case "Trusted Creator":
			_ = r.db.QueryRowContext(ctx, `SELECT auto_publish = TRUE FROM user_reputation WHERE user_id = $1`, userID).Scan(&met)
		}

		if met {
			if err := r.AwardBadge(ctx, userID, badge.ID); err == nil {
				newBadges = append(newBadges, badge)
				if badge.XPReward > 0 {
					meta := fmt.Sprintf(`{"badge_id": "%s", "badge_name": "%s"}`, badge.ID, badge.Name)
					metaPtr := &meta
					_, _ = r.AddXP(ctx, userID, badge.XPReward, "badge", metaPtr)
				}
			}
		}
	}

	return newBadges, nil
}

func (r *Repository) GetUserByID(ctx context.Context, userID string) (username, avatarURL string, err error) {
	err = r.db.QueryRowContext(ctx, `SELECT username, COALESCE(avatar_url, '') FROM users WHERE id = $1`, userID).Scan(&username, &avatarURL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrUserNotFound
	}
	return
}
