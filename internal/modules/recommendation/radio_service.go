package recommendation

import (
	"context"
	"fmt"
)

const (
	defaultBatchSize    = 10
	genreBoost          = 0.05
	candidateMultiplier = 3
)

type RadioService struct {
	repo     RadioRepository
	mlClient *SimilarityMLClient
}

func NewRadioService(repo RadioRepository, mlClient *SimilarityMLClient) *RadioService {
	return &RadioService{repo: repo, mlClient: mlClient}
}

func (s *RadioService) StartRadio(ctx context.Context, userID, seedTrackID string, seedType string) (*RadioSession, []RadioTrackItem, error) {
	// End any existing active session for this user
	existing, _ := s.repo.GetActiveSession(ctx, userID)
	if existing != nil {
		_ = s.repo.UpdateLastActive(ctx, existing.ID)
	}

	session := &RadioSession{
		UserID:         userID,
		SeedTrackID:    seedTrackID,
		SeedType:       seedType,
		PlayedTrackIDs: []string{},
	}

	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, nil, fmt.Errorf("create session: %w", err)
	}

	if err := s.repo.AppendPlayedTrack(ctx, session.ID, seedTrackID); err != nil {
		return nil, nil, fmt.Errorf("append seed: %w", err)
	}
	// Keep in-memory played list in sync so the seed is never returned in its own batch.
	session.PlayedTrackIDs = append(session.PlayedTrackIDs, seedTrackID)

	tracks, err := s.getBatch(ctx, session, defaultBatchSize)
	if err != nil {
		return nil, nil, err
	}

	// Persist initial batch so subsequent /next calls don't repeat them.
	for _, t := range tracks {
		_ = s.repo.AppendPlayedTrack(ctx, session.ID, t.ID)
	}

	return session, tracks, nil
}

func (s *RadioService) GetNextBatch(ctx context.Context, sessionID string, count int) ([]RadioTrackItem, error) {
	if count <= 0 {
		count = defaultBatchSize
	}

	session, err := s.repo.GetSession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	if session == nil {
		return nil, fmt.Errorf("session not found")
	}

	tracks, err := s.getBatch(ctx, session, count)
	if err != nil {
		return nil, err
	}

	for _, t := range tracks {
		_ = s.repo.AppendPlayedTrack(ctx, sessionID, t.ID)
	}

	_ = s.repo.UpdateLastActive(ctx, sessionID)
	return tracks, nil
}

func (s *RadioService) EndRadio(ctx context.Context, sessionID string) error {
	return s.repo.UpdateLastActive(ctx, sessionID)
}

// getBatch implements the fallback chain:
// 1. Get similar tracks via ML/AI service (cosine similarity)
// 2. If not enough results, fall back to popular tracks in the seed's genre
// 3. If still not enough, fall back to global popular tracks
// Results are deduplicated against played tracks and diversified to avoid
// repeating the same artist back-to-back when alternatives exist.
func (s *RadioService) getBatch(ctx context.Context, session *RadioSession, count int) ([]RadioTrackItem, error) {
	seen := make(map[string]struct{}, len(session.PlayedTrackIDs)+count)
	for _, id := range session.PlayedTrackIDs {
		seen[id] = struct{}{}
	}
	if session.SeedTrackID != "" {
		seen[session.SeedTrackID] = struct{}{}
	}

	resultIDs := make([]string, 0, count)
	scores := make(map[string]float64, count)
	addCandidate := func(id string, score float64) {
		if id == "" || len(resultIDs) >= count {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		resultIDs = append(resultIDs, id)
		if score > 0 {
			scores[id] = score
		}
	}

	// Step 1: Try ML/AI similarity (single call with generous candidate pool)
	if s.mlClient != nil {
		similar, err := s.mlClient.GetSimilarTracks(ctx, session.SeedTrackID, count*candidateMultiplier, session.PlayedTrackIDs)
		if err == nil && len(similar) > 0 {
			for _, t := range similar {
				addCandidate(t.TrackID, t.SimilarityScore)
				if len(resultIDs) >= count {
					break
				}
			}
		}
	}

	// Step 2: Fallback to popular tracks in the seed track's genre
	fetchLimit := count * candidateMultiplier
	if fetchLimit < 20 {
		fetchLimit = 20
	}
	if len(resultIDs) < count && session.SeedTrackID != "" {
		if genre, err := s.repo.GetSeedGenre(ctx, session.SeedTrackID); err == nil && genre != "" {
			if genreTracks, err := s.repo.GetPopularTracks(ctx, genre, fetchLimit); err == nil {
				for _, t := range genreTracks {
					addCandidate(t.ID, 0)
					if len(resultIDs) >= count {
						break
					}
				}
			}
		}
	}

	// Step 3: Fallback to global popular tracks (excluding already played and queued)
	if len(resultIDs) < count {
		popular, err := s.repo.GetPopularTracks(ctx, "", fetchLimit)
		if err == nil && len(popular) > 0 {
			for _, t := range popular {
				addCandidate(t.ID, 0)
				if len(resultIDs) >= count {
					break
				}
			}
		}
	}

	if len(resultIDs) == 0 {
		return []RadioTrackItem{}, nil
	}

	tracks, err := s.repo.GetTracksByIDs(ctx, resultIDs)
	if err != nil {
		return nil, fmt.Errorf("get track details: %w", err)
	}

	// Reorder tracks to match ranked resultIDs order and attach similarity scores
	byID := make(map[string]RadioTrackItem, len(tracks))
	for _, t := range tracks {
		if sc, ok := scores[t.ID]; ok {
			t.SimilarityScore = sc
		}
		byID[t.ID] = t
	}
	ordered := make([]RadioTrackItem, 0, len(resultIDs))
	for _, id := range resultIDs {
		if t, ok := byID[id]; ok {
			ordered = append(ordered, t)
		}
	}

	return diversifyRadioTracks(ordered), nil
}

// diversifyRadioTracks reorders tracks greedily so consecutive tracks come from
// different artists whenever an alternative remains, while preserving rank order.
func diversifyRadioTracks(tracks []RadioTrackItem) []RadioTrackItem {
	if len(tracks) <= 2 {
		return tracks
	}
	remaining := make([]RadioTrackItem, len(tracks))
	copy(remaining, tracks)
	result := make([]RadioTrackItem, 0, len(tracks))

	artistKey := func(t RadioTrackItem) string {
		if t.ArtistID != nil && *t.ArtistID != "" {
			return *t.ArtistID
		}
		return t.ArtistName
	}

	lastArtist := ""
	for len(remaining) > 0 {
		pickIdx := 0
		if lastArtist != "" {
			for i, cand := range remaining {
				if artistKey(cand) != lastArtist {
					pickIdx = i
					break
				}
			}
		}
		chosen := remaining[pickIdx]
		result = append(result, chosen)
		lastArtist = artistKey(chosen)
		remaining = append(remaining[:pickIdx], remaining[pickIdx+1:]...)
	}
	return result
}
