package home

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestPopularRepositoryAndService(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	pubAt := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	track := newTestTrackNR("pop-1", "Popular Track", pubAt)

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.play_count DESC, t.id DESC`)).
		WithArgs(10).
		WillReturnRows(rowsForTracksNR(track))

	items, err := svc.GetPopular(context.Background(), 10)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "pop-1", items[0].ID)
	assert.Equal(t, "Popular Track", items[0].Title)
	assert.True(t, items[0].Playable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetUserRecentTracksCursorArgs(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	cursorAt := time.Date(2026, 3, 10, 15, 30, 0, 123000, time.UTC)
	cursorID := uuid.NewString()
	track := newTestTrackNR("recent-1", "Recent Track", cursorAt.Add(-time.Minute))

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY urt.last_played_at DESC, urt.track_id DESC`)).
		WithArgs("user-1", cursorAt, cursorAt, cursorID, 11).
		WillReturnRows(rowsForTracksNR(track))

	cards, hasMore, _, err := repo.GetUserRecentTracks(context.Background(), "user-1", 10, &cursorAt, cursorID)
	require.NoError(t, err)
	assert.False(t, hasMore)
	require.Len(t, cards, 1)
	assert.Equal(t, "recent-1", cards[0].ID)
	assert.True(t, cards[0].Playable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRecentlyPlayedHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("guest returns empty items", func(t *testing.T) {
		_, _, repo := setupMockRepoNR(t)
		svc := NewService(repo, 30, 20, nil, zap.NewNop())
		h := NewHandler(svc, validator.New())

		r := gin.New()
		api := r.Group("/api/v1")
		RegisterHomeRoutes(api, h, func(c *gin.Context) { c.Next() })

		req := httptest.NewRequest(http.MethodGet, "/api/v1/home/recently-played", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Success bool                `json:"success"`
			Data    NewReleasesResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Empty(t, resp.Data.Items)
		assert.False(t, resp.Data.HasMore)
	})

	t.Run("authenticated user returns recent tracks", func(t *testing.T) {
		_, mock, repo := setupMockRepoNR(t)
		svc := NewService(repo, 30, 20, nil, zap.NewNop())
		h := NewHandler(svc, validator.New())

		pubAt := time.Date(2026, 3, 10, 15, 30, 0, 0, time.UTC)
		track := newTestTrackNR("recent-2", "Recent Auth Track", pubAt)
		mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY urt.last_played_at DESC, urt.track_id DESC`)).
			WithArgs("user-42", 11).
			WillReturnRows(rowsForTracksNR(track))

		r := gin.New()
		api := r.Group("/api/v1")
		RegisterHomeRoutes(api, h, func(c *gin.Context) {
			c.Set("auth_user_id", "user-42")
			c.Next()
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/home/recently-played?limit=10", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Success bool                `json:"success"`
			Data    NewReleasesResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		require.Len(t, resp.Data.Items, 1)
		assert.Equal(t, "recent-2", resp.Data.Items[0].ID)
		assert.True(t, resp.Data.Items[0].Playable)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
