package gamification

import (
	"context"
	"fmt"
	"time"
)

type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) GetProfile(ctx context.Context, userID string) (*UserProfileResponse, error) {
	username, avatarURL, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	totalXP, err := s.repo.GetUserXP(ctx, userID)
	if err != nil {
		return nil, err
	}

	level, title, titlePersian, nextLevelXP := CalculateLevel(totalXP)

	rank, err := s.repo.GetUserRank(ctx, userID)
	if err != nil {
		rank = 0
	}

	badges, err := s.repo.GetUserBadges(ctx, userID)
	if err != nil {
		badges = []UserBadge{}
	}

	challenges, err := s.repo.GetUserChallenges(ctx, userID)
	if err != nil {
		challenges = []UserChallenge{}
	}

	optOut, err := s.repo.GetLeaderboardOptOut(ctx, userID)
	if err != nil {
		optOut = false
	}

	streakDays, checkedInToday, err := s.repo.GetCheckInStreak(ctx, userID)
	if err != nil {
		streakDays = 0
		checkedInToday = false
	}

	return &UserProfileResponse{
		UserID:            userID,
		Username:          username,
		AvatarURL:         avatarURL,
		Level:             level,
		CurrentXP:         totalXP,
		NextLevelXP:       nextLevelXP,
		TotalXP:           totalXP,
		Title:             title,
		TitlePersian:      titlePersian,
		Rank:              rank,
		StreakDays:        streakDays,
		CheckedInToday:    checkedInToday,
		LeaderboardOptOut: optOut,
		Badges:            badges,
		Challenges:        challenges,
	}, nil
}

func (s *Service) AddXP(ctx context.Context, userID string, amount int, source string) (int64, error) {
	meta := fmt.Sprintf(`{"source": "%s"}`, source)
	metaPtr := &meta
	newBalance, awarded, err := s.repo.AddXPLedger(ctx, userID, amount, source, nil, DefaultRuleVersion, metaPtr)
	if err != nil {
		return 0, err
	}

	if awarded {
		_, _ = s.repo.CheckAndAwardBadges(ctx, userID)
	}

	return newBalance, nil
}

func (s *Service) AddXPWithIdempotency(
	ctx context.Context,
	userID string,
	amount int,
	source string,
	idempotencyKey string,
) (int64, bool, error) {
	meta := fmt.Sprintf(`{"source": "%s"}`, source)
	metaPtr := &meta
	var keyPtr *string
	if idempotencyKey != "" {
		keyPtr = &idempotencyKey
	}
	newBalance, awarded, err := s.repo.AddXPLedger(ctx, userID, amount, source, keyPtr, DefaultRuleVersion, metaPtr)
	if err != nil {
		return 0, false, err
	}
	if awarded {
		_, _ = s.repo.CheckAndAwardBadges(ctx, userID)
	}
	return newBalance, awarded, nil
}

func (s *Service) GetXPHistory(ctx context.Context, userID string, limit, offset int) (*XPHistoryResponse, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	items, total, err := s.repo.GetXPHistory(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []XPTransaction{}
	}
	return &XPHistoryResponse{
		Items:  items,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}, nil
}

func (s *Service) SetFeaturedBadges(ctx context.Context, userID string, badgeIDs []string) error {
	if len(badgeIDs) > MaxFeaturedBadges {
		badgeIDs = badgeIDs[:MaxFeaturedBadges]
	}
	return s.repo.SetFeaturedBadges(ctx, userID, badgeIDs)
}

func (s *Service) UpdatePreferences(ctx context.Context, userID string, optOut bool) (*GamificationPreferencesResponse, error) {
	if err := s.repo.SetLeaderboardOptOut(ctx, userID, optOut); err != nil {
		return nil, err
	}
	return &GamificationPreferencesResponse{LeaderboardOptOut: optOut}, nil
}

func (s *Service) GetBadges(ctx context.Context, userID string) ([]Badge, []UserBadge, error) {
	allBadges, err := s.repo.GetAllBadges(ctx)
	if err != nil {
		return nil, nil, err
	}

	userBadges, err := s.repo.GetUserBadges(ctx, userID)
	if err != nil {
		return nil, nil, err
	}

	return allBadges, userBadges, nil
}

func (s *Service) GetActiveChallenges(ctx context.Context, userID string) ([]DailyChallenge, []UserChallenge, error) {
	_ = s.repo.EnsureActiveMissions(ctx)

	challenges, err := s.repo.GetActiveChallenges(ctx)
	if err != nil {
		return nil, nil, err
	}

	userChallenges, err := s.repo.GetUserChallenges(ctx, userID)
	if err != nil {
		return nil, nil, err
	}

	return challenges, userChallenges, nil
}

func (s *Service) CheckIn(ctx context.Context, userID string) (*CheckInResponse, error) {
	todayKey := time.Now().UTC().Format("2006-01-02")
	idempotencyKey := fmt.Sprintf("checkin:%s:%s", userID, todayKey)

	streakBefore, alreadyCheckedIn, _ := s.repo.GetCheckInStreak(ctx, userID)
	if alreadyCheckedIn {
		totalXP, err := s.repo.GetUserXP(ctx, userID)
		if err != nil {
			return nil, err
		}
		level, _, _, _ := CalculateLevel(totalXP)
		return &CheckInResponse{
			CheckedIn:        true,
			AlreadyCheckedIn: true,
			StreakDays:       streakBefore,
			XPAwarded:        0,
			TotalXP:          totalXP,
			Level:            level,
		}, nil
	}

	newStreak := streakBefore + 1
	reward := XPForLogin + CalculateStreakBonus(newStreak)
	meta := fmt.Sprintf(`{"streak_days": %d}`, newStreak)
	newBalance, awarded, err := s.repo.AddXPLedger(ctx, userID, reward, "login", &idempotencyKey, DefaultRuleVersion, &meta)
	if err != nil {
		return nil, err
	}

	if awarded {
		_ = s.IncrementChallengeProgress(ctx, userID, "login")
		_, _ = s.repo.CheckAndAwardBadges(ctx, userID)
	}

	level, _, _, _ := CalculateLevel(newBalance)
	actualAward := 0
	if awarded {
		actualAward = reward
	}
	return &CheckInResponse{
		CheckedIn:        true,
		AlreadyCheckedIn: !awarded,
		StreakDays:       newStreak,
		XPAwarded:        actualAward,
		TotalXP:          newBalance,
		Level:            level,
	}, nil
}

func (s *Service) GetLeaderboard(ctx context.Context, lbType string, limit int, userID string) (*LeaderboardResponse, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}

	entries, err := s.repo.GetLeaderboard(ctx, lbType, limit, userID)
	if err != nil {
		return nil, err
	}

	return &LeaderboardResponse{
		Type:    lbType,
		Entries: entries,
	}, nil
}

func (s *Service) IncrementChallengeProgress(ctx context.Context, userID, challengeType string) error {
	_ = s.repo.EnsureActiveMissions(ctx)

	challenges, err := s.repo.GetActiveChallengesByType(ctx, challengeType)
	if err != nil {
		return err
	}
	if len(challenges) == 0 {
		return nil
	}

	// Exclude already-completed challenges — each event should only increment
	// and reward unfinished challenges.
	activeIDs := make([]string, 0, len(challenges))
	activeChallenges := make([]DailyChallenge, 0, len(challenges))
	for _, c := range challenges {
		done, err := s.repo.IsChallengeCompleted(ctx, userID, c.ID, c.TargetCount)
		if err != nil {
			continue
		}
		if !done {
			activeIDs = append(activeIDs, c.ID)
			activeChallenges = append(activeChallenges, c)
		}
	}
	if len(activeIDs) == 0 {
		return nil
	}

	err = s.repo.IncrementChallengeProgress(ctx, userID, activeIDs)
	if err != nil {
		return err
	}

	// Check each challenge for completion and award rewards
	for _, c := range activeChallenges {
		completed, err := s.repo.IsChallengeCompleted(ctx, userID, c.ID, c.TargetCount)
		if err != nil || !completed {
			continue
		}

		// Mark as completed
		if err := s.repo.CompleteChallenge(ctx, userID, c.ID); err != nil {
			continue
		}

		// Award challenge XP using canonical source accepted by DB CHECK constraints.
		if c.XPReward > 0 {
			meta := fmt.Sprintf(`{"challenge_id": "%s", "challenge_type": "%s"}`, c.ID, c.ChallengeType)
			metaPtr := &meta
			key := fmt.Sprintf("challenge:%s:%s", userID, c.ID)
			_, _, _ = s.repo.AddXPLedger(ctx, userID, c.XPReward, CanonicalChallengeSource(c.ChallengeType), &key, DefaultRuleVersion, metaPtr)
		}

		// Award linked badge
		if c.BadgeRewardID != nil && *c.BadgeRewardID != "" {
			_ = s.repo.AwardBadge(ctx, userID, *c.BadgeRewardID)
		}
	}

	return nil
}

func (s *Service) CheckBadges(ctx context.Context, userID string) ([]Badge, error) {
	return s.repo.CheckAndAwardBadges(ctx, userID)
}

func (s *Service) AwardXP(ctx context.Context, userID string, amount int, source string) error {
	_, err := s.AddXP(ctx, userID, amount, source)
	return err
}
