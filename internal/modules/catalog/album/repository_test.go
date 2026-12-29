package album

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepository_ListTracks_IncludesDiscNumberAndEmptySlice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	albumID := uuid.New()
	trackID := uuid.New()
	trackNum := 1
	audioURL := "https://cdn.example.com/audio.mp3"
	now := time.Now().UTC()

	cols := []string{
		"id", "album_id", "title", "slug", "duration_seconds", "disc_number",
		"track_number", "explicit", "audio_url", "cover_url", "play_count", "is_public", "created_at",
	}

	mock.ExpectQuery(`SELECT[\s\S]*1 AS disc_number[\s\S]*ORDER BY[\s\S]*track_number ASC NULLS LAST,[\s\S]*created_at ASC,[\s\S]*id ASC`).
		WithArgs(albumID, 20, 0).
		WillReturnRows(sqlmock.NewRows(cols).
			AddRow(trackID, &albumID, "Opening", "opening", 215, 1, &trackNum, false, &audioURL, nil, int64(42), true, now))

	tracks, err := repo.ListTracks(context.Background(), albumID, 20, 0)
	require.NoError(t, err)
	require.Len(t, tracks, 1)
	assert.Equal(t, 1, tracks[0].DiscNumber)
	require.NotNil(t, tracks[0].TrackNumber)
	assert.Equal(t, 1, *tracks[0].TrackNumber)
	require.NotNil(t, tracks[0].AudioURL)
	assert.Equal(t, audioURL, *tracks[0].AudioURL)
	assert.Equal(t, 215, tracks[0].DurationSeconds)

	resp := AlbumTrackListToResponse(tracks)
	require.Len(t, resp, 1)
	assert.Equal(t, 1, resp[0].DiscNumber)

	emptyResp := AlbumTrackListToResponse(nil)
	assert.NotNil(t, emptyResp)
	assert.Empty(t, emptyResp)

	mock.ExpectQuery(`FROM tracks`).
		WithArgs(albumID, 20, 0).
		WillReturnRows(sqlmock.NewRows(cols))

	emptyTracks, err := repo.ListTracks(context.Background(), albumID, 20, 0)
	require.NoError(t, err)
	assert.NotNil(t, emptyTracks)
	assert.Empty(t, emptyTracks)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Artists_EmptyReturnsEmptyJSONArray(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	handler := NewHandler(NewService(repo))

	r := gin.New()
	r.GET("/albums/:albumID/artists", handler.Artists)

	albumID := uuid.New()

	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(`FROM album_artists aa[\s\S]*ORDER BY aa\.position ASC, aa\.role ASC, a\.name ASC, a\.id ASC`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums/"+albumID.String()+"/artists", nil))

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"data":[]`)

	var body struct {
		Success bool                  `json:"success"`
		Data    []AlbumArtistResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.NotNil(t, body.Data)
	assert.Empty(t, body.Data)
	assert.NoError(t, mock.ExpectationsWereMet())
}
