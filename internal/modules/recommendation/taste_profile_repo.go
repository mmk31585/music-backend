package recommendation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jmoiron/sqlx"
)

type TasteProfileRepository interface {
	GetProfile(ctx context.Context, userID string) (*TasteProfile, error)
	UpsertProfile(ctx context.Context, profile *TasteProfile) error
	GetSignalRows(ctx context.Context, userID string, since time.Time) ([]signalRow, error)
	GetRecentPositiveTrackIDs(ctx context.Context, userID string, limit int) ([]string, error)
	SetOnboardingGenres(ctx context.Context, userID string, genreIDs []string) error
	SetOnboardingPreferences(ctx context.Context, userID string, genreIDs, artistIDs []string) error

	GetOnboardingState(ctx context.Context, userID string) (*OnboardingState, error)
	SaveOnboardingProgress(ctx context.Context, userID, step string, favoriteArtistIDs, genreIDs []string, prefs *UserPreferences) (*OnboardingState, error)
	CompleteOnboarding(ctx context.Context, userID string, favoriteArtistIDs, genreIDs []string, prefs *UserPreferences) (*OnboardingState, error)
	SkipOnboarding(ctx context.Context, userID string) (*OnboardingState, error)

	GetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error)
	UpdatePreferences(ctx context.Context, userID string, prefs *UserPreferences, favoriteArtistIDs, genreIDs []string) (*UserPreferencesResponse, error)
	ResetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error)
}

type tasteProfileRepo struct {
	db *sqlx.DB
}

func NewTasteProfileRepository(db *sqlx.DB) TasteProfileRepository {
	return &tasteProfileRepo{db: db}
}

func (r *tasteProfileRepo) GetProfile(ctx context.Context, userID string) (*TasteProfile, error) {
	var p TasteProfile
	err := r.db.GetContext(ctx, &p, `
		SELECT
			user_id::text,
			top_genre_ids::text[],
			top_artist_ids::text[],
			seed_track_ids::text[],
			avg_tempo_preference,
			onboarding_genre_ids::text[],
			last_computed_at
		FROM taste_profiles
		WHERE user_id = $1
	`, userID)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *tasteProfileRepo) UpsertProfile(ctx context.Context, profile *TasteProfile) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO taste_profiles (
			user_id, top_genre_ids, top_artist_ids, seed_track_ids,
			avg_tempo_preference, onboarding_genre_ids, last_computed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id) DO UPDATE SET
			top_genre_ids = EXCLUDED.top_genre_ids,
			top_artist_ids = EXCLUDED.top_artist_ids,
			seed_track_ids = EXCLUDED.seed_track_ids,
			avg_tempo_preference = EXCLUDED.avg_tempo_preference,
			last_computed_at = EXCLUDED.last_computed_at
	`,
		profile.UserID,
		profile.TopGenreIDs,
		profile.TopArtistIDs,
		profile.SeedTrackIDs,
		profile.AvgTempoPreference,
		profile.OnboardingGenreIDs,
		profile.LastComputedAt,
	)
	return err
}

func (r *tasteProfileRepo) GetSignalRows(ctx context.Context, userID string, since time.Time) ([]signalRow, error) {
	var rows []signalRow
	err := r.db.SelectContext(ctx, &rows, `
		SELECT
			lh.id,
			lh.user_id::text,
			lh.track_id::text,
			lh.played_at,
			lh.played_duration_ms,
			lh.track_duration_ms,
			lh.completion_percent,
			lh.signal_type,
			lh.is_explicit_like,
			t.artist_id::text AS artist_id,
			(SELECT string_agg(DISTINCT tg.genre_id::text, ',') FROM track_genres tg WHERE tg.track_id = lh.track_id) AS genre_id
		FROM listening_history lh
		JOIN tracks t ON t.id = lh.track_id
		WHERE lh.user_id = $1
		  AND lh.played_at >= $2
		ORDER BY lh.played_at DESC
	`, userID, since)
	if err != nil {
		return nil, fmt.Errorf("get signal rows: %w", err)
	}
	return rows, nil
}

func (r *tasteProfileRepo) GetRecentPositiveTrackIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	var ids []string
	err := r.db.SelectContext(ctx, &ids, `
		SELECT lh.track_id::text
		FROM listening_history lh
		WHERE lh.user_id = $1
		  AND lh.signal_type IN ('complete_positive', 'replay_strong')
		ORDER BY lh.played_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *tasteProfileRepo) SetOnboardingGenres(ctx context.Context, userID string, genreIDs []string) error {
	return r.SetOnboardingPreferences(ctx, userID, genreIDs, nil)
}

func (r *tasteProfileRepo) SetOnboardingPreferences(ctx context.Context, userID string, genreIDs, artistIDs []string) error {
	if genreIDs == nil {
		genreIDs = []string{}
	}
	if artistIDs == nil {
		artistIDs = []string{}
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO taste_profiles (user_id, onboarding_genre_ids, top_artist_ids, last_computed_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			onboarding_genre_ids = CASE
				WHEN cardinality(EXCLUDED.onboarding_genre_ids) > 0 THEN EXCLUDED.onboarding_genre_ids
				ELSE taste_profiles.onboarding_genre_ids
			END,
			top_artist_ids = CASE
				WHEN cardinality(EXCLUDED.top_artist_ids) > 0 THEN EXCLUDED.top_artist_ids
				ELSE taste_profiles.top_artist_ids
			END,
			last_computed_at = NOW()
	`, userID, genreIDs, artistIDs)
	return err
}

func (r *tasteProfileRepo) GetOnboardingState(ctx context.Context, userID string) (*OnboardingState, error) {
	return getOnboardingState(ctx, r.db, userID)
}

func (r *tasteProfileRepo) SaveOnboardingProgress(
	ctx context.Context,
	userID string,
	step string,
	favoriteArtistIDs []string,
	genreIDs []string,
	prefs *UserPreferences,
) (*OnboardingState, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ensureArtistsExist(ctx, tx, favoriteArtistIDs); err != nil {
		return nil, err
	}
	if err := ensureGenresExist(ctx, tx, genreIDs); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_onboarding_progress (user_id, status, current_step, updated_at)
		VALUES ($1, 'in_progress', $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			status = CASE
				WHEN user_onboarding_progress.status = 'completed' THEN 'completed'
				ELSE 'in_progress'
			END,
			current_step = CASE
				WHEN user_onboarding_progress.status = 'completed' THEN user_onboarding_progress.current_step
				ELSE EXCLUDED.current_step
			END,
			updated_at = NOW()
	`, userID, step); err != nil {
		return nil, fmt.Errorf("upsert onboarding progress: %w", err)
	}

	if favoriteArtistIDs != nil {
		if err := replaceFavoriteArtists(ctx, tx, userID, favoriteArtistIDs, "onboarding"); err != nil {
			return nil, err
		}
	}
	if genreIDs != nil {
		if err := replaceUserGenres(ctx, tx, userID, genreIDs, "onboarding"); err != nil {
			return nil, err
		}
	}
	if prefs != nil {
		if err := upsertUserPreferences(ctx, tx, userID, prefs); err != nil {
			return nil, err
		}
	}

	state, err := getOnboardingState(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return state, nil
}

func (r *tasteProfileRepo) CompleteOnboarding(
	ctx context.Context,
	userID string,
	favoriteArtistIDs []string,
	genreIDs []string,
	prefs *UserPreferences,
) (*OnboardingState, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ensureArtistsExist(ctx, tx, favoriteArtistIDs); err != nil {
		return nil, err
	}
	if err := ensureGenresExist(ctx, tx, genreIDs); err != nil {
		return nil, err
	}

	if favoriteArtistIDs != nil {
		if err := replaceFavoriteArtists(ctx, tx, userID, favoriteArtistIDs, "onboarding"); err != nil {
			return nil, err
		}
	}
	if genreIDs != nil {
		if err := replaceUserGenres(ctx, tx, userID, genreIDs, "onboarding"); err != nil {
			return nil, err
		}
	}

	if prefs != nil {
		if err := upsertUserPreferences(ctx, tx, userID, prefs); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_preferences (user_id, updated_at)
			VALUES ($1, NOW())
			ON CONFLICT (user_id) DO NOTHING
		`, userID); err != nil {
			return nil, fmt.Errorf("ensure default preferences: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_onboarding_progress (user_id, status, current_step, completed_at, updated_at)
		VALUES ($1, 'completed', 'completed', NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			status = 'completed',
			current_step = 'completed',
			completed_at = COALESCE(user_onboarding_progress.completed_at, NOW()),
			updated_at = NOW()
	`, userID); err != nil {
		return nil, fmt.Errorf("complete onboarding progress: %w", err)
	}

	finalArtistIDs, err := getFavoriteArtistIDs(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	finalGenreIDs, err := getUserGenreIDs(ctx, tx, userID)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO taste_profiles (user_id, onboarding_genre_ids, top_artist_ids, last_computed_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			onboarding_genre_ids = EXCLUDED.onboarding_genre_ids,
			top_artist_ids = CASE
				WHEN cardinality(EXCLUDED.top_artist_ids) > 0 THEN EXCLUDED.top_artist_ids
				ELSE taste_profiles.top_artist_ids
			END,
			last_computed_at = NOW()
	`, userID, finalGenreIDs, finalArtistIDs); err != nil {
		return nil, fmt.Errorf("seed taste profile: %w", err)
	}

	state, err := getOnboardingState(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return state, nil
}

func (r *tasteProfileRepo) SkipOnboarding(ctx context.Context, userID string) (*OnboardingState, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_onboarding_progress (user_id, status, current_step, updated_at)
		VALUES ($1, 'skipped', $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			status = CASE
				WHEN user_onboarding_progress.status = 'completed' THEN 'completed'
				ELSE 'skipped'
			END,
			updated_at = NOW()
	`, userID, DefaultOnboardingStep); err != nil {
		return nil, fmt.Errorf("skip onboarding progress: %w", err)
	}

	state, err := getOnboardingState(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return state, nil
}

func (r *tasteProfileRepo) GetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	return getPreferencesResponse(ctx, r.db, userID)
}

func (r *tasteProfileRepo) UpdatePreferences(
	ctx context.Context,
	userID string,
	prefs *UserPreferences,
	favoriteArtistIDs []string,
	genreIDs []string,
) (*UserPreferencesResponse, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := ensureArtistsExist(ctx, tx, favoriteArtistIDs); err != nil {
		return nil, err
	}
	if err := ensureGenresExist(ctx, tx, genreIDs); err != nil {
		return nil, err
	}

	if prefs != nil {
		if err := upsertUserPreferences(ctx, tx, userID, prefs); err != nil {
			return nil, err
		}
	}
	if favoriteArtistIDs != nil {
		if err := replaceFavoriteArtists(ctx, tx, userID, favoriteArtistIDs, "settings"); err != nil {
			return nil, err
		}
	}
	if genreIDs != nil {
		if err := replaceUserGenres(ctx, tx, userID, genreIDs, "settings"); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO taste_profiles (user_id, onboarding_genre_ids, last_computed_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (user_id) DO UPDATE SET
				onboarding_genre_ids = EXCLUDED.onboarding_genre_ids,
				last_computed_at = NOW()
		`, userID, genreIDs); err != nil {
			return nil, fmt.Errorf("sync onboarding genres: %w", err)
		}
	}

	resp, err := getPreferencesResponse(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return resp, nil
}

func (r *tasteProfileRepo) ResetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM user_preferences WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("reset user preferences: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_favorite_artists WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("reset favorite artists: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_genres WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("reset user genres: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE taste_profiles
		SET onboarding_genre_ids = '{}',
		    last_computed_at = NOW()
		WHERE user_id = $1
	`, userID); err != nil {
		return nil, fmt.Errorf("reset taste profile onboarding genres: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return &UserPreferencesResponse{
		UserPreferences:   defaultUserPreferences(userID),
		FavoriteArtistIDs: []string{},
		GenreIDs:          []string{},
	}, nil
}

// ── Shared transactional/read helpers ──────────────────────────────────

func getOnboardingState(ctx context.Context, q sqlx.QueryerContext, userID string) (*OnboardingState, error) {
	state := &OnboardingState{
		UserID:      userID,
		Status:      OnboardingStatusNotStarted,
		CurrentStep: DefaultOnboardingStep,
	}

	var progress struct {
		Status      string     `db:"status"`
		CurrentStep string     `db:"current_step"`
		CompletedAt *time.Time `db:"completed_at"`
		UpdatedAt   time.Time  `db:"updated_at"`
	}
	err := sqlx.GetContext(ctx, q, &progress, `
		SELECT status, current_step, completed_at, updated_at
		FROM user_onboarding_progress
		WHERE user_id = $1
	`, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("get onboarding progress: %w", err)
	}
	if err == nil {
		state.Status = OnboardingStatus(progress.Status)
		state.CurrentStep = progress.CurrentStep
		state.CompletedAt = progress.CompletedAt
		updatedAt := progress.UpdatedAt
		state.UpdatedAt = &updatedAt
	}

	artistIDs, err := getFavoriteArtistIDs(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	genreIDs, err := getUserGenreIDs(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	prefs, err := getUserPreferences(ctx, q, userID)
	if err != nil {
		return nil, err
	}

	state.FavoriteArtistIDs = artistIDs
	state.GenreIDs = genreIDs
	state.Preferences = prefs
	return state, nil
}

func getPreferencesResponse(ctx context.Context, q sqlx.QueryerContext, userID string) (*UserPreferencesResponse, error) {
	prefs, err := getUserPreferences(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	artistIDs, err := getFavoriteArtistIDs(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	genreIDs, err := getUserGenreIDs(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	return &UserPreferencesResponse{
		UserPreferences:   prefs,
		FavoriteArtistIDs: artistIDs,
		GenreIDs:          genreIDs,
	}, nil
}

func getUserPreferences(ctx context.Context, q sqlx.QueryerContext, userID string) (UserPreferences, error) {
	prefs := defaultUserPreferences(userID)
	var langs []string
	row := q.QueryRowxContext(ctx, `
		SELECT user_id::text, discovery_style, languages, explicit_content, new_releases, updated_at
		FROM user_preferences
		WHERE user_id = $1
	`, userID)
	err := row.Scan(
		&prefs.UserID,
		&prefs.DiscoveryStyle,
		pgtype.NewMap().SQLScanner(&langs),
		&prefs.ExplicitContent,
		&prefs.NewReleases,
		&prefs.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return defaultUserPreferences(userID), nil
		}
		return UserPreferences{}, fmt.Errorf("get user preferences: %w", err)
	}
	if langs == nil {
		langs = []string{}
	}
	prefs.Languages = langs
	return prefs, nil
}

func getFavoriteArtistIDs(ctx context.Context, q sqlx.QueryerContext, userID string) ([]string, error) {
	var ids []string
	if err := sqlx.SelectContext(ctx, q, &ids, `
		SELECT artist_id::text
		FROM user_favorite_artists
		WHERE user_id = $1
		ORDER BY created_at ASC, artist_id ASC
	`, userID); err != nil {
		return nil, fmt.Errorf("get favorite artist ids: %w", err)
	}
	if ids == nil {
		return []string{}, nil
	}
	return ids, nil
}

func getUserGenreIDs(ctx context.Context, q sqlx.QueryerContext, userID string) ([]string, error) {
	var ids []string
	if err := sqlx.SelectContext(ctx, q, &ids, `
		SELECT genre_id::text
		FROM user_genres
		WHERE user_id = $1
		ORDER BY created_at ASC, genre_id ASC
	`, userID); err != nil {
		return nil, fmt.Errorf("get user genre ids: %w", err)
	}
	if ids == nil {
		return []string{}, nil
	}
	return ids, nil
}

func ensureArtistsExist(ctx context.Context, tx *sqlx.Tx, artistIDs []string) error {
	if len(artistIDs) == 0 {
		return nil
	}
	var existing []string
	if err := tx.SelectContext(ctx, &existing, `SELECT id::text FROM artists WHERE id = ANY($1::uuid[])`, artistIDs); err != nil {
		return fmt.Errorf("validate artist ids: %w", err)
	}
	found := make(map[string]struct{}, len(existing))
	for _, id := range existing {
		found[id] = struct{}{}
	}
	for _, id := range artistIDs {
		if _, ok := found[id]; !ok {
			return fmt.Errorf("%w: %s", ErrInvalidArtistID, id)
		}
	}
	return nil
}

func ensureGenresExist(ctx context.Context, tx *sqlx.Tx, genreIDs []string) error {
	if len(genreIDs) == 0 {
		return nil
	}
	var existing []string
	if err := tx.SelectContext(ctx, &existing, `SELECT id::text FROM genres WHERE id = ANY($1::uuid[])`, genreIDs); err != nil {
		return fmt.Errorf("validate genre ids: %w", err)
	}
	found := make(map[string]struct{}, len(existing))
	for _, id := range existing {
		found[id] = struct{}{}
	}
	for _, id := range genreIDs {
		if _, ok := found[id]; !ok {
			return fmt.Errorf("%w: %s", ErrInvalidGenreID, id)
		}
	}
	return nil
}

func replaceFavoriteArtists(ctx context.Context, tx *sqlx.Tx, userID string, artistIDs []string, source string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_favorite_artists WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("clear favorite artists: %w", err)
	}
	if len(artistIDs) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_favorite_artists (user_id, artist_id, source)
		SELECT $1, id, $3
		FROM unnest($2::uuid[]) AS id
		ON CONFLICT (user_id, artist_id) DO NOTHING
	`, userID, artistIDs, source); err != nil {
		return fmt.Errorf("insert favorite artists: %w", err)
	}
	return nil
}

func replaceUserGenres(ctx context.Context, tx *sqlx.Tx, userID string, genreIDs []string, source string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_genres WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("clear user genres: %w", err)
	}
	if len(genreIDs) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_genres (user_id, genre_id, source)
		SELECT $1, id, $3
		FROM unnest($2::uuid[]) AS id
		ON CONFLICT (user_id, genre_id) DO NOTHING
	`, userID, genreIDs, source); err != nil {
		return fmt.Errorf("insert user genres: %w", err)
	}
	return nil
}

func upsertUserPreferences(ctx context.Context, tx *sqlx.Tx, userID string, prefs *UserPreferences) error {
	langs := prefs.Languages
	if langs == nil {
		langs = []string{"fa", "en"}
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO user_preferences (user_id, discovery_style, languages, explicit_content, new_releases, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			discovery_style = EXCLUDED.discovery_style,
			languages = EXCLUDED.languages,
			explicit_content = EXCLUDED.explicit_content,
			new_releases = EXCLUDED.new_releases,
			updated_at = NOW()
	`, userID, prefs.DiscoveryStyle, langs, prefs.ExplicitContent, prefs.NewReleases)
	if err != nil {
		return fmt.Errorf("upsert user preferences: %w", err)
	}
	return nil
}
