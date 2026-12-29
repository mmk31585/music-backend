package recommendation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestGetPersonalizedTracks_UsesSeedTracksWhenAvailable(t *testing.T) {
	mockRepo := new(mockRepo)
	mockTasteRepo := new(mockTasteProfileRepo)
	profileSvc := NewTasteProfileService(mockTasteRepo, nil, nil)
	svc := &HomeRecommendationService{
		profileService: profileSvc,
		mlClient:       nil,
		repo:           mockRepo,
	}

	userID := "u1"
	seedID := "track-seed-1"

	mockTasteRepo.On("GetProfile", mock.Anything, userID).Return(&TasteProfile{
		UserID:       userID,
		SeedTrackIDs: []string{seedID},
	}, nil)

	mockRepo.On("GetRecentTracks", mock.Anything, userID, 20).Return([]TrackItem{}, nil)
	mockRepo.On("GetLikedTrackIDs", mock.Anything, userID, 100).Return([]string{}, nil)
	mockRepo.On("GetTrackMeta", mock.Anything, seedID).Return(&TrackMeta{
		ID: seedID, ArtistID: ptr("artist-1"), AlbumID: nil, Genre: ptr("rock"),
	}, nil)

	expected := []TrackItem{
		{ID: "similar-1", Title: "Similar Track 1", ArtistName: ptr("A1")},
		{ID: "similar-2", Title: "Similar Track 2", ArtistName: ptr("A2")},
	}
	mockRepo.On("GetSimilarTracksByMeta", mock.Anything, seedID, ptr("artist-1"), (*string)(nil), ptr("rock"), 10).
		Return(expected, nil)

	items, err := svc.GetPersonalizedTracks(context.Background(), userID, 10)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	assert.Equal(t, "Similar Track 1", items[0].Title)
	mockRepo.AssertExpectations(t)
	mockTasteRepo.AssertExpectations(t)
}

func TestGetPersonalizedTracks_FallsBackToOnboardingGenres(t *testing.T) {
	mockRepo := new(mockRepo)
	mockTasteRepo := new(mockTasteProfileRepo)
	profileSvc := NewTasteProfileService(mockTasteRepo, nil, nil)
	svc := &HomeRecommendationService{
		profileService: profileSvc,
		mlClient:       nil,
		repo:           mockRepo,
	}

	userID := "u1"
	genreIDs := []string{"genre-jazz-id", "genre-blues-id"}

	mockTasteRepo.On("GetProfile", mock.Anything, userID).Return(&TasteProfile{
		UserID:             userID,
		SeedTrackIDs:       []string{},
		OnboardingGenreIDs: genreIDs,
	}, nil)

	mockRepo.On("GetRecentTracks", mock.Anything, userID, 20).Return([]TrackItem{}, nil)
	mockRepo.On("GetLikedTrackIDs", mock.Anything, userID, 100).Return([]string{}, nil)
	mockRepo.On("GetGenreNames", mock.Anything, genreIDs).Return([]string{"Jazz", "Blues"}, nil)

	expected := []TrackItem{
		{ID: "g1", Title: "Jazz Track", Genre: ptr("Jazz")},
		{ID: "g2", Title: "Blues Track", Genre: ptr("Blues")},
	}
	mockRepo.On("GetTracksFromGenres", mock.Anything, []string{"Jazz", "Blues"}, 20).Return(expected, nil)

	items, err := svc.GetPersonalizedTracks(context.Background(), userID, 10)

	assert.NoError(t, err)
	assert.Len(t, items, 2)
	mockRepo.AssertExpectations(t)
	mockTasteRepo.AssertExpectations(t)
}

func TestGetPersonalizedTracks_ExcludesRecentlyPlayedAndLiked(t *testing.T) {
	mockRepo := new(mockRepo)
	mockTasteRepo := new(mockTasteProfileRepo)
	profileSvc := NewTasteProfileService(mockTasteRepo, nil, nil)
	svc := &HomeRecommendationService{
		profileService: profileSvc,
		mlClient:       nil,
		repo:           mockRepo,
	}

	userID := "u1"
	seedID := "track-seed-1"

	mockTasteRepo.On("GetProfile", mock.Anything, userID).Return(&TasteProfile{
		UserID:       userID,
		SeedTrackIDs: []string{seedID},
	}, nil)

	mockRepo.On("GetRecentTracks", mock.Anything, userID, 20).Return([]TrackItem{
		{ID: "recent-1"},
	}, nil)
	mockRepo.On("GetLikedTrackIDs", mock.Anything, userID, 100).Return([]string{
		"liked-1",
	}, nil)

	mockRepo.On("GetTrackMeta", mock.Anything, seedID).Return(&TrackMeta{
		ID: seedID, ArtistID: ptr("artist-1"), AlbumID: nil, Genre: ptr("rock"),
	}, nil)

	similarTracks := []TrackItem{
		{ID: "recent-1", Title: "Recently Played"},
		{ID: "liked-1", Title: "Already Liked"},
		{ID: "fresh-1", Title: "Fresh Track"},
	}
	mockRepo.On("GetSimilarTracksByMeta", mock.Anything, seedID, ptr("artist-1"), (*string)(nil), ptr("rock"), 10).
		Return(similarTracks, nil)

	items, err := svc.GetPersonalizedTracks(context.Background(), userID, 10)

	assert.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "Fresh Track", items[0].Title)
	mockRepo.AssertExpectations(t)
	mockTasteRepo.AssertExpectations(t)
}

func TestGetPersonalizedTracks_ExcludesLibrarySaved(t *testing.T) {
	mockRepo := new(mockRepo)
	mockTasteRepo := new(mockTasteProfileRepo)
	profileSvc := NewTasteProfileService(mockTasteRepo, nil, nil)
	svc := &HomeRecommendationService{
		profileService: profileSvc,
		mlClient:       nil,
		repo:           mockRepo,
	}

	userID := "u1"
	seedID := "track-seed-1"

	mockTasteRepo.On("GetProfile", mock.Anything, userID).Return(&TasteProfile{
		UserID:       userID,
		SeedTrackIDs: []string{seedID},
	}, nil)

	mockRepo.On("GetRecentTracks", mock.Anything, userID, 20).Return([]TrackItem{}, nil)
	mockRepo.On("GetLikedTrackIDs", mock.Anything, userID, 100).Return([]string{}, nil)

	mockRepo.On("GetTrackMeta", mock.Anything, seedID).Return(&TrackMeta{
		ID: seedID, ArtistID: ptr("artist-1"), AlbumID: nil, Genre: ptr("rock"),
	}, nil)

	expected := []TrackItem{
		{ID: "fresh-1", Title: "Fresh Track", ArtistName: ptr("A1")},
	}
	mockRepo.On("GetSimilarTracksByMeta", mock.Anything, seedID, ptr("artist-1"), (*string)(nil), ptr("rock"), 10).
		Return(expected, nil)

	items, err := svc.GetPersonalizedTracks(context.Background(), userID, 10)

	assert.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "Fresh Track", items[0].Title)
	mockRepo.AssertExpectations(t)
	mockTasteRepo.AssertExpectations(t)
}

func TestHomeFeedService_BuildFeed_NilProfile(t *testing.T) {
	mRepo := new(mockRepo)
	mTasteRepo := new(mockTasteProfileRepo)
	mSvc := new(mockService)
	profileSvc := NewTasteProfileService(mTasteRepo, nil, nil)
	feedSvc := NewHomeFeedService(mRepo, profileSvc, nil, mSvc)

	userID := "u-nil-profile"

	// Simulate GetProfile returning error so GetOrInitProfile returns (nil, err).
	mTasteRepo.On("GetProfile", mock.Anything, userID).Return((*TasteProfile)(nil), assert.AnError)

	mRepo.On("GetRecentTracks", mock.Anything, userID, 10).Return([]TrackItem{}, nil)
	mRepo.On("GetPopularTracks", mock.Anything, 10).Return([]TrackItem{{ID: "p1", Title: "Pop"}}, nil)
	mSvc.On("ForYou", mock.Anything, userID, 10).Return([]TrackItem{}, nil)
	mRepo.On("GetLikedTrackIDs", mock.Anything, userID, 3).Return([]string{}, nil)
	mRepo.On("GetTopGenres", mock.Anything, userID, 5).Return([]string{}, nil)
	mRepo.On("GetBestTracks", mock.Anything, 20).Return([]TrackItem{}, nil)

	resp, err := feedSvc.BuildFeed(context.Background(), userID)

	assert.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Len(t, resp.Sections, 1)
	assert.Equal(t, "trending", resp.Sections[0].ID)
	assert.Equal(t, "trending", resp.Sections[0].ReasonCode)
	assert.NotEmpty(t, resp.Sections[0].TitleFa)
	mRepo.AssertExpectations(t)
	mTasteRepo.AssertExpectations(t)
	mSvc.AssertExpectations(t)
}

func TestHomeFeedService_CrossShelfDedupe_SeedRotation_AndTasteBreaker(t *testing.T) {
	mRepo := new(mockRepo)
	mTasteRepo := new(mockTasteProfileRepo)
	mSvc := new(mockService)
	profileSvc := NewTasteProfileService(mTasteRepo, nil, nil)
	feedSvc := NewHomeFeedService(mRepo, profileSvc, nil, mSvc)

	userID := "u-upgrade"
	mTasteRepo.On("GetProfile", mock.Anything, userID).Return(&TasteProfile{
		UserID:       userID,
		TopArtistIDs: []string{"a1"},
		SeedTrackIDs: []string{"recent-1", "seed-a", "seed-b", "seed-c"},
		TopGenreIDs:  []string{"g-pop"},
	}, nil)

	// recent-1 is at top of Recently Played, so seed rotation must skip it.
	mRepo.On("GetRecentTracks", mock.Anything, userID, 10).Return([]TrackItem{
		{ID: "recent-1", Title: "Recent 1", ArtistID: ptr("a1"), Genre: ptr("Pop")},
		{ID: "dup-global", Title: "Shared Track", ArtistID: ptr("a2"), Genre: ptr("Pop")},
	}, nil)
	// Trending includes dup-global (must be deduped) and jazz-pop (outside top-1 genre Pop).
	mRepo.On("GetPopularTracks", mock.Anything, 10).Return([]TrackItem{
		{ID: "dup-global", Title: "Shared Track", ArtistID: ptr("a2"), Genre: ptr("Pop")},
		{ID: "trend-1", Title: "Trend 1", ArtistID: ptr("a2"), Genre: ptr("Pop")},
		{ID: "trend-2", Title: "Trend 2", ArtistID: ptr("a2"), Genre: ptr("Pop")},
		{ID: "trend-3", Title: "Trend 3", ArtistID: ptr("a2"), Genre: ptr("Pop")},
	}, nil)
	mSvc.On("ForYou", mock.Anything, userID, 10).Return([]TrackItem{
		{ID: "trend-1", Title: "Trend 1", ArtistID: ptr("a2"), Genre: ptr("Pop")},
		{ID: "fy-1", Title: "ForYou 1", ArtistID: ptr("a3"), Genre: ptr("Pop")},
	}, nil)
	mRepo.On("GetTracksFromArtists", mock.Anything, []string{"a1"}, 10).Return([]TrackItem{
		{ID: "fy-1", Title: "ForYou 1", ArtistID: ptr("a3"), Genre: ptr("Pop")},
		{ID: "art-1", Title: "Artist Track", ArtistID: ptr("a1"), Genre: ptr("Pop")},
	}, nil)

	// Any rotated seed returns its track & similar tracks.
	for _, s := range []string{"seed-a", "seed-b", "seed-c"} {
		mRepo.On("GetTracksByIDs", mock.Anything, []string{s}).Return([]TrackItem{
			{ID: s, Title: "Title " + s, ArtistID: ptr("a4"), ArtistName: ptr("Seed Artist"), Genre: ptr("Pop")},
		}, nil)
		mRepo.On("GetTrackMeta", mock.Anything, s).Return(&TrackMeta{
			ID: s, ArtistID: ptr("a4"), Genre: ptr("Pop"),
		}, nil)
		mRepo.On("GetSimilarTracksByMeta", mock.Anything, s, ptr("a4"), (*string)(nil), ptr("Pop"), 10).Return([]TrackItem{
			{ID: "sim-" + s, Title: "Sim " + s, ArtistID: ptr("a5"), Genre: ptr("Pop")},
		}, nil)
	}

	mRepo.On("GetTopGenres", mock.Anything, userID, 5).Return([]string{"Pop"}, nil)
	mRepo.On("GetTracksFromGenres", mock.Anything, []string{"Pop"}, 10).Return([]TrackItem{
		{ID: "gen-1", Title: "Genre 1", ArtistID: ptr("a6"), Genre: ptr("Pop")},
	}, nil)
	// Best tracks include outside-genre tracks (Jazz/Rock) AND a Pop track (must be excluded from taste_breaker).
	mRepo.On("GetBestTracks", mock.Anything, 20).Return([]TrackItem{
		{ID: "tb-pop", Title: "Still Pop", ArtistID: ptr("a7"), Genre: ptr("Synth-Pop")},
		{ID: "tb-jazz", Title: "Late Night Jazz", ArtistID: ptr("a8"), Genre: ptr("Jazz")},
		{ID: "tb-rock", Title: "Desert Rock", ArtistID: ptr("a9"), Genre: ptr("Rock")},
	}, nil)

	morning := 8
	feedMorning, err := feedSvc.BuildFeedWithOptions(context.Background(), userID, HomeFeedOptions{Hour: &morning, Seed: "s1"})
	assert.NoError(t, err)
	assert.NotNil(t, feedMorning)

	// Verify global cross-shelf deduplication and taste_breaker metadata.
	seen := make(map[string]string)
	var foundTasteBreaker *HomeFeedSection
	var seedSections []HomeFeedSection
	for i := range feedMorning.Sections {
		sec := feedMorning.Sections[i]
		assert.NotEmpty(t, sec.TitleFa, "section %s must have TitleFa", sec.ID)
		assert.NotEmpty(t, sec.ReasonCode, "section %s must have ReasonCode", sec.ID)
		if sec.ID == "taste_breaker" {
			foundTasteBreaker = &feedMorning.Sections[i]
		}
		if sec.ReasonCode == "seed_similarity" {
			seedSections = append(seedSections, sec)
			assert.NotEqual(t, "recent-1", sec.SeedTrack.ID, "must not pin top recently played track as seed")
			assert.NotEmpty(t, sec.SeedTrackTitle)
			assert.NotEmpty(t, sec.SeedArtistName)
		}
		for _, tr := range sec.Items {
			prev, dup := seen[tr.ID]
			assert.False(t, dup, "track %s duplicated between %s and %s", tr.ID, prev, sec.ID)
			seen[tr.ID] = sec.ID
		}
	}

	assert.Len(t, seedSections, 2, "must cap rotated seed sections to 2")
	assert.NotNil(t, foundTasteBreaker, "taste_breaker shelf should be present")
	assert.Equal(t, "کشف تازه بیرون از عادت", foundTasteBreaker.TitleFa)
	for _, tr := range foundTasteBreaker.Items {
		assert.NotEqual(t, "tb-pop", tr.ID, "taste_breaker must exclude top-1 genre family")
	}
	assert.Len(t, foundTasteBreaker.Items, 2)

	// Changing seed must rotate seed selection or middle shelf ordering.
	feedOther, err := feedSvc.BuildFeedWithOptions(context.Background(), userID, HomeFeedOptions{Hour: &morning, Seed: "s2"})
	assert.NoError(t, err)
	assert.NotNil(t, feedOther)
	var order1, order2 []string
	for _, s := range feedMorning.Sections {
		order1 = append(order1, s.ID)
	}
	for _, s := range feedOther.Sections {
		order2 = append(order2, s.ID)
	}
	assert.NotEqual(t, order1, order2, "different rotation seeds should vary middle shelf order or seed selection")
}
