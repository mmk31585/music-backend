package reputation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/stretchr/testify/assert"
)

type stubReputationService struct {
	ServiceInterface
	gotLimit int
}

func (s *stubReputationService) GetTopContributors(_ context.Context, limit int) ([]ReputationSummary, error) {
	s.gotLimit = limit
	return []ReputationSummary{}, nil
}

func (s *stubReputationService) GetTrustTiers(_ context.Context) ([]TrustTier, error) {
	return []TrustTier{}, nil
}

func TestReputationHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &stubReputationService{}
	h := NewHandler(svc)

	r := gin.New()
	r.GET("/top", response.Wrap(h.GetTopContributors))
	r.GET("/tiers", response.Wrap(h.GetTrustTiers))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/top?limit=notanumber", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 10, svc.gotLimit, "invalid limit should fall back to 10")

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/tiers", nil))
	assert.Equal(t, http.StatusOK, w2.Code)
}
