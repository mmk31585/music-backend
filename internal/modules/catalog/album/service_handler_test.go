package album

import (
	"bytes"
	"context"
	"database/sql"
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

func newTestRouter(t *testing.T) (*sqlmock.Sqlmock, *Service, *gin.Engine, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo)
	h := NewHandler(svc)

	r := gin.New()
	r.GET("/albums", h.List)
	r.GET("/albums/:albumID", h.Get)
	r.POST("/albums", h.Create)
	r.PUT("/albums/:albumID", h.Update)
	r.DELETE("/albums/:albumID", h.Delete)
	r.GET("/albums/:albumID/tracks", h.Tracks)
	r.GET("/albums/:albumID/artists", h.Artists)
	r.PUT("/albums/:albumID/artists", h.ReplaceArtists)

	return &mock, svc, r, func() { _ = db.Close() }
}

func albumCols() []string {
	return []string{"id", "artist_id", "title", "slug", "cover_url", "cover_media_id", "release_date", "album_type", "created_at", "updated_at"}
}

func albumArtistCols() []string {
	return []string{"artist_id", "name", "slug", "role", "position"}
}

func TestService_Create_CallsOnPublishedHookAndIsNonFatal(t *testing.T) {
	mockPtr, svc, _, cleanup := newTestRouter(t)
	defer cleanup()
	mock := *mockPtr

	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now().UTC()

	var notifiedID, notifiedTitle string
	svc.SetOnPublished(func(_ context.Context, id, title string) error {
		notifiedID = id
		notifiedTitle = title
		return errors.New("notification bus down")
	})

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO albums`).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Night Sky", "night-sky", nil, nil, nil, "album", now, nil))
	mock.ExpectExec(`DELETE FROM album_artists`).WithArgs(albumID).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO album_artists`).
		WithArgs(albumID, artistID, "primary", 1).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Night Sky", "night-sky", nil, nil, nil, "album", now, nil))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()).
			AddRow(artistID, "Artist", "artist", "primary", 1))

	created, err := svc.Create(context.Background(), CreateRequest{
		ArtistID: artistID,
		Title:    "Night Sky",
	})
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, albumID.String(), notifiedID)
	assert.Equal(t, "Night Sky", notifiedTitle)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_CRUDAndEdgeCases(t *testing.T) {
	mockPtr, _, r, cleanup := newTestRouter(t)
	defer cleanup()
	mock := *mockPtr

	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now().UTC()

	// List filtered by artist_id
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE artist_id = \$1`).
		WithArgs(artistID, 20, 0).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dawn", "dawn", nil, nil, nil, "album", now, nil))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums?artist_id="+artistID.String(), nil))
	require.Equal(t, http.StatusOK, w.Code)

	// List DB error
	mock.ExpectQuery(`FROM albums`).WillReturnError(errors.New("boom"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	// Get invalid ID
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums/not-a-uuid", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Get not found
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnError(sql.ErrNoRows)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums/"+albumID.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Get success
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dawn", "dawn", nil, nil, nil, "album", now, nil))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()).
			AddRow(artistID, "Artist One", "artist-one", "primary", 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums/"+albumID.String(), nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Artist One")

	// Create invalid JSON
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/albums", bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Update invalid release_date
	badDate := "not-a-date"
	body, _ := json.Marshal(UpdateRequest{ReleaseDate: &badDate})
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dawn", "dawn", nil, nil, nil, "album", now, nil))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()))
	mock.ExpectBegin()
	mock.ExpectRollback()
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/albums/"+albumID.String(), bytes.NewReader(body)))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Update success
	newTitle := "Dusk"
	body, _ = json.Marshal(UpdateRequest{Title: &newTitle})
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dawn", "dawn", nil, nil, nil, "album", now, nil))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()))
	mock.ExpectBegin()
	mock.ExpectQuery(`UPDATE albums`).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dusk", "dusk", nil, nil, nil, "album", now, &now))
	mock.ExpectCommit()
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE id = \$1`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumCols()).
			AddRow(albumID, artistID, "Dusk", "dusk", nil, nil, nil, "album", now, &now))
	mock.ExpectQuery(`FROM album_artists aa`).
		WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/albums/"+albumID.String(), bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Dusk")

	// Delete invalid id
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/albums/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Delete not found
	mock.ExpectExec(`DELETE FROM albums`).WithArgs(albumID).WillReturnResult(sqlmock.NewResult(0, 0))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/albums/"+albumID.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Delete success
	mock.ExpectExec(`DELETE FROM albums`).WithArgs(albumID).WillReturnResult(sqlmock.NewResult(0, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/albums/"+albumID.String(), nil))
	require.Equal(t, http.StatusNoContent, w.Code)

	// Tracks invalid id
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/albums/bad/tracks", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// ReplaceArtists success
	replaceBody, _ := json.Marshal([]AlbumArtistRequest{{ArtistID: artistID}})
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(albumID).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`DELETE FROM album_artists`).WithArgs(albumID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO album_artists`).WithArgs(albumID, artistID, "primary", 1).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE albums`).WithArgs(albumID, artistID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectQuery(`FROM album_artists aa`).WithArgs(albumID).
		WillReturnRows(sqlmock.NewRows(albumArtistCols()).
			AddRow(artistID, "Artist One", "artist-one", "primary", 1))

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/albums/"+albumID.String()+"/artists", bytes.NewReader(replaceBody)))
	require.Equal(t, http.StatusOK, w.Code)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestService_ListByArtistAndHelpers(t *testing.T) {
	mockPtr, svc, _, cleanup := newTestRouter(t)
	defer cleanup()
	mock := *mockPtr

	_, err := svc.ListByArtist(context.Background(), "invalid")
	require.Error(t, err)

	artistID := uuid.New()
	mock.ExpectQuery(`FROM albums[\s\S]*WHERE artist_id = \$1`).
		WithArgs(artistID, 100, 0).
		WillReturnRows(sqlmock.NewRows(albumCols()))

	items, err := svc.ListByArtist(context.Background(), artistID.String())
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.Nil(t, AlbumToResponse(nil))
	assert.NoError(t, mock.ExpectationsWereMet())
}
