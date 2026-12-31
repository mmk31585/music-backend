package recommendation

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

type discoveryMockRepo struct {
	mockRepo
	discoveryTracks []TrackItem
}

func (m *discoveryMockRepo) GetDiscoveryTracks(_ context.Context, _ string, limit int) ([]TrackItem, error) {
	if limit > 0 && len(m.discoveryTracks) > limit {
		return m.discoveryTracks[:limit], nil
	}
	return m.discoveryTracks, nil
}

func TestForYou_ReservesDiscoverySlotsForUnplayedTracks(t *testing.T) {
	m := &discoveryMockRepo{
		discoveryTracks: []TrackItem{
			{ID: "gem-1", Title: "Unheard Gem 1", ArtistID: ptr("artist-g1")},
			{ID: "gem-2", Title: "Unheard Gem 2", ArtistID: ptr("artist-g2")},
			{ID: "gem-3", Title: "Unheard Gem 3", ArtistID: ptr("artist-g3")},
		},
	}

	// Build 10 high-scoring tracks from followed artists (score 5 + 4 = 9)
	followed := make([]TrackItem, 0, 10)
	for i := 1; i <= 10; i++ {
		followed = append(followed, TrackItem{
			ID:       fmt.Sprintf("fav-%d", i),
			Title:    fmt.Sprintf("Fav Track %d", i),
			ArtistID: ptr(fmt.Sprintf("artist-f%d", i)),
		})
	}

	m.On("GetFollowedArtistIDs", mock.Anything, "user-1", 10).Return([]string{"artist-f1"}, nil)
	m.On("GetTracksFromArtists", mock.Anything, []string{"artist-f1"}, 100).Return(followed, nil)
	m.On("GetTopArtistIDs", mock.Anything, "user-1", 10).Return([]string{"artist-f1"}, nil)
	m.On("GetTopGenres", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "user-1", 10).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{}, nil)
	m.On("GetRecentTracks", mock.Anything, "user-1", 5).Return([]TrackItem{}, nil)

	svc := NewService(m)
	res, err := svc.ForYou(context.Background(), "user-1", 8)
	assert.NoError(t, err)
	assert.Len(t, res, 8)

	gemCount := 0
	for _, it := range res {
		if it.ID == "gem-1" || it.ID == "gem-2" || it.ID == "gem-3" {
			gemCount++
		}
	}
	assert.GreaterOrEqual(t, gemCount, 2, "ForYou must reserve exploration slots for unplayed discovery tracks")
}

func TestHomeFeed_IncludesHiddenGemsAndTasteBreakerFromDiscovery(t *testing.T) {
	tracks := make([]TrackItem, 0, 30)
	genres := []string{"Rock", "Jazz", "Pop", "Electronic"}
	for i := 1; i <= 30; i++ {
		tracks = append(tracks, TrackItem{
			ID:       fmt.Sprintf("gem-%d", i),
			Title:    fmt.Sprintf("Hidden Gem %d", i),
			ArtistID: ptr(fmt.Sprintf("a-%d", i)),
			Genre:    ptr(genres[i%len(genres)]),
		})
	}
	m := &discoveryMockRepo{
		discoveryTracks: tracks,
	}

	m.On("GetRecentTracks", mock.Anything, "u1", 10).Return([]TrackItem{}, nil)
	m.On("GetPopularTracks", mock.Anything, 10).Return([]TrackItem{}, nil)
	m.On("GetFollowedArtistIDs", mock.Anything, "u1", 10).Return([]string{}, nil)
	m.On("GetTopArtistIDs", mock.Anything, "u1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "u1", 10).Return([]string{}, nil)
	m.On("GetTopGenres", mock.Anything, "u1", 5).Return([]string{"Pop"}, nil)
	m.On("GetTracksFromGenres", mock.Anything, []string{"Pop"}, 10).Return([]TrackItem{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "u1", 10).Return([]string{}, nil)
	m.On("GetLikedTrackIDs", mock.Anything, "u1", 3).Return([]string{}, nil)
	m.On("GetPopularTrackIDs", mock.Anything, 20).Return([]string{}, nil)
	m.On("GetBestTracks", mock.Anything, 20).Return([]TrackItem{}, nil)
	m.On("GetRecentTracks", mock.Anything, "u1", 5).Return([]TrackItem{}, nil)

	recSvc := NewService(m)
	feedSvc := NewHomeFeedService(m, nil, nil, recSvc)

	feed, err := feedSvc.BuildFeed(context.Background(), "u1")
	assert.NoError(t, err)
	assert.NotNil(t, feed)

	var foundTasteBreaker, foundHiddenGems bool
	for _, sec := range feed.Sections {
		if sec.ID == "taste_breaker" && len(sec.Items) > 0 {
			foundTasteBreaker = true
		}
		if sec.ID == "hidden_gems" && sec.ReasonCode == "discovery_unplayed" && len(sec.Items) > 0 {
			foundHiddenGems = true
		}
	}
	assert.True(t, foundTasteBreaker, "expected taste_breaker section seeded by unplayed discovery tracks")
	assert.True(t, foundHiddenGems, "expected hidden_gems section surfacing unplayed catalog tracks")
}

func TestShuffleTracksSeeded_RotatesDeterministically(t *testing.T) {
	items := make([]TrackItem, 0, 12)
	for i := 0; i < 12; i++ {
		items = append(items, TrackItem{ID: fmt.Sprintf("t-%d", i), Title: fmt.Sprintf("T%d", i)})
	}

	a1 := shuffleTracksSeeded(items, 1001)
	a2 := shuffleTracksSeeded(items, 1001)
	b := shuffleTracksSeeded(items, 2002)

	assert.Equal(t, a1, a2, "same seed must produce identical order")
	assert.NotEqual(t, a1, b, "different seeds should produce different order")
	assert.Len(t, b, len(items))
}
