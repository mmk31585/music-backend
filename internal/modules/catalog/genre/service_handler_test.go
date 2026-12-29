package genre

import (
	"bytes"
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

func TestHandler_GenreCRUD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	h := NewHandler(NewService(NewRepository(sqlx.NewDb(db, "pgx"))))
	r := gin.New()
	r.GET("/genres", h.List)
	r.GET("/genres/:genreID", h.Get)
	r.POST("/genres", h.Create)
	r.PUT("/genres/:genreID", h.Update)
	r.DELETE("/genres/:genreID", h.Delete)

	id := uuid.New()
	now := time.Now().UTC()
	cols := []string{"id", "name", "slug", "created_at"}

	// List
	mock.ExpectQuery(`FROM genres`).WithArgs(20, 0).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(id, "Traditional", "traditional", now))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/genres", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Traditional")

	// List error
	mock.ExpectQuery(`FROM genres`).WillReturnError(errors.New("db down"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/genres", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)

	// Get invalid
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/genres/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Get not found
	mock.ExpectQuery(`FROM genres[\s\S]*WHERE id = \$1`).WithArgs(id).WillReturnError(sql.ErrNoRows)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/genres/"+id.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Get success
	mock.ExpectQuery(`FROM genres[\s\S]*WHERE id = \$1`).WithArgs(id).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(id, "Pop", "pop", now))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/genres/"+id.String(), nil))
	require.Equal(t, http.StatusOK, w.Code)

	// Create invalid JSON
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/genres", bytes.NewBufferString("{")))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Create success
	body, _ := json.Marshal(CreateRequest{Name: "Rock"})
	mock.ExpectQuery(`INSERT INTO genres`).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(id, "Rock", "rock", now))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/genres", bytes.NewReader(body)))
	require.Equal(t, http.StatusCreated, w.Code)

	// Update success
	newName := "Indie Rock"
	body, _ = json.Marshal(UpdateRequest{Name: &newName})
	mock.ExpectQuery(`FROM genres[\s\S]*WHERE id = \$1`).WithArgs(id).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(id, "Rock", "rock", now))
	mock.ExpectQuery(`UPDATE genres`).
		WillReturnRows(sqlmock.NewRows(cols).AddRow(id, "Indie Rock", "indie-rock", now))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/genres/"+id.String(), bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code)

	// Delete invalid
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/genres/bad", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Delete not found
	mock.ExpectExec(`DELETE FROM genres`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 0))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/genres/"+id.String(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	// Delete success
	mock.ExpectExec(`DELETE FROM genres`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/genres/"+id.String(), nil))
	require.Equal(t, http.StatusNoContent, w.Code)

	assert.NoError(t, mock.ExpectationsWereMet())
}
