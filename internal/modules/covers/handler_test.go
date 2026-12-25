package covers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestHandleCoverCallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(nil)

	r := gin.New()
	r.POST("/covers/callback", h.HandleCoverCallback)

	t.Run("invalid json returns 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/covers/callback", strings.NewReader(`{`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("invalid album_id uuid returns 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/covers/callback", strings.NewReader(`{"album_id":"not-a-uuid"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("valid album_id without cover_url returns 200", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"album_id":"` + uuid.NewString() + `"}`
		req := httptest.NewRequest(http.MethodPost, "/covers/callback", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})
}
