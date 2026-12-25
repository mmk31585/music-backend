package moderation

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestModerationReport_RejectsInvalidBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(nil))

	r := gin.New()
	r.POST("/moderation/report", h.Report)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/moderation/report", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}
