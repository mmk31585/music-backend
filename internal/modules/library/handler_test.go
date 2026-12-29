package library

import (
	"bytes"
	"encoding/json"
	"errors"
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

func setupLibraryHandler(t *testing.T, authUserID string) (sqlmock.Sqlmock, *gin.Engine, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	svc := NewService(NewRepository(sqlx.NewDb(db, "pgx")))
	h := NewHandler(svc)

	r := gin.New()
	if authUserID != "" {
		r.Use(func(c *gin.Context) {
			c.Set("auth_user_id", authUserID)
			c.Next()
		})
	}
	r.POST("/library/tracks/like", h.LikeTrack)
	r.DELETE("/library/tracks/:trackId/like", h.UnlikeTrack)
	r.GET("/library/tracks/liked", h.ListLikedTracks)
	r.POST("/library/albums/like", h.LikeAlbum)
	r.DELETE("/library/albums/:albumId/like", h.UnlikeAlbum)
	r.GET("/library/albums/liked", h.ListLikedAlbums)
	r.POST("/library/artists/follow", h.FollowArtist)
	r.DELETE("/library/artists/:artistId/follow", h.UnfollowArtist)
	r.GET("/library/artists/followed", h.ListFollowedArtists)
	r.POST("/library/history", h.AddPlayHistory)
	r.GET("/library/history", h.ListPlayHistory)
	r.GET("/library/history/recent", h.ListRecentlyPlayed)

	return mock, r, func() { _ = db.Close() }
}

func TestHandler_Unauthorized(t *testing.T) {
	_, r, cleanup := setupLibraryHandler(t, "")
	defer cleanup()

	routes := []struct{ method, path string }{
		{http.MethodPost, "/library/tracks/like"},
		{http.MethodDelete, "/library/tracks/1/like"},
		{http.MethodGet, "/library/tracks/liked"},
		{http.MethodPost, "/library/albums/like"},
		{http.MethodDelete, "/library/albums/1/like"},
		{http.MethodGet, "/library/albums/liked"},
		{http.MethodPost, "/library/artists/follow"},
		{http.MethodDelete, "/library/artists/1/follow"},
		{http.MethodGet, "/library/artists/followed"},
		{http.MethodPost, "/library/history"},
		{http.MethodGet, "/library/history"},
		{http.MethodGet, "/library/history/recent"},
	}
	for _, rt := range routes {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(rt.method, rt.path, nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", rt.method, rt.path)
	}
}

func TestHandler_TracksAlbumsArtistsHistory(t *testing.T) {
	userID := uuid.NewString()
	trackID := uuid.NewString()
	albumID := uuid.NewString()
	artistID := uuid.NewString()
	now := time.Now().UTC()

	mock, r, cleanup := setupLibraryHandler(t, userID)
	defer cleanup()

	// LikeTrack bad body
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/tracks/like", bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// LikeTrack not found
	body, _ := json.Marshal(LikeTrackRequest{TrackID: trackID})
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM tracks`).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/tracks/like", bytes.NewReader(body)))
	require.Equal(t, http.StatusNotFound, w.Code)

	// LikeTrack success
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM tracks`).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`INSERT INTO liked_tracks`).WithArgs(userID, trackID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`SELECT id FROM playlists`).WithArgs(userID, favoritesPlaylistName).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.NewString()))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(position\), 0\)`).
		WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(0))
	mock.ExpectExec(`INSERT INTO playlist_tracks`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/tracks/like", bytes.NewReader(body)))
	require.Equal(t, http.StatusCreated, w.Code)

	// UnlikeTrack not found -> 404
	mock.ExpectExec(`DELETE FROM liked_tracks`).WithArgs(userID, trackID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/library/tracks/"+trackID+"/like", nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// UnlikeTrack success
	mock.ExpectExec(`DELETE FROM liked_tracks`).WithArgs(userID, trackID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	favPlaylistID := uuid.NewString()
	mock.ExpectQuery(`SELECT id FROM playlists`).WithArgs(userID, favoritesPlaylistName).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(favPlaylistID))
	mock.ExpectExec(`DELETE FROM playlist_tracks`).WithArgs(favPlaylistID, trackID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/library/tracks/"+trackID+"/like", nil))
	require.Equal(t, http.StatusOK, w.Code)

	// ListLikedTracks success
	trackCols := []string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_url", "cover_key", "audio_url", "duration_seconds", "created_at", "last_played_at",
	}
	mock.ExpectQuery(`FROM liked_tracks`).WithArgs(userID, 10, 10).
		WillReturnRows(sqlmock.NewRows(trackCols))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/tracks/liked?page=2&limit=10", nil))
	require.Equal(t, http.StatusOK, w.Code)

	// LikeAlbum not found + success
	albumBody, _ := json.Marshal(LikeAlbumRequest{AlbumID: albumID})
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM albums`).WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/albums/like", bytes.NewReader(albumBody)))
	require.Equal(t, http.StatusNotFound, w.Code)

	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM albums`).WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`INSERT INTO liked_albums`).WithArgs(userID, albumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/albums/like", bytes.NewReader(albumBody)))
	require.Equal(t, http.StatusCreated, w.Code)

	// UnlikeAlbum success
	mock.ExpectExec(`DELETE FROM liked_albums`).WithArgs(userID, albumID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/library/albums/"+albumID+"/like", nil))
	require.Equal(t, http.StatusOK, w.Code)

	// ListLikedAlbums success
	mock.ExpectQuery(`FROM liked_albums`).WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "cover_url", "cover_key", "release_date", "created_at",
		}).AddRow(albumID, "Album", artistID, "Artist", nil, nil, nil, now))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/albums/liked", nil))
	require.Equal(t, http.StatusOK, w.Code)

	// FollowArtist + UnfollowArtist + ListFollowedArtists
	artistBody, _ := json.Marshal(FollowArtistRequest{ArtistID: artistID})
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM artists`).WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO followed_artists`).WithArgs(userID, artistID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO artist_follows`).WithArgs(userID, artistID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/artists/follow", bytes.NewReader(artistBody)))
	require.Equal(t, http.StatusCreated, w.Code)

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM followed_artists`).WithArgs(userID, artistID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM artist_follows`).WithArgs(userID, artistID).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/library/artists/"+artistID+"/follow", nil))
	require.Equal(t, http.StatusOK, w.Code)

	mock.ExpectQuery(`FROM followed_artists`).WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "cover_url", "image_key", "created_at"}))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/artists/followed", nil))
	require.Equal(t, http.StatusOK, w.Code)

	// AddPlayHistory success
	dur := 120
	histBody, _ := json.Marshal(AddPlayHistoryRequest{TrackID: trackID, Duration: &dur})
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM tracks`).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`INSERT INTO listening_history`).WithArgs(userID, trackID, &dur, false).
		WillReturnResult(sqlmock.NewResult(1, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/library/history", bytes.NewReader(histBody)))
	require.Equal(t, http.StatusCreated, w.Code)

	// ListPlayHistory limit > 200 -> 400
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/history?limit=999", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// ListRecentlyPlayed limit > 200 -> 400
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/history/recent?limit=999", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// ListPlayHistory & ListRecentlyPlayed success
	mock.ExpectQuery(`FROM listening_history`).WithArgs(userID, 50).
		WillReturnRows(sqlmock.NewRows(trackCols))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/history?limit=abc", nil))
	require.Equal(t, http.StatusOK, w.Code)

	mock.ExpectQuery(`FROM listening_history`).WithArgs(userID, 20).
		WillReturnRows(sqlmock.NewRows(trackCols))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library/history/recent", nil))
	require.Equal(t, http.StatusOK, w.Code)

	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_HandleErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(nil)

	cases := []struct {
		err  error
		want int
	}{
		{ErrTrackNotFound, http.StatusNotFound},
		{ErrTrackAlreadyLiked, http.StatusOK},
		{ErrAlbumAlreadyLiked, http.StatusOK},
		{ErrArtistAlreadyFollowed, http.StatusOK},
		{ErrInvalidLimit, http.StatusBadRequest},
		{errors.New("unexpected"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		h.handleError(c, tc.err)
		assert.Equal(t, tc.want, w.Code)
	}
}
