package recommendation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mmk31585/music-backend/internal/modules/history"
)

const (
	debounceDuration  = 2 * time.Minute
	debounceBatchSize = 2
)

type TasteProfileService struct {
	repo        TasteProfileRepository
	historyRepo *history.Repository
	mlClient    *SimilarityMLClient // optional; if nil, avg_tempo_preference won't be populated
}

func NewTasteProfileService(repo TasteProfileRepository, historyRepo *history.Repository, mlClient *SimilarityMLClient) *TasteProfileService {
	return &TasteProfileService{repo: repo, historyRepo: historyRepo, mlClient: mlClient}
}

// RecomputeProfile rebuilds the user's taste profile from recent signal
// history using exponential decay weighting.
//
// Debouncing: skips recompute if profile was computed less than 2 minutes ago
// AND fewer than 2 new signals have accumulated.
func (s *TasteProfileService) RecomputeProfile(ctx context.Context, userID string) error {
	parsedUserID, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("invalid user id: %w", err)
	}

	existing, err := s.repo.GetProfile(ctx, userID)
	if err == nil && existing != nil && s.historyRepo != nil {
		elapsed := time.Since(existing.LastComputedAt)
		if elapsed < debounceDuration {
			signals, err := s.historyRepo.ListSignalsByUser(ctx, parsedUserID, MaxSignalAgeDays)
			if err == nil {
				newCount := 0
				for _, sig := range signals {
					if sig.PlayedAt.After(existing.LastComputedAt) {
						newCount++
					}
				}
				if newCount < debounceBatchSize {
					return nil
				}
			}
		}
	}

	since := time.Now().AddDate(0, 0, -MaxSignalAgeDays)
	rows, err := s.repo.GetSignalRows(ctx, userID, since)
	if err != nil {
		return fmt.Errorf("get signal rows: %w", err)
	}

	now := time.Now()
	genreScores := make(map[string]float64)
	artistScores := make(map[string]float64)
	seenReplays := make(map[string]bool)
	var positiveTrackIDs []string

	// Seed gentle onboarding genre prior so cold-start users retain onboarding identity.
	if existing != nil {
		for _, og := range existing.OnboardingGenreIDs {
			if og != "" {
				genreScores[og] += 0.5
			}
		}
	}

	const shortTermHalfLifeDays = 7.0
	for _, row := range rows {
		weight := signalBaseWeight(row.SignalType, row.IsExplicitLike)
		if weight == 0 {
			continue
		}

		daysAgo := now.Sub(row.PlayedAt).Hours() / 24
		longDecay := math.Exp(-math.Ln2 * daysAgo / ProfileDecayHalfLifeDays)
		shortDecay := math.Exp(-math.Ln2 * daysAgo / shortTermHalfLifeDays)
		decay := 0.65*longDecay + 0.35*shortDecay
		effectiveWeight := weight * decay

		if row.ArtistID != nil && *row.ArtistID != "" {
			artistScores[*row.ArtistID] += effectiveWeight
		}
		if row.GenreID != nil && *row.GenreID != "" {
			for _, g := range strings.Split(*row.GenreID, ",") {
				g = strings.TrimSpace(g)
				if g != "" {
					genreScores[g] += effectiveWeight
				}
			}
		}

		if weight > 0 && !seenReplays[row.TrackID] {
			seenReplays[row.TrackID] = true
			positiveTrackIDs = append(positiveTrackIDs, row.TrackID)
		}
	}

	seedTrackIDs := uniqueFirstN(positiveTrackIDs, MaxSeedTracks)

	// Populate avg_tempo_preference from ml-service if available.
	var avgTempo *float64
	if s.mlClient != nil && len(seedTrackIDs) > 0 {
		tempos, err := s.mlClient.GetBulkTempo(ctx, seedTrackIDs)
		if err != nil {
			log.Printf("failed to fetch bulk tempos for profile (non-fatal): %v", err)
		} else {
			var sum float64
			var count int
			for _, bpm := range tempos {
				if bpm != nil {
					sum += *bpm
					count++
				}
			}
			if count > 0 {
				v := sum / float64(count)
				avgTempo = &v
			}
		}
	}

	profile := &TasteProfile{
		UserID:             userID,
		TopGenreIDs:        topNByScore(genreScores, TopGenreLimit),
		TopArtistIDs:       topNByScore(artistScores, TopArtistLimit),
		SeedTrackIDs:       seedTrackIDs,
		LastComputedAt:     now,
		AvgTempoPreference: avgTempo,
	}

	// Preserve onboarding genres
	if existing != nil && len(existing.OnboardingGenreIDs) > 0 {
		profile.OnboardingGenreIDs = existing.OnboardingGenreIDs
	} else {
		profile.OnboardingGenreIDs = []string{}
	}

	if err := s.repo.UpsertProfile(ctx, profile); err != nil {
		return fmt.Errorf("upsert profile: %w", err)
	}

	return nil
}

// GetOrInitProfile returns the user's taste profile. If none exists,
// returns a minimal profile seeded with defaults.
func (s *TasteProfileService) GetOrInitProfile(ctx context.Context, userID string) (*TasteProfile, error) {
	profile, err := s.repo.GetProfile(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &TasteProfile{
				UserID:             userID,
				TopGenreIDs:        []string{},
				TopArtistIDs:       []string{},
				SeedTrackIDs:       []string{},
				OnboardingGenreIDs: []string{},
			}, nil
		}
		return nil, fmt.Errorf("get profile: %w", err)
	}
	if profile.TopGenreIDs == nil {
		profile.TopGenreIDs = []string{}
	}
	if profile.TopArtistIDs == nil {
		profile.TopArtistIDs = []string{}
	}
	if profile.SeedTrackIDs == nil {
		profile.SeedTrackIDs = []string{}
	}
	if profile.OnboardingGenreIDs == nil {
		profile.OnboardingGenreIDs = []string{}
	}
	return profile, nil
}

// SetOnboardingGenres stores the user's genre preferences from onboarding.
func (s *TasteProfileService) SetOnboardingGenres(ctx context.Context, userID string, genreIDs []string) error {
	if len(genreIDs) == 0 {
		return errors.New("at least one genre required")
	}
	return s.repo.SetOnboardingGenres(ctx, userID, genreIDs)
}

// SetOnboardingPreferences stores the user's cold-start genre and artist preferences from onboarding.
func (s *TasteProfileService) SetOnboardingPreferences(ctx context.Context, userID string, genreIDs, artistIDs []string) error {
	if len(genreIDs) == 0 && len(artistIDs) == 0 {
		return errors.New("at least one genre or artist required")
	}
	return s.repo.SetOnboardingPreferences(ctx, userID, genreIDs, artistIDs)
}

// ── Onboarding & Preferences ───────────────────────────────────────────

func (s *TasteProfileService) GetOnboardingState(ctx context.Context, userID string) (*OnboardingState, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.GetOnboardingState(ctx, userID)
}

func (s *TasteProfileService) SaveOnboardingProgress(
	ctx context.Context,
	userID string,
	step string,
	favoriteArtistIDs []string,
	genreIDs []string,
	prefs *UserPreferences,
) (*OnboardingState, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	normalizedStep, err := normalizeOnboardingStep(step)
	if err != nil {
		return nil, err
	}
	normalizedArtists, err := normalizeUUIDSlice(favoriteArtistIDs, ErrInvalidArtistID)
	if err != nil {
		return nil, err
	}
	normalizedGenres, err := normalizeUUIDSlice(genreIDs, ErrInvalidGenreID)
	if err != nil {
		return nil, err
	}
	normalizedPrefs, err := normalizePreferences(userID, prefs)
	if err != nil {
		return nil, err
	}
	return s.repo.SaveOnboardingProgress(ctx, userID, normalizedStep, normalizedArtists, normalizedGenres, normalizedPrefs)
}

func (s *TasteProfileService) CompleteOnboarding(
	ctx context.Context,
	userID string,
	favoriteArtistIDs []string,
	genreIDs []string,
	prefs *UserPreferences,
) (*OnboardingState, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	normalizedArtists, err := normalizeUUIDSlice(favoriteArtistIDs, ErrInvalidArtistID)
	if err != nil {
		return nil, err
	}
	normalizedGenres, err := normalizeUUIDSlice(genreIDs, ErrInvalidGenreID)
	if err != nil {
		return nil, err
	}
	normalizedPrefs, err := normalizePreferences(userID, prefs)
	if err != nil {
		return nil, err
	}
	return s.repo.CompleteOnboarding(ctx, userID, normalizedArtists, normalizedGenres, normalizedPrefs)
}

func (s *TasteProfileService) SkipOnboarding(ctx context.Context, userID string) (*OnboardingState, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.SkipOnboarding(ctx, userID)
}

func (s *TasteProfileService) GetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.GetPreferences(ctx, userID)
}

func (s *TasteProfileService) UpdatePreferences(
	ctx context.Context,
	userID string,
	prefs *UserPreferences,
	favoriteArtistIDs []string,
	genreIDs []string,
) (*UserPreferencesResponse, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	normalizedArtists, err := normalizeUUIDSlice(favoriteArtistIDs, ErrInvalidArtistID)
	if err != nil {
		return nil, err
	}
	normalizedGenres, err := normalizeUUIDSlice(genreIDs, ErrInvalidGenreID)
	if err != nil {
		return nil, err
	}
	normalizedPrefs, err := normalizePreferences(userID, prefs)
	if err != nil {
		return nil, err
	}
	return s.repo.UpdatePreferences(ctx, userID, normalizedPrefs, normalizedArtists, normalizedGenres)
}

func (s *TasteProfileService) ResetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.ResetPreferences(ctx, userID)
}

// ── Helpers ────────────────────────────────────────────────────────────

func normalizeOnboardingStep(step string) (string, error) {
	s := strings.TrimSpace(step)
	if s == "" || len(s) > 32 {
		return "", ErrInvalidOnboardingStep
	}
	return s, nil
}

func normalizeUUIDSlice(ids []string, sentinel error) ([]string, error) {
	if ids == nil {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, raw := range ids {
		trimmed := strings.TrimSpace(raw)
		parsed, err := uuid.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", sentinel, raw)
		}
		canonical := parsed.String()
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		result = append(result, canonical)
	}
	return result, nil
}

func normalizePreferences(userID string, prefs *UserPreferences) (*UserPreferences, error) {
	if prefs == nil {
		return nil, nil
	}
	out := *prefs
	out.UserID = userID

	style := strings.ToLower(strings.TrimSpace(out.DiscoveryStyle))
	switch DiscoveryStyle(style) {
	case DiscoveryStyleFamiliar, DiscoveryStyleBalanced, DiscoveryStyleExperimental:
		out.DiscoveryStyle = style
	default:
		return nil, ErrInvalidDiscoveryStyle
	}

	if out.Languages == nil {
		out.Languages = []string{"fa", "en"}
	} else {
		seen := make(map[string]struct{}, len(out.Languages))
		langs := make([]string, 0, len(out.Languages))
		for _, raw := range out.Languages {
			lang := strings.ToLower(strings.TrimSpace(raw))
			if lang == "" || len(lang) > 16 || strings.ContainsAny(lang, " \t\r\n") {
				return nil, fmt.Errorf("%w: %s", ErrInvalidLanguage, raw)
			}
			if _, exists := seen[lang]; exists {
				continue
			}
			seen[lang] = struct{}{}
			langs = append(langs, lang)
		}
		out.Languages = langs
	}

	return &out, nil
}

func signalBaseWeight(signalType string, isExplicitLike bool) float64 {
	if isExplicitLike {
		return SignalWeightExplicitLike
	}
	switch signalType {
	case "complete_positive":
		return SignalWeightCompletePositive
	case "replay_strong":
		return SignalWeightReplayStrong
	case "skip_negative":
		return SignalWeightSkipNegative
	case "partial_neutral":
		return SignalWeightPartialNeutral
	default:
		return 0
	}
}

func topNByScore(scores map[string]float64, n int) []string {
	type kv struct {
		Key   string
		Value float64
	}
	var sorted []kv
	for k, v := range scores {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Value > sorted[j].Value
	})
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	result := make([]string, len(sorted))
	for i, kv := range sorted {
		result[i] = kv.Key
	}
	return result
}

func uniqueFirstN(items []string, n int) []string {
	seen := make(map[string]struct{})
	var result []string
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
		if len(result) >= n {
			break
		}
	}
	return result
}
