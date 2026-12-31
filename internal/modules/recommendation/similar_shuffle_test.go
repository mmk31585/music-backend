package recommendation

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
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
