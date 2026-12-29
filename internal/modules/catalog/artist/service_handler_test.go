package artist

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

func artistCols() []string {
	return []string{
		"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
		"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
	}
}

func TestHandler_ArtistCRUDAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := NewService(NewRepository(sqlx.NewDb(db, "pgx")))
	h := NewHandler(svc)
	r := gin.New()
	r.GET("/artists", h.List)
	r.GET("/artists/:artistID", h.Get)
	r.POST("/artists", h.Create)
	r.PUT("/artists/:artistID", h.Update)
	r.DELETE("/artists/:artistID", h.Delete)
	r.GET("/artists/:artistID/overview", h.Overview)

	id := uuid.New()
	now := time.Now().UTC()

	// List
	mock.ExpectQuery(`FROM artists`).WithArgs(20, 0).
		WillReturnRows(sqlmock.NewRows(artistCols()).
			AddRow(id, "Shajarian", "shajarian", nil, nil, nil, nil, nil, true, 1000, now, nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artists", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Shajarian")

	// List error
	mock.ExpectQuery(`FROM artists`).WillReturnError(errors.New("db down"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artists", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	// Get invalid
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artists/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Get not found
	mock.ExpectQuery(`FROM artists[\s\S]*WHERE id = \$1`).WithArgs(id).WillReturnError(sql.ErrNoRows)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artists/"+id.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Get success
	mock.ExpectQuery(`FROM artists[\s\S]*WHERE id = \$1`).WithArgs(id).
		WillReturnRows(sqlmock.NewRows(artistCols()).
			AddRow(id, "Shajarian", "shajarian", nil, nil, nil, nil, nil, true, 1000, now, nil))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artists/"+id.String(), nil))
	require.Equal(t, http.StatusOK, w.Code)

	// Create invalid JSON
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/artists", bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Create success
	body, _ := json.Marshal(CreateRequest{Name: "Kayhan Kalhor"})
	mock.ExpectQuery(`INSERT INTO artists`).
		WillReturnRows(sqlmock.NewRows(artistCols()).
			AddRow(id, "Kayhan Kalhor", "kayhan-kalhor", nil, nil, nil, nil, nil, true, 500, now, nil))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/artists", bytes.NewReader(body)))
	require.Equal(t, http.StatusCreated, w.Code)

	// Update success
	newName := "Kayhan"
	body, _ = json.Marshal(UpdateRequest{Name: &newName})
	mock.ExpectQuery(`FROM artists[\s\S]*WHERE id = \$1`).WithArgs(id).
		WillReturnRows(sqlmock.NewRows(artistCols()).
			AddRow(id, "Kayhan Kalhor", "kayhan-kalhor", nil, nil, nil, nil, nil, true, 500, now, nil))
	mock.ExpectQuery(`UPDATE artists`).
		WillReturnRows(sqlmock.NewRows(artistCols()).
			AddRow(id, "Kayhan", "kayhan", nil, nil, nil, nil, nil, true, 500, now, &now))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/artists/"+id.String(), bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code)

	// Delete invalid
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/artists/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Delete not found
	mock.ExpectExec(`DELETE FROM artists`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 0))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/artists/"+id.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Delete success
	mock.ExpectExec(`DELETE FROM artists`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/artists/"+id.String(), nil))
	require.Equal(t, http.StatusNoContent, w.Code)

	// Invalid UUID branches on service methods
	ctx := context.Background()
	_, err = svc.GetOverview(ctx, "bad")
	assert.Error(t, err)
	_, err = svc.ListTracks(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ListAlbums(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ListSingles(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ListAppearsOn(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ListTopTracks(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ListRelated(ctx, "bad", 10, 0)
	assert.Error(t, err)
	_, err = svc.ReplaceRelated(ctx, "bad", nil)
	assert.Error(t, err)

	// Response mappers
	tr := artistTrackToResponse(&ArtistTrack{ID: id, Title: "T", Slug: "t", DurationSeconds: 100})
	assert.Equal(t, "T", tr.Title)
	al := artistAlbumToResponse(&ArtistAlbum{ID: id, Title: "A", Slug: "a", AlbumType: "album"})
	assert.Equal(t, "A", al.Title)

	assert.NoError(t, mock.ExpectationsWereMet())
}
