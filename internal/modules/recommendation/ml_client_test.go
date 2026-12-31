package recommendation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mmk31585/music-backend/internal/config"
)

func TestSimilarityMLClient_AuthHeaderAndExcludeField(t *testing.T) {
	var authHeaders []string
	var fromSetBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/similarity/tracks/t1":
			_ = json.NewEncoder(w).Encode(similarTracksResponse{
				Tracks: []SimilarTrackResult{{TrackID: "t2", SimilarityScore: 0.9}},
			})
		case "/api/v1/similarity/from-set":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&fromSetBody))
			_ = json.NewEncoder(w).Encode(similarTracksResponse{
				Tracks: []SimilarTrackResult{{TrackID: "t3", SimilarityScore: 0.85}},
			})
		case "/api/v1/similarity/tempo/bulk":
			bpm := 120.5
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tempos": map[string]*float64{"t1": &bpm},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewSimilarityMLClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		InternalToken:  "  sim-secret  ",
		RequestTimeout: 2 * time.Second,
	})

	res1, err := client.GetSimilarTracks(context.Background(), "t1", 5, nil)
	require.NoError(t, err)
	require.Len(t, res1, 1)

	res2, err := client.GetSimilarToTrackSet(context.Background(), []string{"t1", "t2"}, 5, []string{"t9", "t10"})
	require.NoError(t, err)
	require.Len(t, res2, 1)

	tempos, err := client.GetBulkTempo(context.Background(), []string{"t1"})
	require.NoError(t, err)
	require.NotNil(t, tempos["t1"])
	assert.Equal(t, 120.5, *tempos["t1"])

	assert.Equal(t, []string{"Bearer sim-secret", "Bearer sim-secret", "Bearer sim-secret"}, authHeaders)
	assert.Equal(t, []any{"t9", "t10"}, fromSetBody["exclude"])
	_, hasLegacyExclude := fromSetBody["exclude_ids"]
	assert.False(t, hasLegacyExclude, "must send 'exclude', not 'exclude_ids'")
}

func TestSimilarityMLClient_OmitsAuthWhenTokenEmpty(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(similarTracksResponse{Tracks: []SimilarTrackResult{}})
	}))
	defer srv.Close()

	client := NewSimilarityMLClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		RequestTimeout: 2 * time.Second,
	})

	_, err := client.GetSimilarTracks(context.Background(), "t1", 5, nil)
	require.NoError(t, err)
	assert.Empty(t, gotAuth)
}

func TestSimilarityMLClient_CircuitBreakerOpensOn5xx(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()

	client := NewSimilarityMLClient(config.MLServiceConfig{
		Enabled:        true,
		BaseURL:        srv.URL,
		RequestTimeout: 500 * time.Millisecond,
	})

	_, err := client.GetSimilarTracks(context.Background(), "t1", 5, nil)
	require.Error(t, err)
	assert.False(t, client.IsAvailable())

	// Subsequent calls must short-circuit without hitting the server.
	_, err = client.GetSimilarTracks(context.Background(), "t1", 5, nil)
	require.ErrorContains(t, err, "circuit open")
	_, err = client.GetBulkTempo(context.Background(), []string{"t1"})
	require.ErrorContains(t, err, "circuit open")
	assert.Equal(t, int32(1), hits.Load())
}

func TestSimilarityMLClient_DisabledDoesNotHitNetworkOrTripCircuit(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewSimilarityMLClient(config.MLServiceConfig{
		Enabled:        false,
		BaseURL:        srv.URL,
		RequestTimeout: 500 * time.Millisecond,
	})

	assert.False(t, client.Enabled())
	assert.False(t, client.IsAvailable())

	_, err := client.GetSimilarTracks(context.Background(), "t1", 5, nil)
	require.ErrorContains(t, err, "not configured")

	_, err = client.GetSimilarToTrackSet(context.Background(), []string{"t1"}, 5, nil)
	require.ErrorContains(t, err, "not configured")

	_, err = client.GetBulkTempo(context.Background(), []string{"t1"})
	require.ErrorContains(t, err, "not configured")

	assert.Equal(t, int32(0), hits.Load())
}
