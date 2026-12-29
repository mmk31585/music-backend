package lyrics

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mmk31585/music-backend/internal/config"
)

func TestMLServiceClient_BearerAuthHeader(t *testing.T) {
	t.Run("attaches Authorization Bearer when InternalToken is set", func(t *testing.T) {
		var authHeaders []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeaders = append(authHeaders, r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(CreateLyricsJobResponse{JobID: "job-123"})
				return
			}
			_ = json.NewEncoder(w).Encode(LyricsJobStatus{JobID: "job-123", TrackID: "t1", Status: "queued"})
		}))
		defer srv.Close()

		client := NewMLServiceClient(config.MLServiceConfig{
			BaseURL:        srv.URL,
			InternalToken:  "  ml-secret-token  ",
			RequestTimeout: 2 * time.Second,
		})

		jobID, err := client.EnqueueLyricsJob(context.Background(), CreateLyricsJobRequest{
			TrackID:       "t1",
			AudioFilePath: "catalog-audio/t1.mp3",
		})
		require.NoError(t, err)
		assert.Equal(t, "job-123", jobID)

		status, err := client.GetJobByTrack(context.Background(), "t1")
		require.NoError(t, err)
		assert.Equal(t, "job-123", status.JobID)

		assert.Equal(t, []string{"Bearer ml-secret-token", "Bearer ml-secret-token"}, authHeaders)
	})

	t.Run("omits Authorization header when InternalToken is empty", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(LyricsJobStatus{JobID: "job-1", TrackID: "t1", Status: "queued"})
		}))
		defer srv.Close()

		client := NewMLServiceClient(config.MLServiceConfig{
			BaseURL:        srv.URL,
			RequestTimeout: 2 * time.Second,
		})

		_, err := client.GetJobByTrack(context.Background(), "t1")
		require.NoError(t, err)
		assert.Empty(t, gotAuth)
	})
}
