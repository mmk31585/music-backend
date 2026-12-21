package recommendation

import (
	"errors"
	"time"
)

// ── Taste profile constants ────────────────────────────────────────────
const (
	ProfileDecayHalfLifeDays = 30.0
	MaxSignalAgeDays         = 90
	MaxSeedTracks            = 15
	TopGenreLimit            = 10
	TopArtistLimit           = 20

	SignalWeightCompletePositive = 1.0
	SignalWeightReplayStrong     = 1.5
	SignalWeightExplicitLike     = 2.0
	SignalWeightSkipNegative     = -0.5
	SignalWeightPartialNeutral   = 0.2

	DefaultOnboardingStep = "welcome"
	DefaultDiscoveryStyle = string(DiscoveryStyleBalanced)
)

// ── Onboarding & preferences enums ─────────────────────────────────────

type OnboardingStatus string

const (
	OnboardingStatusNotStarted OnboardingStatus = "not_started"
	OnboardingStatusInProgress OnboardingStatus = "in_progress"
	OnboardingStatusCompleted  OnboardingStatus = "completed"
	OnboardingStatusSkipped    OnboardingStatus = "skipped"
)

type DiscoveryStyle string

const (
	DiscoveryStyleFamiliar     DiscoveryStyle = "familiar"
	DiscoveryStyleBalanced     DiscoveryStyle = "balanced"
	DiscoveryStyleExperimental DiscoveryStyle = "experimental"
)

var (
	ErrInvalidUserID         = errors.New("invalid user id")
	ErrInvalidOnboardingStep = errors.New("invalid onboarding step: must be 1 to 32 characters")
	ErrInvalidDiscoveryStyle = errors.New("invalid discovery_style: must be familiar, balanced, or experimental")
	ErrInvalidLanguage       = errors.New("invalid language code")
	ErrInvalidArtistID       = errors.New("invalid artist_id")
	ErrInvalidGenreID        = errors.New("invalid genre_id")
)

// ── Models ─────────────────────────────────────────────────────────────

type TasteProfile struct {
	UserID             string    `json:"user_id" db:"user_id"`
	TopGenreIDs        []string  `json:"top_genre_ids" db:"top_genre_ids"`
	TopArtistIDs       []string  `json:"top_artist_ids" db:"top_artist_ids"`
	SeedTrackIDs       []string  `json:"seed_track_ids" db:"seed_track_ids"`
	AvgTempoPreference *float64  `json:"avg_tempo_preference" db:"avg_tempo_preference"`
	LastComputedAt     time.Time `json:"last_computed_at" db:"last_computed_at"`
	OnboardingGenreIDs []string  `json:"onboarding_genre_ids" db:"onboarding_genre_ids"`
}

// UserPreferences stores a user's explicit personalization settings.
type UserPreferences struct {
	UserID          string    `json:"user_id,omitempty" db:"user_id"`
	DiscoveryStyle  string    `json:"discovery_style" db:"discovery_style"`
	Languages       []string  `json:"languages" db:"languages"`
	ExplicitContent bool      `json:"explicit_content" db:"explicit_content"`
	NewReleases     bool      `json:"new_releases" db:"new_releases"`
	UpdatedAt       time.Time `json:"updated_at,omitempty" db:"updated_at"`
}

// UserPreferencesResponse combines explicit preferences with favorite artists and genres.
type UserPreferencesResponse struct {
	UserPreferences
	FavoriteArtistIDs []string `json:"favorite_artist_ids"`
	GenreIDs          []string `json:"genre_ids"`
}

// OnboardingState represents a user's onboarding progress and saved selections.
type OnboardingState struct {
	UserID            string           `json:"user_id"`
	Status            OnboardingStatus `json:"status"`
	CurrentStep       string           `json:"current_step"`
	CompletedAt       *time.Time       `json:"completed_at,omitempty"`
	UpdatedAt         *time.Time       `json:"updated_at,omitempty"`
	FavoriteArtistIDs []string         `json:"favorite_artist_ids"`
	GenreIDs          []string         `json:"genre_ids"`
	Preferences       UserPreferences  `json:"preferences"`
}

func defaultUserPreferences(userID string) UserPreferences {
	return UserPreferences{
		UserID:          userID,
		DiscoveryStyle:  DefaultDiscoveryStyle,
		Languages:       []string{"fa", "en"},
		ExplicitContent: true,
		NewReleases:     true,
	}
}

// signalRow is a raw row from listening_history joined with catalog data,
// used as input for the profile recomputation algorithm.
type signalRow struct {
	ID                string    `db:"id"`
	UserID            string    `db:"user_id"`
	TrackID           string    `db:"track_id"`
	PlayedAt          time.Time `db:"played_at"`
	PlayedDurationMs  int64     `db:"played_duration_ms"`
	TrackDurationMs   int64     `db:"track_duration_ms"`
	CompletionPercent float64   `db:"completion_percent"`
	SignalType        string    `db:"signal_type"`
	IsExplicitLike    bool      `db:"is_explicit_like"`
	ArtistID          *string   `db:"artist_id"`
	GenreID           *string   `db:"genre_id"`
}
