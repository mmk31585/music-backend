package recommendation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mmk31585/music-backend/internal/config"
)

func f64Ptr(f float64) *float64 { return &f }

func TestSimilarTracksWithExclude_PrioritizesUnplayedAndDiversifies(t *testing.T) {
	seed := "seed-track"
	artistA := "artist-a"
	artistB := "artist-b"
	artistC := "artist-c"

	pool := []TrackItem{
		{ID: "t1", ArtistID: strPtr(artistA), Title: "A1", Score: f64Ptr(10)},
		{ID: "t2", ArtistID: strPtr(artistA), Title: "A2", Score: f64Ptr(9.9)},
		{ID: "t3", ArtistID: strPtr(artistB), Title: "B1", Score: f64Ptr(9.8)},
		{ID: "t4", ArtistID: strPtr(artistC), Title: "C1", Score: f64Ptr(9.7)},
		{ID: "t5", ArtistID: strPtr(artistB), Title: "B2", Score: f64Ptr(9.6)},
	}

	repo := new(mockRepo)
	meta := &TrackMeta{ID: seed, ArtistID: strPtr(artistA), Genre: strPtr("pop")}
	repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
	repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return(pool, nil)

	svc := NewService(repo).(*service)
	got, err := svc.SimilarTracksWithExclude(context.Background(), seed, 3, []string{"t1", "t2"})
	require.NoError(t, err)
	require.Len(t, got, 3)

	ids := []string{got[0].ID, got[1].ID, got[2].ID}
	assert.NotContains(t, ids, seed)
	assert.Contains(t, ids, "t3")
	assert.Contains(t, ids, "t4")
	assert.Contains(t, ids, "t5")
}

func TestSimilarTracksWithExclude_BackfillsWhenPoolExhausted(t *testing.T) {
	seed := "seed-track"
	pool := []TrackItem{
		{ID: seed, ArtistID: strPtr("a1"), Score: f64Ptr(10)},
		{ID: "t1", ArtistID: strPtr("a1"), Score: f64Ptr(9)},
		{ID: "t2", ArtistID: strPtr("a2"), Score: f64Ptr(8)},
		{ID: "t3", ArtistID: strPtr("a3"), Score: f64Ptr(7)},
	}

	repo := new(mockRepo)
	meta := &TrackMeta{ID: seed, Genre: strPtr("rock")}
	repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
	repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return(pool, nil)

	svc := NewService(repo).(*service)
	got, err := svc.SimilarTracksWithExclude(context.Background(), seed, 3, []string{"t1", "t2"})
	require.NoError(t, err)
	require.Len(t, got, 3)

	// Unplayed track t3 must come first; seed track must never appear.
	assert.Equal(t, "t3", got[0].ID)
	for _, it := range got {
		assert.NotEqual(t, seed, it.ID)
	}
}

func TestSimilarTracksWithExclude_VariesOrderAcrossCalls(t *testing.T) {
	seed := "seed-track"
	items := make([]TrackItem, 0, 12)
	for i := 0; i < 12; i++ {
		items = append(items, TrackItem{
			ID:       fmt.Sprintf("t-%d", i),
			ArtistID: strPtr(fmt.Sprintf("artist-%d", i)),
			Score:    f64Ptr(10.0),
		})
	}

	repo := new(mockRepo)
	meta := &TrackMeta{ID: seed, Genre: strPtr("pop")}
	repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
	repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return(items, nil)

	svc := NewService(repo).(*service)
	first, err := svc.SimilarTracksWithExclude(context.Background(), seed, 6, nil)
	require.NoError(t, err)
	firstSig := fmt.Sprintf("%s,%s,%s,%s,%s,%s", first[0].ID, first[1].ID, first[2].ID, first[3].ID, first[4].ID, first[5].ID)

	sawDifferent := false
	for attempt := 0; attempt < 8; attempt++ {
		next, err := svc.SimilarTracksWithExclude(context.Background(), seed, 6, nil)
		require.NoError(t, err)
		sig := fmt.Sprintf("%s,%s,%s,%s,%s,%s", next[0].ID, next[1].ID, next[2].ID, next[3].ID, next[4].ID, next[5].ID)
		if sig != firstSig {
			sawDifferent = true
			break
		}
	}
	assert.True(t, sawDifferent, "expected jittered similar tracks to vary order across repeated calls")
}

func TestSimilarTracksWithExclude_MLBlendAndFallback(t *testing.T) {
	t.Run("blends partial ML results with repo metadata fallback", func(t *testing.T) {
		seed := "seed-track"
		var mlHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mlHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(similarTracksResponse{
				Tracks: []SimilarTrackResult{
					{TrackID: seed, SimilarityScore: 1.0}, // must be filtered
					{TrackID: "ml-1", SimilarityScore: 0.92},
					{TrackID: "excluded-1", SimilarityScore: 0.85}, // must be filtered
				},
			})
		}))
		defer srv.Close()

		mlClient := NewSimilarityMLClient(config.MLServiceConfig{
			Enabled:        true,
			BaseURL:        srv.URL,
			RequestTimeout: 2 * time.Second,
		})

		repo := new(mockRepo)
		meta := &TrackMeta{ID: seed, Genre: strPtr("pop")}
		repo.On("GetTracksByIDs", mock.Anything, []string{"ml-1"}).Return([]TrackItem{
			{ID: "ml-1", ArtistID: strPtr("artist-ml"), Title: "ML One"},
		}, nil)
		repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
		repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return([]TrackItem{
			{ID: "ml-1", ArtistID: strPtr("artist-ml"), Title: "ML One", Score: f64Ptr(9)}, // dup must not repeat
			{ID: "fb-1", ArtistID: strPtr("artist-fb1"), Title: "Fallback One", Score: f64Ptr(8)},
			{ID: "fb-2", ArtistID: strPtr("artist-fb2"), Title: "Fallback Two", Score: f64Ptr(7)},
		}, nil)

		svc := WithSimilarityMLClient(NewService(repo), mlClient).(*service)
		got, err := svc.SimilarTracksWithExclude(context.Background(), seed, 3, []string{"excluded-1"})
		require.NoError(t, err)
		require.Len(t, got, 3)
		assert.Equal(t, int32(1), mlHits.Load())
		assert.Equal(t, "ml-1", got[0].ID)

		ids := []string{got[0].ID, got[1].ID, got[2].ID}
		assert.ElementsMatch(t, []string{"ml-1", "fb-1", "fb-2"}, ids)
	})

	t.Run("falls back to repo metadata when ML errors", func(t *testing.T) {
		seed := "seed-track"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		defer srv.Close()

		mlClient := NewSimilarityMLClient(config.MLServiceConfig{
			Enabled:        true,
			BaseURL:        srv.URL,
			RequestTimeout: 2 * time.Second,
		})

		repo := new(mockRepo)
		meta := &TrackMeta{ID: seed, Genre: strPtr("rock")}
		repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
		repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return([]TrackItem{
			{ID: "fb-1", ArtistID: strPtr("a1"), Score: f64Ptr(9)},
			{ID: "fb-2", ArtistID: strPtr("a2"), Score: f64Ptr(8)},
		}, nil)

		svc := WithSimilarityMLClient(NewService(repo), mlClient).(*service)
		got, err := svc.SimilarTracksWithExclude(context.Background(), seed, 2, nil)
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.ElementsMatch(t, []string{"fb-1", "fb-2"}, []string{got[0].ID, got[1].ID})
	})

	t.Run("skips disabled ML client completely", func(t *testing.T) {
		seed := "seed-track"
		var mlHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mlHits.Add(1)
			http.Error(w, "should not be called", http.StatusInternalServerError)
		}))
		defer srv.Close()

		mlClient := NewSimilarityMLClient(config.MLServiceConfig{
			Enabled:        false,
			BaseURL:        srv.URL,
			RequestTimeout: 2 * time.Second,
		})

		repo := new(mockRepo)
		meta := &TrackMeta{ID: seed, Genre: strPtr("jazz")}
		repo.On("GetTrackMeta", mock.Anything, seed).Return(meta, nil)
		repo.On("GetSimilarTracksByMeta", mock.Anything, seed, meta.ArtistID, meta.AlbumID, meta.Genre, mock.AnythingOfType("int")).Return([]TrackItem{
			{ID: "fb-1", ArtistID: strPtr("a1"), Score: f64Ptr(9)},
		}, nil)

		svc := WithSimilarityMLClient(NewService(repo), mlClient).(*service)
		got, err := svc.SimilarTracksWithExclude(context.Background(), seed, 1, nil)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "fb-1", got[0].ID)
		assert.Equal(t, int32(0), mlHits.Load())
	})
}
