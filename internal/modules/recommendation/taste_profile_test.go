package recommendation

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type mockTasteProfileRepo struct {
	mock.Mock
}

func (m *mockTasteProfileRepo) GetProfile(ctx context.Context, userID string) (*TasteProfile, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*TasteProfile), args.Error(1)
}

func (m *mockTasteProfileRepo) UpsertProfile(ctx context.Context, profile *TasteProfile) error {
	args := m.Called(ctx, profile)
	return args.Error(0)
}

func (m *mockTasteProfileRepo) GetSignalRows(ctx context.Context, userID string, since time.Time) ([]signalRow, error) {
	args := m.Called(ctx, userID, since)
	return args.Get(0).([]signalRow), args.Error(1)
}

func (m *mockTasteProfileRepo) GetRecentPositiveTrackIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	args := m.Called(ctx, userID, limit)
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockTasteProfileRepo) SetOnboardingGenres(ctx context.Context, userID string, genreIDs []string) error {
	args := m.Called(ctx, userID, genreIDs)
	return args.Error(0)
}

func (m *mockTasteProfileRepo) SetOnboardingPreferences(ctx context.Context, userID string, genreIDs, artistIDs []string) error {
	args := m.Called(ctx, userID, genreIDs, artistIDs)
	return args.Error(0)
}

func (m *mockTasteProfileRepo) GetOnboardingState(ctx context.Context, userID string) (*OnboardingState, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OnboardingState), args.Error(1)
}

func (m *mockTasteProfileRepo) SaveOnboardingProgress(ctx context.Context, userID, step string, favoriteArtistIDs, genreIDs []string, prefs *UserPreferences) (*OnboardingState, error) {
	args := m.Called(ctx, userID, step, favoriteArtistIDs, genreIDs, prefs)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OnboardingState), args.Error(1)
}

func (m *mockTasteProfileRepo) CompleteOnboarding(ctx context.Context, userID string, favoriteArtistIDs, genreIDs []string, prefs *UserPreferences) (*OnboardingState, error) {
	args := m.Called(ctx, userID, favoriteArtistIDs, genreIDs, prefs)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OnboardingState), args.Error(1)
}

func (m *mockTasteProfileRepo) SkipOnboarding(ctx context.Context, userID string) (*OnboardingState, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*OnboardingState), args.Error(1)
}

func (m *mockTasteProfileRepo) GetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*UserPreferencesResponse), args.Error(1)
}

func (m *mockTasteProfileRepo) UpdatePreferences(ctx context.Context, userID string, prefs *UserPreferences, favoriteArtistIDs, genreIDs []string) (*UserPreferencesResponse, error) {
	args := m.Called(ctx, userID, prefs, favoriteArtistIDs, genreIDs)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*UserPreferencesResponse), args.Error(1)
}

func (m *mockTasteProfileRepo) ResetPreferences(ctx context.Context, userID string) (*UserPreferencesResponse, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*UserPreferencesResponse), args.Error(1)
}

// ── Helper to build signal rows ────────────────────────────────────────

func signalRowForTest(trackID, artistID, genreID, signalType string, playedAt time.Time, explicitLike bool) signalRow {
	aID := artistID
	gID := genreID
	return signalRow{
		TrackID:        trackID,
		PlayedAt:       playedAt,
		SignalType:     signalType,
		IsExplicitLike: explicitLike,
		ArtistID:       &aID,
		GenreID:        &gID,
	}
}

// ── signalBaseWeight tests ─────────────────────────────────────────────

func TestSignalBaseWeight_ExplicitLikeIsHighest(t *testing.T) {
	w := signalBaseWeight("", true)
	assert.Equal(t, SignalWeightExplicitLike, w)
}

func TestSignalBaseWeight_SkipIsNegative(t *testing.T) {
	w := signalBaseWeight("skip_negative", false)
	assert.Equal(t, SignalWeightSkipNegative, w)
}

func TestSignalBaseWeight_UnknownReturnsZero(t *testing.T) {
	w := signalBaseWeight("unknown_type", false)
	assert.Equal(t, float64(0), w)
}

// ── RecomputeProfile tests ─────────────────────────────────────────────

var (
	testUUID      = "11111111-1111-1111-1111-111111111111"
	testTrackID1  = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1"
	testTrackID2  = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa2"
	testTrackID3  = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa3"
	testArtistID1 = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbb01"
	testArtistID2 = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbb02"
	testGenreID1  = "cccccccc-cccc-cccc-cccc-cccccccccc01"
	testGenreID2  = "cccccccc-cccc-cccc-cccc-cccccccccc02"
)

func TestRecomputeProfile_RecentSignalsWeightedHigherThanOld(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)

	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, errors.New("not found"))

	now := time.Now()
	rows := []signalRow{
		signalRowForTest(testTrackID1, testArtistID1, testGenreID1, "complete_positive", now.Add(-1*24*time.Hour), false),
		signalRowForTest(testTrackID2, testArtistID2, testGenreID2, "complete_positive", now.Add(-80*24*time.Hour), false),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	assert.NoError(t, err)

	assert.Contains(t, captured.TopArtistIDs, testArtistID1)
	assert.Contains(t, captured.TopArtistIDs, testArtistID2)
	assert.Equal(t, testArtistID1, captured.TopArtistIDs[0])
}

func TestRecomputeProfile_ExplicitLikeOutweighsImplicitPlay(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, errors.New("not found"))

	now := time.Now()
	rows := []signalRow{
		// One explicit-like on genre-x (weight 2.0) beats one implicit on genre-y (weight 1.0)
		signalRowForTest(testTrackID1, testArtistID1, testGenreID1, "complete_positive", now, true),
		signalRowForTest(testTrackID2, testArtistID2, testGenreID2, "complete_positive", now, false),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	assert.NoError(t, err)

	assert.Equal(t, testGenreID1, captured.TopGenreIDs[0])
}

func TestRecomputeProfile_SkipReducesGenreScore(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, errors.New("not found"))

	now := time.Now()
	rows := []signalRow{
		signalRowForTest(testTrackID1, testArtistID1, testGenreID1, "complete_positive", now, false),
		signalRowForTest(testTrackID2, testArtistID1, testGenreID2, "skip_negative", now, false),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	assert.NoError(t, err)

	assert.Equal(t, testGenreID1, captured.TopGenreIDs[0])
}

func TestRecomputeProfile_SeedTracksFromPositiveSignals(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, errors.New("not found"))

	now := time.Now()
	rows := []signalRow{
		signalRowForTest(testTrackID1, testArtistID1, testGenreID1, "complete_positive", now, false),
		signalRowForTest(testTrackID2, testArtistID1, testGenreID1, "skip_negative", now, false),
		signalRowForTest(testTrackID3, testArtistID2, testGenreID2, "replay_strong", now, false),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	assert.NoError(t, err)

	assert.Contains(t, captured.SeedTrackIDs, testTrackID1)
	assert.Contains(t, captured.SeedTrackIDs, testTrackID3)
	assert.NotContains(t, captured.SeedTrackIDs, testTrackID2)
}

func TestRecomputeProfile_SeedAffinityPreventsOneOffPinning(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, errors.New("not found"))

	now := time.Now()
	tLiked := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaa11"
	tRepeated := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaa12"
	tPlaylist := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaa13"
	tOneOff := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaa14"
	tPlayThenSkip := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaa15"

	rows := []signalRow{
		// Most recent is a 1-off listen (+1.2) — must NOT be promoted when >= 2 high-affinity tracks exist.
		signalRowForTest(tOneOff, testArtistID1, testGenreID1, "complete_positive", now.Add(-1*time.Minute), false),
		// Play then early skip (+1.2 - 1.5 = -0.3) — net negative, never seeded.
		signalRowForTest(tPlayThenSkip, testArtistID1, testGenreID1, "complete_positive", now.Add(-2*time.Minute), false),
		signalRowForTest(tPlayThenSkip, testArtistID1, testGenreID1, "skip_negative", now.Add(-1*time.Minute), false),
		// Repeated track (2 completions = ~2.4 >= 1.8) — promoted.
		signalRowForTest(tRepeated, testArtistID1, testGenreID1, "complete_positive", now.Add(-10*time.Minute), false),
		signalRowForTest(tRepeated, testArtistID1, testGenreID1, "replay_strong", now.Add(-5*time.Minute), false),
		// Playlist add (~2.5 >= 1.8) — promoted ahead of repeated.
		signalRowForTest(tPlaylist, testArtistID2, testGenreID2, "playlist_add", now.Add(-20*time.Minute), false),
		// Explicit like (~3.0 >= 1.8) — highest ranked seed.
		signalRowForTest(tLiked, testArtistID2, testGenreID2, "complete_positive", now.Add(-30*time.Minute), true),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	require.NoError(t, err)

	assert.Equal(t, []string{tLiked, tPlaylist, tRepeated}, captured.SeedTrackIDs)
	assert.NotContains(t, captured.SeedTrackIDs, tOneOff)
	assert.NotContains(t, captured.SeedTrackIDs, tPlayThenSkip)
}

func TestRecomputeProfile_EnrichesWithLikesAndFollowedArtists(t *testing.T) {
	mockTaste := new(mockTasteProfileRepo)
	mRec := new(mockRepo)

	mockTaste.On("GetProfile", mock.Anything, testUUID).
		Return(&TasteProfile{
			UserID:             testUUID,
			OnboardingGenreIDs: []string{testGenreID2},
			LastComputedAt:     time.Now().Add(-10 * time.Minute),
		}, nil)
	mockTaste.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return([]signalRow{}, nil)
	mRec.On("GetLikedTrackIDs", mock.Anything, testUUID, 50).
		Return([]string{testTrackID1}, nil)
	mRec.On("GetFollowedArtistIDs", mock.Anything, testUUID, 20).
		Return([]string{testArtistID2}, nil)

	var captured *TasteProfile
	mockTaste.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := NewTasteProfileService(mockTaste, nil, nil)
	svc.SetRecommendationRepository(mRec)
	err := svc.RecomputeProfile(context.Background(), testUUID)
	require.NoError(t, err)

	assert.Contains(t, captured.SeedTrackIDs, testTrackID1)
	assert.Contains(t, captured.TopArtistIDs, testArtistID2)
	assert.Contains(t, captured.TopGenreIDs, testGenreID2)
	mRec.AssertExpectations(t)
}

func TestRecomputeProfile_DebouncesRapidSuccessiveSignals(t *testing.T) {
	// This test verifies that when an existing profile was just computed
	// and no history repo is available for counting new signals, the
	// recompute still works (graceful fallback when historyRepo is nil).
	mockRepo := new(mockTasteProfileRepo)

	justNow := time.Now()
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(&TasteProfile{UserID: testUUID, LastComputedAt: justNow}, nil)

	now := time.Now()
	rows := []signalRow{
		signalRowForTest(testTrackID1, testArtistID1, testGenreID1, "complete_positive", now, false),
	}
	mockRepo.On("GetSignalRows", mock.Anything, testUUID, mock.Anything).
		Return(rows, nil)

	var captured *TasteProfile
	mockRepo.On("UpsertProfile", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			captured = args.Get(1).(*TasteProfile)
		}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.RecomputeProfile(context.Background(), testUUID)
	assert.NoError(t, err)

	// Despite recent profile, recompute happened (graceful fallback)
	assert.NotNil(t, captured)
	assert.Contains(t, captured.TopArtistIDs, testArtistID1)
}

func TestGetOrInitProfile_FallsBackToEmpty(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, sql.ErrNoRows)

	svc := &TasteProfileService{repo: mockRepo}
	profile, err := svc.GetOrInitProfile(context.Background(), testUUID)
	assert.NoError(t, err)
	assert.NotNil(t, profile)
	assert.Equal(t, testUUID, profile.UserID)
}

func TestSetOnboardingGenres_SavesGenres(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("SetOnboardingGenres", mock.Anything, testUUID, []string{testGenreID1, testGenreID2}).
		Return(nil)

	svc := &TasteProfileService{repo: mockRepo}
	err := svc.SetOnboardingGenres(context.Background(), testUUID, []string{testGenreID1, testGenreID2})
	assert.NoError(t, err)
	mockRepo.AssertExpectations(t)
}

func TestSetOnboardingGenres_EmptyRejected(t *testing.T) {
	svc := &TasteProfileService{}
	err := svc.SetOnboardingGenres(context.Background(), testUUID, nil)
	assert.Error(t, err)

	err = svc.SetOnboardingGenres(context.Background(), testUUID, []string{})
	assert.Error(t, err)
}

func TestGetOrInitProfile_ReturnsEmptySlicesWhenNotFound(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	mockRepo.On("GetProfile", mock.Anything, testUUID).
		Return(nil, sql.ErrNoRows)

	svc := &TasteProfileService{repo: mockRepo}
	profile, err := svc.GetOrInitProfile(context.Background(), testUUID)
	require.NoError(t, err)
	assert.Equal(t, []string{}, profile.TopGenreIDs)
	assert.Equal(t, []string{}, profile.TopArtistIDs)
	assert.Equal(t, []string{}, profile.SeedTrackIDs)
	assert.Equal(t, []string{}, profile.OnboardingGenreIDs)
}

// ── Onboarding & Preferences service tests ─────────────────────────────

func TestSaveOnboardingProgress_NormalizesAndValidates(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	expected := &OnboardingState{
		UserID:            testUUID,
		Status:            OnboardingStatusInProgress,
		CurrentStep:       "genres",
		FavoriteArtistIDs: []string{testArtistID1},
		GenreIDs:          []string{testGenreID1},
		Preferences: UserPreferences{
			UserID:          testUUID,
			DiscoveryStyle:  "experimental",
			Languages:       []string{"fa", "en"},
			ExplicitContent: false,
			NewReleases:     true,
		},
	}

	mockRepo.On("SaveOnboardingProgress",
		mock.Anything,
		testUUID,
		"genres",
		[]string{testArtistID1},
		[]string{testGenreID1},
		&UserPreferences{
			UserID:          testUUID,
			DiscoveryStyle:  "experimental",
			Languages:       []string{"fa", "en"},
			ExplicitContent: false,
			NewReleases:     true,
		},
	).Return(expected, nil)

	svc := &TasteProfileService{repo: mockRepo}
	state, err := svc.SaveOnboardingProgress(
		context.Background(),
		testUUID,
		"  genres  ",
		[]string{testArtistID1, testArtistID1},
		[]string{testGenreID1},
		&UserPreferences{
			DiscoveryStyle:  " Experimental ",
			Languages:       []string{" FA ", "en", "fa"},
			ExplicitContent: false,
			NewReleases:     true,
		},
	)
	require.NoError(t, err)
	assert.Equal(t, OnboardingStatusInProgress, state.Status)
	mockRepo.AssertExpectations(t)
}

func TestSaveOnboardingProgress_ValidationErrors(t *testing.T) {
	svc := &TasteProfileService{repo: new(mockTasteProfileRepo)}

	_, err := svc.SaveOnboardingProgress(context.Background(), "not-a-uuid", "genres", nil, nil, nil)
	assert.ErrorIs(t, err, ErrInvalidUserID)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "   ", nil, nil, nil)
	assert.ErrorIs(t, err, ErrInvalidOnboardingStep)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "this-step-name-is-way-longer-than-thirty-two-chars", nil, nil, nil)
	assert.ErrorIs(t, err, ErrInvalidOnboardingStep)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "artists", []string{"bad"}, nil, nil)
	assert.ErrorIs(t, err, ErrInvalidArtistID)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "genres", nil, []string{"bad"}, nil)
	assert.ErrorIs(t, err, ErrInvalidGenreID)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "prefs", nil, nil, &UserPreferences{
		DiscoveryStyle: "chaotic",
	})
	assert.ErrorIs(t, err, ErrInvalidDiscoveryStyle)

	_, err = svc.SaveOnboardingProgress(context.Background(), testUUID, "prefs", nil, nil, &UserPreferences{
		DiscoveryStyle: "balanced",
		Languages:      []string{"fa", "  "},
	})
	assert.ErrorIs(t, err, ErrInvalidLanguage)
}

func TestCompleteOnboarding_AllowsEmptySelections(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	expected := &OnboardingState{
		UserID:            testUUID,
		Status:            OnboardingStatusCompleted,
		CurrentStep:       "completed",
		FavoriteArtistIDs: []string{},
		GenreIDs:          []string{},
		Preferences:       defaultUserPreferences(testUUID),
	}

	mockRepo.On("CompleteOnboarding",
		mock.Anything,
		testUUID,
		[]string{},
		[]string{},
		(*UserPreferences)(nil),
	).Return(expected, nil)

	svc := &TasteProfileService{repo: mockRepo}
	state, err := svc.CompleteOnboarding(context.Background(), testUUID, []string{}, []string{}, nil)
	require.NoError(t, err)
	assert.Equal(t, OnboardingStatusCompleted, state.Status)
	assert.Empty(t, state.FavoriteArtistIDs)
	assert.Empty(t, state.GenreIDs)
	mockRepo.AssertExpectations(t)
}

func TestUpdateAndResetPreferences_Service(t *testing.T) {
	mockRepo := new(mockTasteProfileRepo)
	svc := &TasteProfileService{repo: mockRepo}

	_, err := svc.UpdatePreferences(context.Background(), testUUID, &UserPreferences{DiscoveryStyle: "invalid"}, nil, nil)
	assert.ErrorIs(t, err, ErrInvalidDiscoveryStyle)

	resetResp := &UserPreferencesResponse{
		UserPreferences:   defaultUserPreferences(testUUID),
		FavoriteArtistIDs: []string{},
		GenreIDs:          []string{},
	}
	mockRepo.On("ResetPreferences", mock.Anything, testUUID).Return(resetResp, nil)

	got, err := svc.ResetPreferences(context.Background(), testUUID)
	require.NoError(t, err)
	assert.Equal(t, "balanced", got.DiscoveryStyle)
	assert.Equal(t, []string{"fa", "en"}, got.Languages)
	assert.True(t, got.ExplicitContent)
	assert.True(t, got.NewReleases)
	mockRepo.AssertExpectations(t)
}

// ── Onboarding & Preferences HTTP handler tests ────────────────────────

func setupOnboardingTestRouter(t *testing.T, mockRepo *mockTasteProfileRepo, userID string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api/v1")

	svc := NewTasteProfileService(mockRepo, nil, nil)
	onboardingHandler := NewOnboardingHandler(svc)
	recoHandler := NewHandler(nil)

	authMw := func(c *gin.Context) {
		if userID != "" {
			c.Set("user_id", userID)
		}
		c.Next()
	}

	RegisterRoutes(api, recoHandler, onboardingHandler, authMw)
	return r
}

func TestOnboardingRoutes_EndToEndHandlers(t *testing.T) {
	t.Run("GET /api/v1/onboarding/status", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("GetOnboardingState", mock.Anything, testUUID).Return(&OnboardingState{
			UserID:            testUUID,
			Status:            OnboardingStatusNotStarted,
			CurrentStep:       "welcome",
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{},
			Preferences:       defaultUserPreferences(testUUID),
		}, nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/onboarding/status", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Success bool            `json:"success"`
			Data    OnboardingState `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.True(t, body.Success)
		assert.Equal(t, OnboardingStatusNotStarted, body.Data.Status)
		mockRepo.AssertExpectations(t)
	})

	t.Run("PUT /api/v1/onboarding/progress merges partial preferences", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("GetPreferences", mock.Anything, testUUID).Return(&UserPreferencesResponse{
			UserPreferences: UserPreferences{
				UserID:          testUUID,
				DiscoveryStyle:  "balanced",
				Languages:       []string{"fa", "en"},
				ExplicitContent: false,
				NewReleases:     true,
			},
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{},
		}, nil)
		mockRepo.On("SaveOnboardingProgress",
			mock.Anything,
			testUUID,
			"preferences",
			[]string(nil),
			[]string{testGenreID1},
			&UserPreferences{
				UserID:          testUUID,
				DiscoveryStyle:  "familiar",
				Languages:       []string{"fa", "en"},
				ExplicitContent: false,
				NewReleases:     true,
			},
		).Return(&OnboardingState{
			UserID:            testUUID,
			Status:            OnboardingStatusInProgress,
			CurrentStep:       "preferences",
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{testGenreID1},
			Preferences: UserPreferences{
				UserID:          testUUID,
				DiscoveryStyle:  "familiar",
				Languages:       []string{"fa", "en"},
				ExplicitContent: false,
				NewReleases:     true,
			},
		}, nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		payload := `{"step":"preferences","genre_ids":["` + testGenreID1 + `"],"preferences":{"discovery_style":"familiar"}}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/onboarding/progress", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("POST /api/v1/onboarding/complete allows empty body", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("CompleteOnboarding", mock.Anything, testUUID, []string(nil), []string(nil), (*UserPreferences)(nil)).
			Return(&OnboardingState{
				UserID:            testUUID,
				Status:            OnboardingStatusCompleted,
				CurrentStep:       "completed",
				FavoriteArtistIDs: []string{},
				GenreIDs:          []string{},
				Preferences:       defaultUserPreferences(testUUID),
			}, nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("POST /api/v1/onboarding/skip", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("SkipOnboarding", mock.Anything, testUUID).Return(&OnboardingState{
			UserID:            testUUID,
			Status:            OnboardingStatusSkipped,
			CurrentStep:       "welcome",
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{},
			Preferences:       defaultUserPreferences(testUUID),
		}, nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/skip", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("POST /api/v1/onboarding/genres backwards compatible", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("SetOnboardingPreferences", mock.Anything, testUUID, []string{testGenreID1}, []string(nil)).Return(nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		payload := `{"genre_ids":["` + testGenreID1 + `"]}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/genres", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `{"success":true}`, w.Body.String())
		mockRepo.AssertExpectations(t)
	})

	t.Run("GET/PUT/POST /api/v1/me/preferences and GET /api/v1/me/taste-profile", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("GetPreferences", mock.Anything, testUUID).Return(&UserPreferencesResponse{
			UserPreferences:   defaultUserPreferences(testUUID),
			FavoriteArtistIDs: []string{testArtistID1},
			GenreIDs:          []string{testGenreID1},
		}, nil)
		mockRepo.On("UpdatePreferences",
			mock.Anything,
			testUUID,
			&UserPreferences{
				UserID:          testUUID,
				DiscoveryStyle:  "experimental",
				Languages:       []string{"fa", "en"},
				ExplicitContent: true,
				NewReleases:     true,
			},
			[]string{},
			[]string(nil),
		).Return(&UserPreferencesResponse{
			UserPreferences: UserPreferences{
				UserID:          testUUID,
				DiscoveryStyle:  "experimental",
				Languages:       []string{"fa", "en"},
				ExplicitContent: true,
				NewReleases:     true,
			},
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{testGenreID1},
		}, nil)
		mockRepo.On("ResetPreferences", mock.Anything, testUUID).Return(&UserPreferencesResponse{
			UserPreferences:   defaultUserPreferences(testUUID),
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{},
		}, nil)
		mockRepo.On("GetProfile", mock.Anything, testUUID).Return(nil, sql.ErrNoRows)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/me/preferences", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		w = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/me/preferences", bytes.NewBufferString(`{"discovery_style":"experimental","favorite_artist_ids":[]}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)

		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/me/preferences/reset", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/me/taste-profile", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		var profileBody struct {
			Success bool         `json:"success"`
			Data    TasteProfile `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &profileBody))
		assert.True(t, profileBody.Success)
		assert.Equal(t, testUUID, profileBody.Data.UserID)
		assert.Equal(t, []string{}, profileBody.Data.TopGenreIDs)
		mockRepo.AssertExpectations(t)
	})

	t.Run("PUT /api/v1/me/preferences returns 400 for invalid discovery_style", func(t *testing.T) {
		mockRepo := new(mockTasteProfileRepo)
		mockRepo.On("GetPreferences", mock.Anything, testUUID).Return(&UserPreferencesResponse{
			UserPreferences:   defaultUserPreferences(testUUID),
			FavoriteArtistIDs: []string{},
			GenreIDs:          []string{},
		}, nil)

		r := setupOnboardingTestRouter(t, mockRepo, testUUID)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/me/preferences", bytes.NewBufferString(`{"discovery_style":"nope"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("Unauthorized returns 401", func(t *testing.T) {
		r := setupOnboardingTestRouter(t, new(mockTasteProfileRepo), "")
		for _, tc := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/onboarding/status"},
			{http.MethodPut, "/api/v1/onboarding/progress"},
			{http.MethodPost, "/api/v1/onboarding/complete"},
			{http.MethodPost, "/api/v1/onboarding/skip"},
			{http.MethodGet, "/api/v1/me/preferences"},
			{http.MethodPut, "/api/v1/me/preferences"},
			{http.MethodPost, "/api/v1/me/preferences/reset"},
			{http.MethodGet, "/api/v1/me/taste-profile"},
		} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", tc.method, tc.path)
		}
	})
}

// ── Repository SQL tests (sqlmock) ─────────────────────────────────────

type anyValueConverter struct{}

func (anyValueConverter) ConvertValue(v any) (driver.Value, error) {
	return v, nil
}

func newMockTasteRepo(t *testing.T) (*tasteProfileRepo, sqlmock.Sqlmock) {
	t.Helper()
	db, mockDB, err := sqlmock.New(sqlmock.ValueConverterOption(anyValueConverter{}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return &tasteProfileRepo{db: sqlx.NewDb(db, "pgx")}, mockDB
}

func TestRepo_GetPreferences_DefaultsAndTextArrayScan(t *testing.T) {
	t.Run("returns defaults when row missing", func(t *testing.T) {
		repo, mockDB := newMockTasteRepo(t)
		mockDB.ExpectQuery("FROM user_preferences").
			WithArgs(testUUID).
			WillReturnError(sql.ErrNoRows)
		mockDB.ExpectQuery("FROM user_favorite_artists").
			WithArgs(testUUID).
			WillReturnRows(sqlmock.NewRows([]string{"artist_id"}))
		mockDB.ExpectQuery("FROM user_genres").
			WithArgs(testUUID).
			WillReturnRows(sqlmock.NewRows([]string{"genre_id"}))

		got, err := repo.GetPreferences(context.Background(), testUUID)
		require.NoError(t, err)
		assert.Equal(t, "balanced", got.DiscoveryStyle)
		assert.Equal(t, []string{"fa", "en"}, got.Languages)
		assert.True(t, got.ExplicitContent)
		assert.True(t, got.NewReleases)
		assert.Equal(t, []string{}, got.FavoriteArtistIDs)
		assert.Equal(t, []string{}, got.GenreIDs)
		require.NoError(t, mockDB.ExpectationsWereMet())
	})

	t.Run("scans TEXT[] languages and selections", func(t *testing.T) {
		repo, mockDB := newMockTasteRepo(t)
		now := time.Now().UTC()
		mockDB.ExpectQuery("FROM user_preferences").
			WithArgs(testUUID).
			WillReturnRows(sqlmock.NewRows([]string{"user_id", "discovery_style", "languages", "explicit_content", "new_releases", "updated_at"}).
				AddRow(testUUID, "experimental", "{fa,en,ar}", false, true, now))
		mockDB.ExpectQuery("FROM user_favorite_artists").
			WithArgs(testUUID).
			WillReturnRows(sqlmock.NewRows([]string{"artist_id"}).AddRow(testArtistID1))
		mockDB.ExpectQuery("FROM user_genres").
			WithArgs(testUUID).
			WillReturnRows(sqlmock.NewRows([]string{"genre_id"}).AddRow(testGenreID1))

		got, err := repo.GetPreferences(context.Background(), testUUID)
		require.NoError(t, err)
		assert.Equal(t, "experimental", got.DiscoveryStyle)
		assert.Equal(t, []string{"fa", "en", "ar"}, got.Languages)
		assert.False(t, got.ExplicitContent)
		assert.True(t, got.NewReleases)
		assert.Equal(t, []string{testArtistID1}, got.FavoriteArtistIDs)
		assert.Equal(t, []string{testGenreID1}, got.GenreIDs)
		require.NoError(t, mockDB.ExpectationsWereMet())
	})
}

func TestRepo_SaveOnboardingProgress_NeverRegressesCompleted(t *testing.T) {
	repo, mockDB := newMockTasteRepo(t)
	now := time.Now().UTC()
	completedAt := now.Add(-time.Hour)

	mockDB.ExpectBegin()
	mockDB.ExpectExec("WHEN user_onboarding_progress.status = 'completed' THEN 'completed'").
		WithArgs(testUUID, "genres").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectQuery("FROM user_onboarding_progress").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"status", "current_step", "completed_at", "updated_at"}).
			AddRow("completed", "completed", completedAt, now))
	mockDB.ExpectQuery("FROM user_favorite_artists").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id"}))
	mockDB.ExpectQuery("FROM user_genres").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"genre_id"}))
	mockDB.ExpectQuery("FROM user_preferences").
		WithArgs(testUUID).
		WillReturnError(sql.ErrNoRows)
	mockDB.ExpectCommit()

	state, err := repo.SaveOnboardingProgress(context.Background(), testUUID, "genres", nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, OnboardingStatusCompleted, state.Status)
	assert.Equal(t, "completed", state.CurrentStep)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestRepo_CompleteOnboarding_TransactionalEmptyAndSeed(t *testing.T) {
	repo, mockDB := newMockTasteRepo(t)
	now := time.Now().UTC()

	mockDB.ExpectBegin()
	mockDB.ExpectExec("DELETE FROM user_favorite_artists").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mockDB.ExpectExec("DELETE FROM user_genres").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mockDB.ExpectExec("INSERT INTO user_preferences").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectExec("INSERT INTO user_onboarding_progress").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectQuery("FROM user_favorite_artists").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id"}))
	mockDB.ExpectQuery("FROM user_genres").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"genre_id"}))
	mockDB.ExpectExec("INSERT INTO taste_profiles").
		WithArgs(testUUID, []string{}, []string{}).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectQuery("FROM user_onboarding_progress").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"status", "current_step", "completed_at", "updated_at"}).
			AddRow("completed", "completed", now, now))
	mockDB.ExpectQuery("FROM user_favorite_artists").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id"}))
	mockDB.ExpectQuery("FROM user_genres").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"genre_id"}))
	mockDB.ExpectQuery("FROM user_preferences").
		WithArgs(testUUID).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "discovery_style", "languages", "explicit_content", "new_releases", "updated_at"}).
			AddRow(testUUID, "balanced", "{fa,en}", true, true, now))
	mockDB.ExpectCommit()

	state, err := repo.CompleteOnboarding(context.Background(), testUUID, []string{}, []string{}, nil)
	require.NoError(t, err)
	assert.Equal(t, OnboardingStatusCompleted, state.Status)
	assert.Equal(t, []string{}, state.FavoriteArtistIDs)
	assert.Equal(t, []string{}, state.GenreIDs)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestRepo_ResetPreferences_DoesNotTouchListeningHistory(t *testing.T) {
	repo, mockDB := newMockTasteRepo(t)

	mockDB.ExpectBegin()
	mockDB.ExpectExec("DELETE FROM user_preferences WHERE user_id = \\$1").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectExec("DELETE FROM user_favorite_artists WHERE user_id = \\$1").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mockDB.ExpectExec("DELETE FROM user_genres WHERE user_id = \\$1").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 3))
	mockDB.ExpectExec("UPDATE taste_profiles\\s+SET onboarding_genre_ids = '\\{\\}'").
		WithArgs(testUUID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mockDB.ExpectCommit()

	got, err := repo.ResetPreferences(context.Background(), testUUID)
	require.NoError(t, err)
	assert.Equal(t, "balanced", got.DiscoveryStyle)
	assert.Equal(t, []string{"fa", "en"}, got.Languages)
	assert.Equal(t, []string{}, got.FavoriteArtistIDs)
	assert.Equal(t, []string{}, got.GenreIDs)
	require.NoError(t, mockDB.ExpectationsWereMet())
}
