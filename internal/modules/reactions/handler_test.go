package reactions

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestReactionsHandler_RejectsInvalidBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(nil))

	r := gin.New()
	r.POST("/reactions", h.React)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/reactions", strings.NewReader(`{invalid`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}
