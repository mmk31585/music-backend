package player

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type coverStubStorage struct {
	stubStorage
	data []byte
}

func (c *coverStubStorage) Stat(context.Context, string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{Size: int64(len(c.data)), ContentType: "image/jpeg"}, nil
}

func (c *coverStubStorage) GetObjectRange(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(c.data)), nil
}

func TestStreamCoverTrack_FallsBackToCoverKeyAndSetsCORP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	trackID := uuid.NewString()
	now := time.Now()
	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "", "catalog-covers/a.jpg", nil, true, now))

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, &coverStubStorage{data: []byte("fake-jpeg")}, nil, zap.NewNop(), "proxy")
	h := NewHandler(svc, nil)

	r := gin.New()
	api := r.Group("/api/v1")
	noop := func(c *gin.Context) { c.Next() }
	RegisterPublicRoutes(api, h, noop, noop)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/cover", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "cross-origin", w.Header().Get("Cross-Origin-Resource-Policy"))
	assert.Equal(t, "fake-jpeg", w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStreamCoverTrack_RedirectsExternalURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	trackID := uuid.NewString()
	now := time.Now()
	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "https://i.scdn.co/image/abc", "", nil, true, now))

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, &coverStubStorage{}, nil, zap.NewNop(), "proxy")
	h := NewHandler(svc, nil)

	r := gin.New()
	api := r.Group("/api/v1")
	noop := func(c *gin.Context) { c.Next() }
	RegisterPublicRoutes(api, h, noop, noop)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/cover", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "cross-origin", w.Header().Get("Cross-Origin-Resource-Policy"))
	assert.Equal(t, "https://i.scdn.co/image/abc", w.Header().Get("Location"))
	require.NoError(t, mock.ExpectationsWereMet())
}
