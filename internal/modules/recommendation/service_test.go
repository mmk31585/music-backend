package recommendation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/mmk31585/music-backend/internal/config"
)

type mockRepo struct {
	mock.Mock
}

func (m *mockRepo) GetPopularTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetBestTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetRecentTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, userID, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetTrackMeta(ctx context.Context, trackID string) (*TrackMeta, error) {
	args := m.Called(ctx, trackID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*TrackMeta), args.Error(1)
}

func (m *mockRepo) GetSimilarTracksByMeta(ctx context.Context, trackID string, artistID, albumID, genre *string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, trackID, artistID, albumID, genre, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetTracksByArtist(ctx context.Context, artistID string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, artistID, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetTracksByGenre(ctx context.Context, genre string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, genre, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetFollowedArtistIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	args := m.Called(ctx, userID, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetTopArtistIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	args := m.Called(ctx, userID, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetTopGenres(ctx context.Context, userID string, limit int) ([]string, error) {
	args := m.Called(ctx, userID, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetLikedTrackIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	args := m.Called(ctx, userID, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetGenreNames(ctx context.Context, genreIDs []string) ([]string, error) {
	args := m.Called(ctx, genreIDs)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetAllUserPlayedTrackIDs(ctx context.Context, userID string) ([]string, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetPopularGenreIDs(ctx context.Context, limit int) ([]string, error) {
	args := m.Called(ctx, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetTracksFromArtists(ctx context.Context, artistIDs []string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, artistIDs, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetTracksFromGenres(ctx context.Context, genres []string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, genres, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetTracksByIDs(ctx context.Context, trackIDs []string) ([]TrackItem, error) {
	args := m.Called(ctx, trackIDs)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetPopularTrackIDs(ctx context.Context, limit int) ([]string, error) {
	args := m.Called(ctx, limit)
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetCoListenTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, userID, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetRecentlyPlayedIDs(ctx context.Context, userID string, hours int) ([]string, error) {
	args := m.Called(ctx, userID, hours)
	return args.Get(0).([]string), args.Error(1)
}

func (m *mockRepo) GetSimilarTracksByCooccurrence(ctx context.Context, trackID string, limit int) ([]TrackItem, error) {
	args := m.Called(ctx, trackID, limit)
	return args.Get(0).([]TrackItem), args.Error(1)
}

func (m *mockRepo) GetUserAffinities(ctx context.Context, userID string, targetType string, limit int) ([]UserAffinity, error) {
	args := m.Called(ctx, userID, targetType, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]UserAffinity), args.Error(1)
}

func ptr(s string) *string { return &s }

func TestPopularTracks_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	expected := []TrackItem{
		{ID: "t1", Title: "Track 1", ArtistName: ptr("A1")},
		{ID: "t2", Title: "Track 2", ArtistName: ptr("A2")},
	}
	m.On("GetPopularTracks", mock.Anything, 10).Return(expected, nil)

	items, err := svc.PopularTracks(context.Background(), 10)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	assert.Equal(t, "Track 1", items[0].Title)
	m.AssertExpectations(t)
}

func TestPopularTracks_DefaultLimit(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetPopularTracks", mock.Anything, 20).Return([]TrackItem{}, nil)

	items, err := svc.PopularTracks(context.Background(), 0)
	assert.NoError(t, err)
	assert.Empty(t, items)
	m.AssertExpectations(t)
}

func TestPopularTracks_InvalidLimit(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	_, err := svc.PopularTracks(context.Background(), 200)
	assert.ErrorIs(t, err, ErrInvalidLimit)
}

func TestSimilarTracks_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	artistID := "artist-1"
	genre := "Pop"
	m.On("GetTrackMeta", mock.Anything, "t1").Return(&TrackMeta{
		ID: "t1", ArtistID: &artistID, AlbumID: nil, Genre: &genre,
	}, nil)
	m.On("GetSimilarTracksByMeta", mock.Anything, "t1", &artistID, (*string)(nil), &genre, 16).
		Return([]TrackItem{
			{ID: "t2", Title: "Similar 1"},
			{ID: "t3", Title: "Similar 2"},
		}, nil)

	items, err := svc.SimilarTracks(context.Background(), "t1", 5)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	m.AssertExpectations(t)
}

func TestSimilarTracks_NotFound(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetTrackMeta", mock.Anything, "missing").Return(nil, ErrTrackNotFound)

	_, err := svc.SimilarTracks(context.Background(), "missing", 5)
	assert.ErrorIs(t, err, ErrTrackNotFound)
	m.AssertExpectations(t)
}

func TestTracksByArtist_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetTracksByArtist", mock.Anything, "artist-1", 10).Return([]TrackItem{
		{ID: "t1", Title: "A-Track"},
	}, nil)

	items, err := svc.TracksByArtist(context.Background(), "artist-1", 10)
	assert.NoError(t, err)
	assert.Len(t, items, 1)
	m.AssertExpectations(t)
}

func TestTracksByGenre_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetTracksByGenre", mock.Anything, "Pop", 10).Return([]TrackItem{
		{ID: "t1", Title: "Pop Track"},
	}, nil)

	items, err := svc.TracksByGenre(context.Background(), "Pop", 10)
	assert.NoError(t, err)
	assert.Len(t, items, 1)
	m.AssertExpectations(t)
}

func TestForYou_Basic(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	tracks := []TrackItem{
		{ID: "t1", Title: "Track 1", ArtistID: ptr("a1")},
		{ID: "t2", Title: "Track 2", ArtistID: ptr("a2")},
	}
	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{"t1", "t2"}, nil)
	m.On("GetTracksByIDs", mock.Anything, []string{"t1", "t2"}).Return(tracks, nil)
	m.On("GetBestTracks", mock.Anything, 20).Return([]TrackItem{}, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{}, nil)

	items, err := svc.ForYou(context.Background(), "user-1", 10)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	m.AssertExpectations(t)
}

func TestForYou_WithExclusions(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	tracks := []TrackItem{
		{ID: "t1", Title: "Liked Track", ArtistID: ptr("a1")},
		{ID: "t2", Title: "Fresh Track", ArtistID: ptr("a2")},
	}
	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{"t1"}, nil)
	m.On("GetTrackMeta", mock.Anything, "t1").Return(&TrackMeta{
		ID: "t1", ArtistID: ptr("a1"), AlbumID: nil, Genre: ptr("Pop"),
	}, nil)
	m.On("GetSimilarTracksByMeta", mock.Anything, "t1", ptr("a1"), (*string)(nil), ptr("Pop"), 20).
		Return([]TrackItem{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{"t1", "t2"}, nil)
	m.On("GetTracksByIDs", mock.Anything, []string{"t1", "t2"}).Return(tracks, nil)
	m.On("GetBestTracks", mock.Anything, 20).Return([]TrackItem{}, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{}, nil)

	items, err := svc.ForYou(context.Background(), "user-1", 10)

	assert.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "t2", items[0].ID)
	m.AssertExpectations(t)
}

func TestForYou_RecencyPenaltyAndBestBackfill(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{"t-recent", "t-fresh"}, nil)
	m.On("GetTracksByIDs", mock.Anything, []string{"t-recent", "t-fresh"}).Return([]TrackItem{
		{ID: "t-recent", Title: "Recently Played", ArtistID: ptr("a1")},
		{ID: "t-fresh", Title: "Fresh Track", ArtistID: ptr("a2")},
	}, nil)
	m.On("GetBestTracks", mock.Anything, 10).Return([]TrackItem{
		{ID: "t-backfill", Title: "Best Backfill", ArtistID: ptr("a3")},
	}, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{
		{ID: "t-recent", Title: "Recently Played", ArtistID: ptr("a1")},
	}, nil)

	items, err := svc.ForYou(context.Background(), "user-1", 5)

	assert.NoError(t, err)
	assert.Len(t, items, 3)
	// t-fresh (1.0) > t-backfill (0.5) > t-recent (1.0 * 0.35 = 0.35)
	assert.Equal(t, "t-fresh", items[0].ID)
	assert.Equal(t, "t-backfill", items[1].ID)
	assert.Equal(t, "t-recent", items[2].ID)
	m.AssertExpectations(t)
}

func TestForYou_RepoError(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return(nil, errors.New("db down"))

	_, err := svc.ForYou(context.Background(), "user-1", 10)
	assert.ErrorContains(t, err, "db down")
}

func TestBestTracks_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetBestTracks", mock.Anything, 10).Return([]TrackItem{
		{ID: "t1", Title: "Best 1"},
	}, nil)

	items, err := svc.BestTracks(context.Background(), 10)
	assert.NoError(t, err)
	assert.Len(t, items, 1)
	m.AssertExpectations(t)
}

func TestRecentTracks_Success(t *testing.T) {
	m := new(mockRepo)
	svc := NewService(m)

	m.On("GetRecentTracks", mock.Anything, "user-1", 10).Return([]TrackItem{
		{ID: "t1", Title: "Recent 1"},
	}, nil)

	items, err := svc.RecentTracks(context.Background(), "user-1", 10)
	assert.NoError(t, err)
	assert.Len(t, items, 1)
	m.AssertExpectations(t)
}

func TestForYou_BoundedJitterAndAIRerankFallback(t *testing.T) {
	m := new(mockRepo)
	tracks := []TrackItem{
		{ID: "t1", Title: "One", ArtistID: ptr("a1")},
		{ID: "t2", Title: "Two", ArtistID: ptr("a2")},
		{ID: "t3", Title: "Three", ArtistID: ptr("a3")},
	}
	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{"t1", "t2", "t3"}, nil)
	m.On("GetTracksByIDs", mock.Anything, []string{"t1", "t2", "t3"}).Return(tracks, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{}, nil)

	// AI server returns custom ranking
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AIRecommendationResponse{
			RecommendationID: "r1",
			Strategy:         "context_aware",
			Tracks: []AIRecommendationItem{
				{TrackID: "t3", Rank: 1, Score: 0.99},
				{TrackID: "t1", Rank: 2, Score: 0.85},
				{TrackID: "t2", Rank: 3, Score: 0.70},
			},
		})
	}))
	defer srv.Close()

	client := NewAIClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		RequestTimeout: 5 * time.Second,
	})
	svc := WithAIClient(NewService(m), client)

	morning := 9
	ctx := withHomeFeedOptions(context.Background(), HomeFeedOptions{Hour: &morning, Seed: "fixed"})
	items, err := svc.ForYou(ctx, "user-1", 3)
	assert.NoError(t, err)
	assert.Len(t, items, 3)
	assert.Equal(t, "t3", items[0].ID)

	// Verify jitter stays bounded within ±25% of base score 1.0
	for _, it := range items {
		assert.NotNil(t, it.Score)
		assert.GreaterOrEqual(t, *it.Score, 0.75)
		assert.LessOrEqual(t, *it.Score, 1.25)
	}
	m.AssertExpectations(t)
}

func TestForYou_AIRerankTimesOutAndFallsBackDeterministically(t *testing.T) {
	m := new(mockRepo)
	tracks := []TrackItem{
		{ID: "t1", Title: "Alpha", ArtistID: ptr("a1")},
		{ID: "t2", Title: "Beta", ArtistID: ptr("a2")},
	}
	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{"t1", "t2"}, nil)
	m.On("GetTracksByIDs", mock.Anything, []string{"t1", "t2"}).Return(tracks, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{}, nil)

	// Slow server exceeding 1800ms timeout
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	client := NewAIClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		RequestTimeout: 5 * time.Second,
	})
	svc := WithAIClient(NewService(m), client)

	start := time.Now()
	items, err := svc.ForYou(context.Background(), "user-1", 2)
	elapsed := time.Since(start)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	assert.Less(t, elapsed, 2500*time.Millisecond, "AI rerank must time out near 1800ms and fall back cleanly")
}
