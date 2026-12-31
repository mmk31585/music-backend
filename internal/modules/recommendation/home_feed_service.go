package recommendation

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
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

func timeOfDayBucket(hour int) string {
	switch {
	case hour >= 5 && hour < 12:
		return "morning"
	case hour >= 12 && hour < 17:
		return "afternoon"
	case hour >= 17 && hour < 21:
		return "evening"
	default:
		return "night"
	}
}

func forYouTitleFa(bucket string) string {
	switch bucket {
	case "morning":
		return "انتخاب\u200cهای صبحگاهی برای تو"
	case "afternoon":
		return "انتخاب\u200cهای نیم\u200cروز برای تو"
	case "evening":
		return "انتخاب\u200cهای عصرگاهی برای تو"
	default:
		return "انتخاب\u200cهای شبانه برای تو"
	}
}

func stableSeedHash(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

func rotateStrings(items []string, offset int) []string {
	n := len(items)
	if n <= 1 {
		return append([]string(nil), items...)
	}
	shift := offset % n
	if shift < 0 {
		shift += n
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = items[(i+shift)%n]
	}
	return out
}

func effectiveHour(opts HomeFeedOptions, now time.Time) int {
	if opts.Hour != nil && *opts.Hour >= 0 && *opts.Hour <= 23 {
		return *opts.Hour
	}
	return now.Hour()
}

func buildRotationHash(userID string, opts HomeFeedOptions, now time.Time) (string, uint64) {
	bucket := timeOfDayBucket(effectiveHour(opts, now))
	parts := []string{userID, now.Format("2006-01-02"), bucket, opts.Seed}
	if opts.Refresh && opts.Seed == "" {
		parts = append(parts, fmt.Sprintf("%d", now.UnixNano()))
	}
	return bucket, stableSeedHash(parts...)
}

func isOutsideTopGenre(track TrackItem, topGenre string) bool {
	if track.Genre == nil || strings.TrimSpace(*track.Genre) == "" {
		return false
	}
	topTrimmed := strings.ToLower(strings.TrimSpace(topGenre))
	if topTrimmed == "" {
		return true
	}
	trackGenre := strings.ToLower(strings.TrimSpace(*track.Genre))
	topFamilies := ClassifyGenreFamilies(topGenre)
	trackFamilies := ClassifyGenreFamilies(*track.Genre)
	if len(topFamilies) == 0 || len(trackFamilies) == 0 {
		return trackGenre != topTrimmed
	}
	topSet := make(map[string]struct{}, len(topFamilies))
	for _, f := range topFamilies {
		topSet[f] = struct{}{}
	}
	for _, f := range trackFamilies {
		if _, ok := topSet[f]; ok {
			return false
		}
	}
	return true
}

func shuffleTracksSeeded(items []TrackItem, seed uint64) []TrackItem {
	if len(items) <= 1 {
		return append([]TrackItem(nil), items...)
	}
	out := append([]TrackItem(nil), items...)
	s := seed
	if s == 0 {
		s = 0x9e3779b97f4a7c15
	}
	for i := len(out) - 1; i > 0; i-- {
		// xorshift64* for deterministic, dependency-free shuffling per rotation hash
		s ^= s >> 12
		s ^= s << 25
		s ^= s >> 27
		j := int((s * 2685821657736338717) % uint64(i+1))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (h *HomeFeedService) BuildFeed(ctx context.Context, userID string) (*HomeFeedResponse, error) {
	return h.BuildFeedWithOptions(ctx, userID, HomeFeedOptions{})
}

func (h *HomeFeedService) BuildFeedWithOptions(ctx context.Context, userID string, opts HomeFeedOptions) (*HomeFeedResponse, error) {
	now := time.Now()
	bucket, rotHash := buildRotationHash(userID, opts, now)
	ctx = withHomeFeedOptions(ctx, opts)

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

	shownInPrimaryShelves := make(map[string]struct{})
	var recentSection *HomeFeedSection
	var forYouSection *HomeFeedSection
	var middleSections []HomeFeedSection

	// 1. Recently played (anchored first)
	recent, recentErr := h.repo.GetRecentTracks(ctx, userID, 10)
	if recentErr == nil && len(recent) > 0 {
		recent = dedupeTracks(recent, shownInPrimaryShelves)
		if len(recent) > 0 {
			recentSection = &HomeFeedSection{
				ID:         "recently_played",
				Title:      "Recently Played",
				TitleFa:    "پخش\u200cشده\u200cهای اخیر",
				Subtitle:   "Continue where you left off",
				Type:       "track",
				ReasonCode: "recent_history",
				Items:      recent,
			}
		}
	}

	// Track top recently played IDs so "Because you listened to..." avoids repeating them.
	recentTop := make(map[string]struct{}, 2)
	for i := 0; i < len(recent) && i < 2; i++ {
		recentTop[recent[i].ID] = struct{}{}
	}

	// 2. Trending
	var rawPopular []TrackItem
	if popular, err := h.repo.GetPopularTracks(ctx, 10); err == nil && len(popular) > 0 {
		rawPopular = append([]TrackItem(nil), popular...)
		popular = dedupeTracks(DiversifyByArtist(popular, 2, 10), shownInPrimaryShelves)
		if len(popular) > 0 {
			middleSections = append(middleSections, HomeFeedSection{
				ID:         "trending",
				Title:      "Trending",
				TitleFa:    "داغ\u200cترین\u200cهای این لحظه",
				Subtitle:   "Popular right now",
				Type:       "track",
				ReasonCode: "trending",
				Items:      popular,
			})
		}
	}

	// 3. For You (time-of-day aware)
	var rawForYou []TrackItem
	if forYou, err := h.svc.ForYou(ctx, userID, 10); err == nil && len(forYou) > 0 {
		rawForYou = append([]TrackItem(nil), forYou...)
		forYou = dedupeTracks(DiversifyByArtist(forYou, 2, 10), shownInPrimaryShelves)
		if len(forYou) > 0 {
			forYouSection = &HomeFeedSection{
				ID:         "for_you",
				Title:      "For You",
				TitleFa:    forYouTitleFa(bucket),
				Subtitle:   "Personalized picks",
				Type:       "track",
				ReasonCode: "personalized_for_you",
				Items:      forYou,
			}
		}
	}

	// 4. From your favorite artists (taste profile TopArtistIDs)
	if len(profile.TopArtistIDs) > 0 {
		if artistTracks, err := h.repo.GetTracksFromArtists(ctx, profile.TopArtistIDs, 10); err == nil && len(artistTracks) > 0 {
			artistTracks = shuffleTracksSeeded(artistTracks, rotHash^0x11)
			artistTracks = dedupeTracks(DiversifyByArtist(artistTracks, 2, 10), shownInPrimaryShelves)
			if len(artistTracks) > 0 {
				middleSections = append(middleSections, HomeFeedSection{
					ID:         "from_your_artists",
					Title:      "More from your favorite artists",
					TitleFa:    "بیشتر از هنرمندان محبوبت",
					Subtitle:   "Based on your listening",
					Type:       "track",
					ReasonCode: "favorite_artists",
					Items:      artistTracks,
				})
			}
		}
	}

	// 5. Because you listened to X (rotated high-affinity seed tracks)
	seedPool := append([]string(nil), profile.SeedTrackIDs...)
	if len(seedPool) == 0 {
		if likedIDs, err := h.repo.GetLikedTrackIDs(ctx, userID, 3); err == nil && len(likedIDs) > 0 {
			seedPool = likedIDs
		} else if len(recent) > 0 {
			for i := 0; i < len(recent) && i < 3; i++ {
				seedPool = append(seedPool, recent[i].ID)
			}
		}
	}

	// Prefer seeds not already at the top of Recently Played.
	filteredSeeds := make([]string, 0, len(seedPool))
	for _, id := range seedPool {
		if _, isTop := recentTop[id]; !isTop {
			filteredSeeds = append(filteredSeeds, id)
		}
	}
	if len(filteredSeeds) > 0 {
		seedPool = filteredSeeds
	}
	if len(seedPool) > 1 {
		seedPool = rotateStrings(seedPool, int(rotHash%uint64(len(seedPool))))
	}

	maxSeeds := 2
	addedSeeds := 0
	for _, seedID := range seedPool {
		if addedSeeds >= maxSeeds {
			break
		}

		seedItems, err := h.repo.GetTracksByIDs(ctx, []string{seedID})
		if err != nil || len(seedItems) == 0 {
			continue
		}
		seedTrack := seedItems[0]

		var similar []TrackItem
		if h.mlClient != nil && h.mlClient.IsAvailable() {
			mlCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
			results, mlErr := h.mlClient.GetSimilarTracks(mlCtx, seedID, 10, nil)
			cancel()
			if mlErr == nil && len(results) > 0 {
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
			applySimilarJitter(similar)
			similar = dedupeTracks(DiversifyByArtist(similar, 2, 10), shownInPrimaryShelves)
			if len(similar) > 0 {
				shortID := seedID
				if len(shortID) > 8 {
					shortID = shortID[:8]
				}
				artistName := ""
				if seedTrack.ArtistName != nil {
					artistName = *seedTrack.ArtistName
				}
				middleSections = append(middleSections, HomeFeedSection{
					ID:             fmt.Sprintf("because_of_%s", shortID),
					Title:          fmt.Sprintf("Because you listened to %s", seedTrack.Title),
					TitleFa:        fmt.Sprintf("چون «%s» را گوش دادی", seedTrack.Title),
					Subtitle:       "Tracks with a similar vibe",
					Type:           "track",
					ReasonCode:     "seed_similarity",
					SeedTrackTitle: seedTrack.Title,
					SeedArtistName: artistName,
					Items:          similar,
					SeedTrack:      &seedTrack,
				})
				addedSeeds++
			}
		}
	}

	// 6. Popular in your genres
	var topGenre string
	if genres, err := h.repo.GetTopGenres(ctx, userID, 5); err == nil && len(genres) > 0 {
		topGenre = genres[0]
		if genreTracks, err := h.repo.GetTracksFromGenres(ctx, genres, 10); err == nil && len(genreTracks) > 0 {
			genreTracks = shuffleTracksSeeded(genreTracks, rotHash^0x22)
			genreTracks = dedupeTracks(DiversifyByArtist(genreTracks, 2, 10), shownInPrimaryShelves)
			if len(genreTracks) > 0 {
				middleSections = append(middleSections, HomeFeedSection{
					ID:         "your_genres",
					Title:      "Popular in your genres",
					TitleFa:    "محبوب در سبک\u200cهای تو",
					Subtitle:   "Favorites across your sound",
					Type:       "track",
					ReasonCode: "top_genres",
					Items:      genreTracks,
				})
			}
		}
	}

	// 6b. Pull unplayed / least-played discovery tracks once for Hidden Gems + Taste Breaker
	var discoveryPool []TrackItem
	if dr, ok := h.repo.(discoveryRepo); ok {
		if disc, err := dr.GetDiscoveryTracks(ctx, userID, 40); err == nil && len(disc) > 0 {
			discoveryPool = disc
		}
	}

	// 7. Taste breaker — exploration shelf outside user's top-1 genre
	var tasteBreakerCandidates []TrackItem
	for _, pool := range [][]TrackItem{discoveryPool, rawPopular, rawForYou} {
		for _, t := range pool {
			if _, used := shownInPrimaryShelves[t.ID]; used {
				continue
			}
			if isOutsideTopGenre(t, topGenre) {
				tasteBreakerCandidates = append(tasteBreakerCandidates, t)
			}
		}
	}
	if len(tasteBreakerCandidates) < 4 {
		if best, err := h.repo.GetBestTracks(ctx, 20); err == nil {
			for _, t := range best {
				if _, used := shownInPrimaryShelves[t.ID]; used {
					continue
				}
				if isOutsideTopGenre(t, topGenre) {
					tasteBreakerCandidates = append(tasteBreakerCandidates, t)
				}
			}
		}
	}
	if len(tasteBreakerCandidates) > 0 {
		tasteBreaker := dedupeTracks(DiversifyByArtist(tasteBreakerCandidates, 2, 10), shownInPrimaryShelves)
		if len(tasteBreaker) > 0 {
			middleSections = append(middleSections, HomeFeedSection{
				ID:         "taste_breaker",
				Title:      "Step Outside Your Usual",
				TitleFa:    "کشف تازه بیرون از عادت",
				Subtitle:   "Fresh picks beyond your top genre",
				Type:       "track",
				ReasonCode: "taste_breaker",
				Items:      tasteBreaker,
			})
		}
	}

	// 8. Hidden Gems — dedicated row of unplayed / least-played tracks from across the entire catalog
	if len(discoveryPool) > 0 {
		unseen := make([]TrackItem, 0, len(discoveryPool))
		for _, t := range discoveryPool {
			if _, used := shownInPrimaryShelves[t.ID]; !used {
				unseen = append(unseen, t)
			}
		}
		gems := dedupeTracks(DiversifyByArtist(unseen, 2, 10), shownInPrimaryShelves)
		if len(gems) > 0 {
			middleSections = append(middleSections, HomeFeedSection{
				ID:         "hidden_gems",
				Title:      "Hidden Gems",
				TitleFa:    "کشف‌های کمتر شنیده‌شده",
				Subtitle:   "Tracks you haven't explored yet",
				Type:       "track",
				ReasonCode: "discovery_unplayed",
				Items:      gems,
			})
		}
	}

	// Dynamically interleave middle shelves by time-bucket / refresh hash
	if len(middleSections) > 1 {
		shift := int((rotHash >> 8) % uint64(len(middleSections)))
		rotated := make([]HomeFeedSection, len(middleSections))
		for i := range middleSections {
			rotated[i] = middleSections[(i+shift)%len(middleSections)]
		}
		middleSections = rotated
	}

	sections := make([]HomeFeedSection, 0, len(middleSections)+2)
	if recentSection != nil {
		sections = append(sections, *recentSection)
	}
	if forYouSection != nil {
		sections = append(sections, *forYouSection)
	}
	sections = append(sections, middleSections...)

	return &HomeFeedResponse{Sections: sections}, nil
}
