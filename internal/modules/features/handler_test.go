package features

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFeaturesList(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.FeaturesConfig{
		Analytics:      true,
		Recommendation: true,
		Search:         true,
		Social:         false,
	}

	h := NewHandler(cfg)
	r := gin.New()
	api := r.Group("/api/v1")
	RegisterRoutes(api, h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/features", nil))
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Success bool            `json:"success"`
		Data    map[string]bool `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, resp.Data["analytics"])
	assert.True(t, resp.Data["recommendation"])
	assert.True(t, resp.Data["search"])
	assert.False(t, resp.Data["social"])
	assert.False(t, resp.Data["redesignedPlayer"])
}
