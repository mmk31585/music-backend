package recommendation

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"sort"
	"strings"
	"time"
)

var ErrInvalidLimit = errors.New("invalid limit")

const (
	forYouJitterBound    = 0.25 // ±25% exploration jitter so recommendations genuinely rotate across refreshes
	similarJitterBound   = 0.15 // ±15% exploration jitter so similar mode never loops A↔B↔C
	maxSimilarExcludeIDs = 200
	aiRerankTimeout      = 1800 * time.Millisecond
)

type recOptionsContextKey struct{}

func withHomeFeedOptions(ctx context.Context, opts HomeFeedOptions) context.Context {
	return context.WithValue(ctx, recOptionsContextKey{}, opts)
}

func homeFeedOptionsFromContext(ctx context.Context) HomeFeedOptions {
	if ctx == nil {
		return HomeFeedOptions{}
	}
	if opts, ok := ctx.Value(recOptionsContextKey{}).(HomeFeedOptions); ok {
		return opts
	}
	return HomeFeedOptions{}
}

type Service interface {
	PopularTracks(ctx context.Context, limit int) ([]TrackItem, error)
	BestTracks(ctx context.Context, limit int) ([]TrackItem, error)
	RecentTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error)
	SimilarTracks(ctx context.Context, trackID string, limit int) ([]TrackItem, error)
	TracksByArtist(ctx context.Context, artistID string, limit int) ([]TrackItem, error)
	TracksByGenre(ctx context.Context, genre string, limit int) ([]TrackItem, error)
	ForYou(ctx context.Context, userID string, limit int) ([]TrackItem, error)
}

type service struct {
	repo     Repository
	aiClient *AIClient
	mlClient *SimilarityMLClient
}

func NewService(repo Repository) Service {
	return &service{repo: repo}
}

// WithAIClient attaches the optional Python ai-service client. When nil, disabled,
// or unreachable, all recommendation methods seamlessly use Go's built-in engine.
func WithAIClient(svc Service, client *AIClient) Service {
	if s, ok := svc.(*service); ok {
		s.aiClient = client
	}
	return svc
}

// WithSimilarityMLClient attaches the optional Python similarity ML client. When nil,
// disabled, or unavailable, SimilarTracksWithExclude seamlessly falls back to Go's
// metadata-based similarity engine.
func WithSimilarityMLClient(svc Service, client *SimilarityMLClient) Service {
	if s, ok := svc.(*service); ok {
		s.mlClient = client
	}
	return svc
}

func normalizeLimit(limit int) (int, error) {
	if limit == 0 {
		return 20, nil
	}
	if limit < 0 || limit > 100 {
		return 0, ErrInvalidLimit
	}
	return limit, nil
}

func (s *service) PopularTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.repo.GetPopularTracks(ctx, limit)
}

func (s *service) BestTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.repo.GetBestTracks(ctx, limit)
}

func (s *service) RecentTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.repo.GetRecentTracks(ctx, userID, limit)
}

func (s *service) SimilarTracks(ctx context.Context, trackID string, limit int) ([]TrackItem, error) {
	return s.SimilarTracksWithExclude(ctx, trackID, limit, nil)
}

func (s *service) SimilarTracksWithExclude(ctx context.Context, trackID string, limit int, excludeRaw []string) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}

	excludeSet := buildExcludeSet(excludeRaw, maxSimilarExcludeIDs)
	excludeSet[trackID] = struct{}{}

	var result []TrackItem
	seen := make(map[string]struct{}, limit)

	if s.mlClient != nil && s.mlClient.Enabled() {
		excludeIDs := make([]string, 0, len(excludeSet))
		for id := range excludeSet {
			excludeIDs = append(excludeIDs, id)
		}
		mlLimit := limit * 2
		if mlLimit > 100 {
			mlLimit = 100
		}
		if mlRes, mlErr := s.mlClient.GetSimilarTracks(ctx, trackID, mlLimit, excludeIDs); mlErr == nil && len(mlRes) > 0 {
			mlIDs := make([]string, 0, len(mlRes))
			mlScores := make(map[string]float64, len(mlRes))
			for _, r := range mlRes {
				if r.TrackID == "" || r.TrackID == trackID {
					continue
				}
				if _, excluded := excludeSet[r.TrackID]; excluded {
					continue
				}
				if _, dup := mlScores[r.TrackID]; dup {
					continue
				}
				mlScores[r.TrackID] = r.SimilarityScore
				mlIDs = append(mlIDs, r.TrackID)
			}
			if len(mlIDs) > 0 {
				if mlTracks, err := s.repo.GetTracksByIDs(ctx, mlIDs); err == nil && len(mlTracks) > 0 {
					byID := make(map[string]TrackItem, len(mlTracks))
					for _, t := range mlTracks {
						sc := mlScores[t.ID]
						t.Score = &sc
						byID[t.ID] = t
					}
					ordered := make([]TrackItem, 0, len(mlIDs))
					for _, id := range mlIDs {
						if t, ok := byID[id]; ok {
							ordered = append(ordered, t)
						}
					}
					result = DiversifyByArtist(ordered, 1, limit)
					for _, t := range result {
						seen[t.ID] = struct{}{}
					}
				}
			}
		}
	}

	if len(result) >= limit {
		return result, nil
	}

	meta, err := s.repo.GetTrackMeta(ctx, trackID)
	if err != nil {
		if len(result) > 0 {
			return result, nil
		}
		return nil, err
	}

	poolLimit := limit*3 + len(excludeSet)
	if poolLimit > 100 {
		poolLimit = 100
	}

	items, err := s.repo.GetSimilarTracksByMeta(ctx, trackID, meta.ArtistID, meta.AlbumID, meta.Genre, poolLimit)
	if err != nil {
		if len(result) > 0 {
			return result, nil
		}
		return nil, err
	}

	// Prefer unplayed candidates; keep excluded tracks (except the seed track)
	// as overflow only when the pool cannot fill limit.
	unplayed := make([]TrackItem, 0, len(items))
	overflow := make([]TrackItem, 0)
	for _, it := range items {
		if it.ID == trackID {
			continue
		}
		if _, already := seen[it.ID]; already {
			continue
		}
		if _, excluded := excludeSet[it.ID]; excluded {
			overflow = append(overflow, it)
			continue
		}
		unplayed = append(unplayed, it)
	}

	applySimilarJitter(unplayed)
	// Preserve the 1-per-artist cap across the ML -> metadata fallback boundary.
	usedArtists := make(map[string]struct{}, len(result))
	for _, t := range result {
		if t.ArtistID != nil && *t.ArtistID != "" {
			usedArtists[*t.ArtistID] = struct{}{}
		}
	}
	if len(usedArtists) > 0 {
		freshArtists := make([]TrackItem, 0, len(unplayed))
		sameArtists := make([]TrackItem, 0)
		for _, it := range unplayed {
			if it.ArtistID != nil && *it.ArtistID != "" {
				if _, dup := usedArtists[*it.ArtistID]; dup {
					sameArtists = append(sameArtists, it)
					continue
				}
			}
			freshArtists = append(freshArtists, it)
		}
		unplayed = append(freshArtists, sameArtists...)
	}
	result = append(result, DiversifyByArtist(unplayed, 1, limit-len(result))...)
	if len(result) < limit && len(overflow) > 0 {
		applySimilarJitter(overflow)
		result = append(result, DiversifyByArtist(overflow, 1, limit-len(result))...)
	}
	return result, nil
}

func buildExcludeSet(raw []string, maxCount int) map[string]struct{} {
	out := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		if len(out) >= maxCount {
			break
		}
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		out[id] = struct{}{}
	}
	return out
}

func applySimilarJitter(items []TrackItem) {
	if len(items) <= 1 {
		return
	}
	type scoredItem struct {
		item   TrackItem
		jitter float64
	}
	scored := make([]scoredItem, len(items))
	for i, it := range items {
		base := 0.0
		if it.Score != nil {
			base = *it.Score
		}
		delta := (rand.Float64()*2 - 1) * similarJitterBound
		scored[i] = scoredItem{
			item:   it,
			jitter: base * (1.0 + delta),
		}
		if base == 0 {
			scored[i].jitter = delta
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].jitter > scored[j].jitter
	})
	for i := range scored {
		items[i] = scored[i].item
	}
}

func (s *service) TracksByArtist(ctx context.Context, artistID string, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.repo.GetTracksByArtist(ctx, artistID, limit)
}

func (s *service) TracksByGenre(ctx context.Context, genre string, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}
	return s.repo.GetTracksByGenre(ctx, genre, limit)
}

func (s *service) ForYou(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	limit, err := normalizeLimit(limit)
	if err != nil {
		return nil, err
	}

	candidates := make(map[string]*scoredTrack)

	addItems := func(items []TrackItem, weight float64) {
		for _, item := range items {
			entry, exists := candidates[item.ID]
			if !exists {
				candidates[item.ID] = &scoredTrack{
					Item:  item,
					Score: weight,
				}
				continue
			}
			entry.Score += weight
		}
	}

	// 1. Followed artist
	followedArtistIDs, err := s.repo.GetFollowedArtistIDs(ctx, userID, 10)
	if err != nil {
		return nil, err
	}
	if len(followedArtistIDs) > 0 {
		items, err := s.repo.GetTracksFromArtists(ctx, followedArtistIDs, 100)
		if err != nil {
			return nil, err
		}
		addItems(items, 5)
	}

	// 2. Top artist from listening history
	topArtistIDs, err := s.repo.GetTopArtistIDs(ctx, userID, 10)
	if err != nil {
		return nil, err
	}
	if len(topArtistIDs) > 0 {
		items, err := s.repo.GetTracksFromArtists(ctx, topArtistIDs, 100)
		if err != nil {
			return nil, err
		}
		addItems(items, 4)
	}

	// 3. Top genres from history
	topGenres, err := s.repo.GetTopGenres(ctx, userID, 10)
	if err != nil {
		return nil, err
	}
	if len(topGenres) > 0 {
		items, err := s.repo.GetTracksFromGenres(ctx, topGenres, 100)
		if err != nil {
			return nil, err
		}
		addItems(items, 3)
	}

	// 4. Similar to liked tracks
	likedTrackIDs, err := s.repo.GetLikedTrackIDs(ctx, userID, 10)
	if err != nil {
		return nil, err
	}
	for _, likedTrackID := range likedTrackIDs {
		meta, err := s.repo.GetTrackMeta(ctx, likedTrackID)
		if err != nil {
			if errors.Is(err, ErrTrackNotFound) {
				continue
			}
			return nil, err
		}

		items, err := s.repo.GetSimilarTracksByMeta(ctx, likedTrackID, meta.ArtistID, meta.AlbumID, meta.Genre, 20)
		if err != nil {
			return nil, err
		}
		addItems(items, 4)
	}

	// 5. Global popularity boost
	popularIDs, err := s.repo.GetPopularTrackIDs(ctx, 20)
	if err != nil {
		return nil, err
	}
	if len(popularIDs) > 0 {
		items, err := s.repo.GetTracksByIDs(ctx, popularIDs)
		if err != nil {
			return nil, err
		}
		addItems(items, 1)
	}

	// 5b. Full-catalog discovery injection: pull unplayed/least-played tracks
	// so hidden catalog entries can actually surface even if they aren't from
	// the user's top artists or genres yet.
	var discoveryIDs map[string]struct{}
	if dr, ok := s.repo.(discoveryRepo); ok {
		if disc, discErr := dr.GetDiscoveryTracks(ctx, userID, limit); discErr == nil && len(disc) > 0 {
			discoveryIDs = make(map[string]struct{}, len(disc))
			for _, item := range disc {
				discoveryIDs[item.ID] = struct{}{}
				if _, exists := candidates[item.ID]; !exists {
					candidates[item.ID] = &scoredTrack{
						Item:  item,
						Score: 1.5,
					}
				}
			}
		}
	}

	// 6. Cold-start backfill with best tracks if candidate pool is smaller than limit
	if len(candidates) < limit {
		if best, bestErr := s.repo.GetBestTracks(ctx, limit*2); bestErr == nil {
			for _, item := range best {
				if _, exists := candidates[item.ID]; !exists {
					candidates[item.ID] = &scoredTrack{
						Item:  item,
						Score: 0.5,
					}
				}
			}
		}
	}

	if len(candidates) == 0 {
		return s.PopularTracks(ctx, limit)
	}

	// Penalize (0.35x, do NOT hard-delete) the user's 5 most recent played tracks
	// so ForYou surfaces fresh/unheard tracks first while still filling limit.
	if recentTracks, recErr := s.repo.GetRecentTracks(ctx, userID, 5); recErr == nil && len(recentTracks) > 0 {
		for _, rt := range recentTracks {
			if entry, exists := candidates[rt.ID]; exists {
				entry.Score *= 0.35
			}
		}
	}

	// Apply bounded ±8% exploration jitter seeded by time bucket / refresh seed.
	opts := homeFeedOptionsFromContext(ctx)
	now := time.Now()
	bucket := timeOfDayBucket(effectiveHour(opts, now))
	seedBase := fmt.Sprintf("%s|%s|%s|%s", userID, now.Format("2006-01-02"), bucket, opts.Seed)
	if opts.Refresh && opts.Seed == "" {
		seedBase = fmt.Sprintf("%s|%d", seedBase, now.UnixNano())
	}
	for id, entry := range candidates {
		h := fnv.New64a()
		_, _ = h.Write([]byte(seedBase))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(id))
		// Map hash deterministically into [1 - 0.08, 1 + 0.08]
		unit := float64(h.Sum64()%10001) / 10000.0
		multiplier := 1.0 + (unit*2.0-1.0)*forYouJitterBound
		entry.Score *= multiplier
	}

	// Exclude already liked tracks from results
	likedSet := map[string]struct{}{}
	for _, id := range likedTrackIDs {
		likedSet[id] = struct{}{}
	}

	scored := sortScoredTracks(candidates)
	filtered := make([]TrackItem, 0, len(scored))
	for _, item := range scored {
		if _, exists := likedSet[item.ID]; exists {
			continue
		}
		filtered = append(filtered, item)
	}

	result := DiversifyByArtist(filtered, 2, limit)

	// Guarantee exploration slots: reserve up to ~25% of ForYou (min 1, max 3 when
	// limit >= 6) for unplayed/least-played discovery tracks so unheard catalog
	// entries always get a fair chance to surface.
	if len(discoveryIDs) > 0 && limit >= 6 {
		targetExplore := limit / 4
		if targetExplore < 2 {
			targetExplore = 2
		}
		if targetExplore > 3 {
			targetExplore = 3
		}
		haveExplore := 0
		inResult := make(map[string]struct{}, len(result))
		for _, item := range result {
			inResult[item.ID] = struct{}{}
			if _, isDisc := discoveryIDs[item.ID]; isDisc {
				haveExplore++
			}
		}
		if haveExplore < targetExplore {
			extras := make([]TrackItem, 0, targetExplore-haveExplore)
			for _, item := range filtered {
				if _, isDisc := discoveryIDs[item.ID]; !isDisc {
					continue
				}
				if _, already := inResult[item.ID]; already {
					continue
				}
				extras = append(extras, item)
				if len(extras) >= targetExplore-haveExplore {
					break
				}
			}
			for _, extra := range extras {
				if len(result) < limit {
					result = append(result, extra)
				} else {
					// Replace the lowest-ranked non-discovery item
					for i := len(result) - 1; i >= 0; i-- {
						if _, isDisc := discoveryIDs[result[i].ID]; !isDisc {
							result[i] = extra
							break
						}
					}
				}
			}
		}
	}

	if len(result) == 0 {
		return s.PopularTracks(ctx, limit)
	}

	// Optionally rerank with Python ai-service (1800ms bounded timeout + deterministic Go fallback)
	if s.aiClient != nil {
		aiCtx, cancel := context.WithTimeout(ctx, aiRerankTimeout)
		defer cancel()
		if reranked, usedAI := s.aiClient.RerankOrFallback(aiCtx, userID, "context_aware", result, limit); usedAI && len(reranked) > 0 {
			result = DiversifyByArtist(reranked, 2, limit)
		}
	}

	return result, nil
}
