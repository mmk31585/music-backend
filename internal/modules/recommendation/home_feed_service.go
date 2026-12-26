package recommendation

import (
	"context"
	"fmt"
	"sort"
	"time"
)

type HomeFeedService struct {
	repo       Repository
	profileSvc *TasteProfileService
	mlClient   *SimilarityMLClient
	svc        Service
}

func NewHomeFeedService(repo Repository, profileSvc *TasteProfileService, mlClient *SimilarityMLClient, svc Service) *HomeFeedService {
	return &HomeFeedService{repo: repo, profileSvc: profileSvc, mlClient: mlClient, svc: svc}
}

func dedupeTracks(tracks []TrackItem, seen map[string]struct{}) []TrackItem {
	out := make([]TrackItem, 0, len(tracks))
	for _, t := range tracks {
		if _, exists := seen[t.ID]; exists {
			continue
		}
		seen[t.ID] = struct{}{}
		out = append(out, t)
	}
	return out
}

func (h *HomeFeedService) BuildFeed(ctx context.Context, userID string) (*HomeFeedResponse, error) {
	var profile *TasteProfile
	if h.profileSvc != nil {
		profile, _ = h.profileSvc.GetOrInitProfile(ctx, userID)
		if profile == nil {
			if err := h.profileSvc.RecomputeProfile(ctx, userID); err == nil {
				if refreshed, refErr := h.profileSvc.GetOrInitProfile(ctx, userID); refErr == nil && refreshed != nil {
					profile = refreshed
				}
			}
		} else if profile.LastComputedAt.IsZero() || time.Since(profile.LastComputedAt) > 5*time.Minute {
			go func(uid string) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				_ = h.profileSvc.RecomputeProfile(bgCtx, uid)
			}(userID)
		}
	}
	if profile == nil {
		profile = &TasteProfile{}
	}

	var sections []HomeFeedSection
	seen := make(map[string]struct{})

	// 1. Recently played
	recent, recentErr := h.repo.GetRecentTracks(ctx, userID, 10)
	if recentErr == nil && len(recent) > 0 {
		sections = append(sections, HomeFeedSection{
			ID: "recently_played", Title: "Recently Played", Subtitle: "Continue where you left off",
			Type: "track", Items: recent,
		})
	}

	// 2. Trending
	if popular, err := h.repo.GetPopularTracks(ctx, 10); err == nil && len(popular) > 0 {
		popular = dedupeTracks(popular, seen)
		if len(popular) > 0 {
			sections = append(sections, HomeFeedSection{
				ID: "trending", Title: "Trending", Subtitle: "Popular right now",
				Type: "track", Items: popular,
			})
		}
	}

	// 3. For You
	if forYou, err := h.svc.ForYou(ctx, userID, 10); err == nil && len(forYou) > 0 {
		forYou = dedupeTracks(DiversifyByArtist(forYou, 2, 10), seen)
		if len(forYou) > 0 {
			sections = append(sections, HomeFeedSection{
				ID: "for_you", Title: "For You", Subtitle: "Personalized picks",
				Type: "track", Items: forYou,
			})
		}
	}

	// 4. From your favorite artists (taste profile TopArtistIDs)
	if len(profile.TopArtistIDs) > 0 {
		if artistTracks, err := h.repo.GetTracksFromArtists(ctx, profile.TopArtistIDs, 10); err == nil && len(artistTracks) > 0 {
			artistTracks = dedupeTracks(artistTracks, seen)
			if len(artistTracks) > 0 {
				sections = append(sections, HomeFeedSection{
					ID: "from_your_artists", Title: "More from your favorite artists", Subtitle: "Based on your listening",
					Type: "track", Items: artistTracks,
				})
			}
		}
	}

	// 5. Because you listened to X (seed track similarity)
	seedIDs := profile.SeedTrackIDs
	if len(seedIDs) == 0 {
		if likedIDs, err := h.repo.GetLikedTrackIDs(ctx, userID, 3); err == nil && len(likedIDs) > 0 {
			seedIDs = likedIDs
		} else if len(recent) > 0 {
			for i := 0; i < len(recent) && i < 3; i++ {
				seedIDs = append(seedIDs, recent[i].ID)
			}
		}
	}

	maxSeeds := 2
	for i, seedID := range seedIDs {
		if i >= maxSeeds {
			break
		}

		seedItems, err := h.repo.GetTracksByIDs(ctx, []string{seedID})
		if err != nil || len(seedItems) == 0 {
			continue
		}
		seedTrack := seedItems[0]

		var similar []TrackItem
		if h.mlClient != nil {
			if results, mlErr := h.mlClient.GetSimilarTracks(ctx, seedID, 10, nil); mlErr == nil && len(results) > 0 {
				ids := make([]string, len(results))
				for j, r := range results {
					ids[j] = r.TrackID
				}
				if tracks, err := h.repo.GetTracksByIDs(ctx, ids); err == nil {
					idOrder := make(map[string]int, len(ids))
					for j, id := range ids {
						idOrder[id] = j
					}
					sort.Slice(tracks, func(a, b int) bool {
						return idOrder[tracks[a].ID] < idOrder[tracks[b].ID]
					})
					similar = tracks
				}
			}
		}

		if len(similar) == 0 {
			if meta, metaErr := h.repo.GetTrackMeta(ctx, seedID); metaErr == nil {
				if tracks, simErr := h.repo.GetSimilarTracksByMeta(ctx, seedID, meta.ArtistID, meta.AlbumID, meta.Genre, 10); simErr == nil {
					similar = tracks
				}
			}
		}

		if len(similar) > 0 {
			similar = dedupeTracks(DiversifyByArtist(similar, 2, 10), seen)
			if len(similar) > 0 {
				shortID := seedID
				if len(shortID) > 8 {
					shortID = shortID[:8]
				}
				sections = append(sections, HomeFeedSection{
					ID:        fmt.Sprintf("because_of_%s", shortID),
					Title:     fmt.Sprintf("Because you listened to %s", seedTrack.Title),
					Type:      "track",
					Items:     similar,
					SeedTrack: &seedTrack,
				})
			}
		}
	}

	// 6. Popular in your genres
	if genres, err := h.repo.GetTopGenres(ctx, userID, 5); err == nil && len(genres) > 0 {
		if genreTracks, err := h.repo.GetTracksFromGenres(ctx, genres, 10); err == nil && len(genreTracks) > 0 {
			genreTracks = dedupeTracks(DiversifyByArtist(genreTracks, 2, 10), seen)
			if len(genreTracks) > 0 {
				sections = append(sections, HomeFeedSection{
					ID: "your_genres", Title: "Popular in your genres",
					Type: "track", Items: genreTracks,
				})
			}
		}
	}

	if sections == nil {
		sections = []HomeFeedSection{}
	}

	return &HomeFeedResponse{Sections: sections}, nil
}
