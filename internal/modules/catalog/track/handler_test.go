package track

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandler_TrackErrorAndValidationPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := NewService(NewRepository(sqlx.NewDb(db, "pgx")))
	h := NewHandler(svc)

	r := gin.New()
	r.GET("/tracks", h.ListPublic)
	r.GET("/admin/tracks", h.ListAdmin)
	r.GET("/tracks/random", h.Random)
	r.GET("/tracks/:trackId", h.Get)
	r.POST("/tracks", h.Create)
	r.PUT("/tracks/:trackId", h.Update)
	r.DELETE("/tracks/:trackId", h.Delete)
	r.GET("/tracks/:trackId/credits", h.Credits)

	trackID := uuid.New()

	// Get invalid ID
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tracks/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Get not found
	mock.ExpectQuery(`FROM tracks`).WithArgs(trackID).WillReturnError(sql.ErrNoRows)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tracks/"+trackID.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Create invalid JSON
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tracks", bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Create missing artist_id and artists
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tracks", bytes.NewBufferString(`{"title":"No Artist"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Update invalid JSON
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/tracks/"+trackID.String(), bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Update invalid ID
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/tracks/bad", bytes.NewBufferString(`{"title":"X"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Delete invalid ID
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/tracks/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Delete not found
	expectDeleteTrackTx(mock, trackID, 0, false)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/tracks/"+trackID.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Delete success
	expectDeleteTrackTx(mock, trackID, 1, true)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/tracks/"+trackID.String(), nil))
	require.Equal(t, http.StatusNoContent, w.Code)

	// Credits invalid ID
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tracks/bad/credits", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// ListPublic / ListAdmin / Random DB error handling
	mock.ExpectQuery(`FROM tracks`).WillReturnError(errors.New("db down"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tracks?album_id="+uuid.NewString()+"&artist_id="+uuid.NewString()+"&q=test", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	mock.ExpectQuery(`FROM tracks`).WillReturnError(errors.New("db down"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/tracks", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	mock.ExpectQuery(`FROM tracks`).WillReturnError(errors.New("db down"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tracks/random?limit=5", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	assert.NoError(t, mock.ExpectationsWereMet())
}

func expectDeleteTrackTx(mock sqlmock.Sqlmock, trackID uuid.UUID, affected int64, commit bool) {
	mock.ExpectBegin()
	for _, q := range []string{
		`DELETE FROM playlist_tracks`,
		`DELETE FROM liked_tracks`,
		`DELETE FROM listening_history`,
		`DELETE FROM track_artists`,
		`DELETE FROM track_genres`,
		`DELETE FROM track_credits`,
		`UPDATE import_jobs`,
		`DELETE FROM ingestion_drafts`,
	} {
		mock.ExpectExec(q).WithArgs(trackID).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectExec(`DELETE FROM tracks`).WithArgs(trackID).WillReturnResult(sqlmock.NewResult(0, affected))
	if commit {
		mock.ExpectCommit()
	} else {
		mock.ExpectRollback()
	}
}
