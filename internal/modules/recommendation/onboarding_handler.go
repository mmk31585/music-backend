package recommendation

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/mmk31585/music-backend/internal/platform/web"
)

type OnboardingHandler struct {
	tasteService *TasteProfileService
}

func NewOnboardingHandler(tasteService *TasteProfileService) *OnboardingHandler {
	return &OnboardingHandler{tasteService: tasteService}
}

type onboardingGenresRequest struct {
	GenreIDs  []string `json:"genre_ids"`
	ArtistIDs []string `json:"artist_ids"`
}

// SetOnboardingGenres saves the user's cold-start genre & artist preferences.
// Called once after registration (though not strictly enforced — overwrites).
func (h *OnboardingHandler) SetOnboardingGenres(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	var req onboardingGenresRequest
	if err := c.ShouldBindJSON(&req); err != nil || (len(req.GenreIDs) == 0 && len(req.ArtistIDs) == 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: at least one genre_id or artist_id required"})
		return
	}

	if err := h.tasteService.SetOnboardingPreferences(c.Request.Context(), userID, req.GenreIDs, req.ArtistIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save onboarding preferences"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}
