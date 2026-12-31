package recommendation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mmk31585/music-backend/internal/config"
)

// AITrackCandidate represents minimal metadata sent to ai-service for context-aware ranking.
type AITrackCandidate struct {
	TrackID           string   `json:"track_id"`
	Title             string   `json:"title,omitempty"`
	ArtistID          string   `json:"artist_id,omitempty"`
	ArtistName        string   `json:"artist_name,omitempty"`
	AlbumID           string   `json:"album_id,omitempty"`
	Genres            []string `json:"genres,omitempty"`
	Moods             []string `json:"moods,omitempty"`
	Popularity        float64  `json:"popularity"`
	IsPreviouslyHeard bool     `json:"is_previously_heard"`
	IsLiked           bool     `json:"is_liked"`
}

// AIRecommendationItem is returned by ai-service /internal/v1/recommendations.
type AIRecommendationItem struct {
	TrackID    string  `json:"track_id"`
	Rank       int     `json:"rank"`
	Score      float64 `json:"score"`
	Category   string  `json:"category"`
	ReasonCode string  `json:"reason_code"`
	Reason     string  `json:"reason"`
}

// AIRecommendationRequest is the payload sent to ai-service.
type AIRecommendationRequest struct {
	UserID          string             `json:"user_id"`
	SessionID       string             `json:"session_id"`
	ContextID       string             `json:"context_id,omitempty"`
	Message         string             `json:"message,omitempty"`
	Strategy        string             `json:"strategy"`
	Limit           int                `json:"limit"`
	ExcludeTrackIDs []string           `json:"exclude_track_ids,omitempty"`
	Candidates      []AITrackCandidate `json:"candidates"`
}

// AIRecommendationResponse is returned by ai-service.
type AIRecommendationResponse struct {
	RecommendationID string                 `json:"recommendation_id"`
	ContextID        string                 `json:"context_id,omitempty"`
	Strategy         string                 `json:"strategy"`
	ModelVersion     string                 `json:"model_version"`
	ContextSummary   string                 `json:"context_summary"`
	Tracks           []AIRecommendationItem `json:"tracks"`
	CacheHit         bool                   `json:"cache_hit"`
}

type aiCacheEntry struct {
	resp      *AIRecommendationResponse
	expiresAt time.Time
}

// AIClient calls the optional Python ai-service with bounded TTL caching
// and a short circuit-breaker cooldown so Go falls back cleanly whenever
// ai-service is unconfigured, slow, or unavailable.
type AIClient struct {
	enabled    bool
	baseURL    string
	token      string
	httpClient *http.Client
	cacheTTL   time.Duration

	mu           sync.RWMutex
	cache        map[string]aiCacheEntry
	openUntil    time.Time
	cooldown     time.Duration
	maxCacheSize int
}

func NewAIClient(cfg config.MLServiceConfig) *AIClient {
	timeout := cfg.RequestTimeout
	if timeout <= 0 || timeout > 10*time.Second {
		timeout = 4 * time.Second
	}
	return &AIClient{
		enabled:      cfg.Enabled && strings.TrimSpace(cfg.BaseURL) != "",
		baseURL:      strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		token:        strings.TrimSpace(cfg.InternalToken),
		httpClient:   &http.Client{Timeout: timeout},
		cacheTTL:     3 * time.Minute,
		cache:        make(map[string]aiCacheEntry),
		cooldown:     30 * time.Second,
		maxCacheSize: 512,
	}
}

func (c *AIClient) IsAvailable() bool {
	if c == nil || !c.enabled {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return time.Now().After(c.openUntil)
}

func (c *AIClient) cacheKey(req AIRecommendationRequest) string {
	b, _ := json.Marshal(req)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

func (c *AIClient) getCached(key string) (*AIRecommendationResponse, bool) {
	c.mu.RLock()
	entry, ok := c.cache[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	cp := *entry.resp
	cp.CacheHit = true
	return &cp, true
}

func (c *AIClient) setCached(key string, resp *AIRecommendationResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= c.maxCacheSize {
		now := time.Now()
		for k, v := range c.cache {
			if now.After(v.expiresAt) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= c.maxCacheSize {
			clear(c.cache)
		}
	}
	c.cache[key] = aiCacheEntry{
		resp:      resp,
		expiresAt: time.Now().Add(c.cacheTTL),
	}
}

func (c *AIClient) tripCircuit() {
	c.mu.Lock()
	c.openUntil = time.Now().Add(c.cooldown)
	c.mu.Unlock()
}

// Recommend calls ai-service /internal/v1/recommendations with caching and circuit-breaking.
// On cache miss while ai-service is unavailable, it returns an error so the caller falls back
// to Go's built-in recommendation engine.
func (c *AIClient) Recommend(ctx context.Context, req AIRecommendationRequest) (*AIRecommendationResponse, error) {
	if c == nil || !c.enabled {
		return nil, fmt.Errorf("ai-service not configured")
	}

	key := c.cacheKey(req)
	if cached, ok := c.getCached(key); ok {
		return cached, nil
	}

	if !c.IsAvailable() {
		return nil, fmt.Errorf("ai-service circuit open")
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal ai recommendation request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/internal/v1/recommendations", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build ai recommendation request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		httpReq.Header.Set("X-Internal-Token", c.token)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		c.tripCircuit()
		return nil, fmt.Errorf("call ai-service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read ai-service response: %w", err)
	}
	if resp.StatusCode >= 500 {
		c.tripCircuit()
		return nil, fmt.Errorf("ai-service returned %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ai-service returned %d: %s", resp.StatusCode, string(body))
	}

	var result AIRecommendationResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode ai-service response: %w", err)
	}
	c.setCached(key, &result)
	return &result, nil
}

func pseudonymizeUserID(userID string) string {
	sum := sha256.Sum256([]byte("muse-ai-user:" + strings.TrimSpace(userID)))
	return "u_" + hex.EncodeToString(sum[:8])
}

// RerankOrFallback reorders candidate TrackItems using ai-service when available & healthy,
// caching the result. It never sends user PII, enforces a bounded timeout, and preserves
// artist diversity. If ai-service is unconfigured or fails, it returns the original
// Go-computed slice unchanged.
func (c *AIClient) RerankOrFallback(
	ctx context.Context,
	userID string,
	strategy string,
	items []TrackItem,
	limit int,
) ([]TrackItem, bool) {
	if c == nil || !c.enabled || len(items) == 0 {
		return items, false
	}

	if limit <= 0 {
		limit = len(items)
	}

	aiCtx := ctx
	var cancel context.CancelFunc
	if deadline, hasDeadline := ctx.Deadline(); !hasDeadline || time.Until(deadline) > aiRerankTimeout {
		aiCtx, cancel = context.WithTimeout(ctx, aiRerankTimeout)
		defer cancel()
	}

	var maxScore float64
	for _, it := range items {
		if it.Score != nil && *it.Score > maxScore {
			maxScore = *it.Score
		}
	}

	candidates := make([]AITrackCandidate, 0, len(items))
	byID := make(map[string]TrackItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
		var genres []string
		if it.Genre != nil && *it.Genre != "" {
			genres = []string{*it.Genre}
		}
		var artistID, artistName, albumID string
		if it.ArtistID != nil {
			artistID = *it.ArtistID
		}
		if it.ArtistName != nil {
			artistName = *it.ArtistName
		}
		if it.AlbumID != nil {
			albumID = *it.AlbumID
		}
		popularity := 0.5
		if it.Score != nil {
			if maxScore > 0 {
				popularity = *it.Score / maxScore
			} else {
				popularity = 0.05
			}
			if popularity < 0.05 {
				popularity = 0.05
			} else if popularity > 1.0 {
				popularity = 1.0
			}
		}
		candidates = append(candidates, AITrackCandidate{
			TrackID:    it.ID,
			Title:      it.Title,
			ArtistID:   artistID,
			ArtistName: artistName,
			AlbumID:    albumID,
			Genres:     genres,
			Popularity: popularity,
		})
	}

	if strategy == "" {
		strategy = "context_aware"
	}
	sessionID := "backend-default"
	if trimmed := strings.TrimSpace(userID); trimmed != "" {
		sessionID = "user:" + trimmed
	}
	resp, err := c.Recommend(aiCtx, AIRecommendationRequest{
		UserID:     pseudonymizeUserID(userID),
		SessionID:  sessionID,
		Strategy:   strategy,
		Limit:      limit,
		Candidates: candidates,
	})
	if err != nil || resp == nil || len(resp.Tracks) == 0 {
		return items, false
	}

	ordered := make([]TrackItem, 0, len(resp.Tracks))
	seen := make(map[string]struct{}, len(resp.Tracks))
	for _, rec := range resp.Tracks {
		if t, ok := byID[rec.TrackID]; ok {
			if _, dup := seen[rec.TrackID]; dup {
				continue
			}
			ordered = append(ordered, t)
			seen[rec.TrackID] = struct{}{}
		}
	}
	for _, it := range items {
		if _, ok := seen[it.ID]; !ok {
			ordered = append(ordered, it)
		}
	}
	return DiversifyByArtist(ordered, 2, limit), true
}
