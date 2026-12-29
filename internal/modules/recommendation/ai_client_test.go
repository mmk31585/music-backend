package recommendation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mmk31585/music-backend/internal/config"
)

func TestAIClient_RerankAndCache(t *testing.T) {
	var calls atomic.Int32
	var receivedUserID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "/internal/v1/recommendations", r.URL.Path)
		require.Equal(t, "secret-token", r.Header.Get("X-Internal-Token"))
		var reqBody AIRecommendationRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&reqBody))
		receivedUserID = reqBody.UserID
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AIRecommendationResponse{
			RecommendationID: "rec-1",
			Strategy:         "context_aware",
			Tracks: []AIRecommendationItem{
				{TrackID: "t2", Rank: 1, Score: 0.95, Category: "discovery"},
				{TrackID: "t1", Rank: 2, Score: 0.80, Category: "familiar"},
			},
		})
	}))
	defer srv.Close()

	client := NewAIClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		InternalToken:  "secret-token",
		RequestTimeout: 2 * time.Second,
	})

	a1, a2 := "a1", "a2"
	items := []TrackItem{
		{ID: "t1", Title: "One", ArtistID: &a1},
		{ID: "t2", Title: "Two", ArtistID: &a2},
	}

	got, usedAI := client.RerankOrFallback(context.Background(), "alice@example.com", "context_aware", items, 2)
	require.True(t, usedAI)
	require.Equal(t, "t2", got[0].ID)
	require.Equal(t, "t1", got[1].ID)
	require.Equal(t, int32(1), calls.Load())
	require.NotContains(t, receivedUserID, "alice@example.com", "PII must never be sent to AI service")
	require.True(t, len(receivedUserID) > 2 && receivedUserID[:2] == "u_")

	// Second call must hit local cache without hitting server again
	got2, usedAI2 := client.RerankOrFallback(context.Background(), "alice@example.com", "context_aware", items, 2)
	require.True(t, usedAI2)
	require.Equal(t, "t2", got2[0].ID)
	require.Equal(t, int32(1), calls.Load())
}

func TestAIClient_FallbackOnFailureAndCircuitBreaker(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewAIClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		RequestTimeout: 2 * time.Second,
	})

	items := []TrackItem{
		{ID: "t1", Title: "One"},
		{ID: "t2", Title: "Two"},
	}

	got, usedAI := client.RerankOrFallback(context.Background(), "u1", "context_aware", items, 2)
	require.False(t, usedAI)
	require.Equal(t, items, got)
	require.Equal(t, int32(1), calls.Load())

	// Circuit is now open: immediate fallback without another network call
	got2, usedAI2 := client.RerankOrFallback(context.Background(), "u1", "context_aware", items, 2)
	require.False(t, usedAI2)
	require.Equal(t, items, got2)
	require.Equal(t, int32(1), calls.Load())
}
