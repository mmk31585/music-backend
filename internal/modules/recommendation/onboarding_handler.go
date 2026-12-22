package recommendation

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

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

type preferencesInput struct {
	DiscoveryStyle  *string   `json:"discovery_style"`
	Languages       *[]string `json:"languages"`
	ExplicitContent *bool     `json:"explicit_content"`
	NewReleases     *bool     `json:"new_releases"`
}

type onboardingProgressRequest struct {
	Step              string            `json:"step"`
	FavoriteArtistIDs *[]string         `json:"favorite_artist_ids"`
	GenreIDs          *[]string         `json:"genre_ids"`
	Preferences       *preferencesInput `json:"preferences"`
}

type onboardingCompleteRequest struct {
	FavoriteArtistIDs *[]string         `json:"favorite_artist_ids"`
	GenreIDs          *[]string         `json:"genre_ids"`
	Preferences       *preferencesInput `json:"preferences"`
}

type updatePreferencesRequest struct {
	DiscoveryStyle    *string   `json:"discovery_style"`
	Languages         *[]string `json:"languages"`
	ExplicitContent   *bool     `json:"explicit_content"`
	NewReleases       *bool     `json:"new_releases"`
	FavoriteArtistIDs *[]string `json:"favorite_artist_ids"`
	GenreIDs          *[]string `json:"genre_ids"`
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

// GetOnboardingStatus returns the user's onboarding progress, selections, and preferences.
func (h *OnboardingHandler) GetOnboardingStatus(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	state, err := h.tasteService.GetOnboardingState(c.Request.Context(), userID)
	if err != nil {
		writeOnboardingError(c, err, "failed to load onboarding status")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": state})
}

// SaveOnboardingProgress saves partial onboarding progress without regressing completed status.
func (h *OnboardingHandler) SaveOnboardingProgress(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	var req onboardingProgressRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	prefs, err := h.mergePreferencesInput(c.Request.Context(), userID, req.Preferences)
	if err != nil {
		writeOnboardingError(c, err, "failed to load existing preferences")
		return
	}

	var artistIDs, genreIDs []string
	if req.FavoriteArtistIDs != nil {
		artistIDs = *req.FavoriteArtistIDs
	}
	if req.GenreIDs != nil {
		genreIDs = *req.GenreIDs
	}

	state, err := h.tasteService.SaveOnboardingProgress(c.Request.Context(), userID, req.Step, artistIDs, genreIDs, prefs)
	if err != nil {
		writeOnboardingError(c, err, "failed to save onboarding progress")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": state})
}

// CompleteOnboarding finishes onboarding, persists selections & preferences, and seeds taste_profiles.
func (h *OnboardingHandler) CompleteOnboarding(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	var req onboardingCompleteRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	prefs, err := h.mergePreferencesInput(c.Request.Context(), userID, req.Preferences)
	if err != nil {
		writeOnboardingError(c, err, "failed to load existing preferences")
		return
	}

	var artistIDs, genreIDs []string
	if req.FavoriteArtistIDs != nil {
		artistIDs = *req.FavoriteArtistIDs
	}
	if req.GenreIDs != nil {
		genreIDs = *req.GenreIDs
	}

	state, err := h.tasteService.CompleteOnboarding(c.Request.Context(), userID, artistIDs, genreIDs, prefs)
	if err != nil {
		writeOnboardingError(c, err, "failed to complete onboarding")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": state})
}

// SkipOnboarding marks onboarding as skipped (without regressing completed status).
func (h *OnboardingHandler) SkipOnboarding(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	state, err := h.tasteService.SkipOnboarding(c.Request.Context(), userID)
	if err != nil {
		writeOnboardingError(c, err, "failed to skip onboarding")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": state})
}

// GetPreferences returns the authenticated user's explicit preferences and selections.
func (h *OnboardingHandler) GetPreferences(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	prefs, err := h.tasteService.GetPreferences(c.Request.Context(), userID)
	if err != nil {
		writeOnboardingError(c, err, "failed to load preferences")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": prefs})
}

// UpdatePreferences updates explicit personalization settings, favorite artists, and/or genres.
func (h *OnboardingHandler) UpdatePreferences(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	var req updatePreferencesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	var prefInput *preferencesInput
	if req.DiscoveryStyle != nil || req.Languages != nil || req.ExplicitContent != nil || req.NewReleases != nil {
		prefInput = &preferencesInput{
			DiscoveryStyle:  req.DiscoveryStyle,
			Languages:       req.Languages,
			ExplicitContent: req.ExplicitContent,
			NewReleases:     req.NewReleases,
		}
	}

	prefs, err := h.mergePreferencesInput(c.Request.Context(), userID, prefInput)
	if err != nil {
		writeOnboardingError(c, err, "failed to load existing preferences")
		return
	}

	var artistIDs, genreIDs []string
	if req.FavoriteArtistIDs != nil {
		artistIDs = *req.FavoriteArtistIDs
	}
	if req.GenreIDs != nil {
		genreIDs = *req.GenreIDs
	}

	updated, err := h.tasteService.UpdatePreferences(c.Request.Context(), userID, prefs, artistIDs, genreIDs)
	if err != nil {
		writeOnboardingError(c, err, "failed to update preferences")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": updated})
}

// ResetPreferences resets explicit preferences and onboarding selections without touching listening history.
func (h *OnboardingHandler) ResetPreferences(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	reset, err := h.tasteService.ResetPreferences(c.Request.Context(), userID)
	if err != nil {
		writeOnboardingError(c, err, "failed to reset preferences")
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": reset})
}

// GetTasteProfile returns the authenticated user's computed taste profile.
func (h *OnboardingHandler) GetTasteProfile(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	profile, err := h.tasteService.GetOrInitProfile(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to load taste profile"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": profile})
}

func (h *OnboardingHandler) mergePreferencesInput(ctx context.Context, userID string, input *preferencesInput) (*UserPreferences, error) {
	if input == nil {
		return nil, nil
	}

	base := defaultUserPreferences(userID)
	existing, err := h.tasteService.GetPreferences(ctx, userID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		base = existing.UserPreferences
	}

	if input.DiscoveryStyle != nil {
		base.DiscoveryStyle = *input.DiscoveryStyle
	}
	if input.Languages != nil {
		base.Languages = *input.Languages
	}
	if input.ExplicitContent != nil {
		base.ExplicitContent = *input.ExplicitContent
	}
	if input.NewReleases != nil {
		base.NewReleases = *input.NewReleases
	}
	return &base, nil
}

func writeOnboardingError(c *gin.Context, err error, fallbackMessage string) {
	if isValidationError(err) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	zap.L().Error("onboarding handler error",
		zap.String("method", c.Request.Method),
		zap.String("path", c.Request.URL.Path),
		zap.Error(err),
	)
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": fallbackMessage})
}

func isValidationError(err error) bool {
	return errors.Is(err, ErrInvalidUserID) ||
		errors.Is(err, ErrInvalidOnboardingStep) ||
		errors.Is(err, ErrInvalidDiscoveryStyle) ||
		errors.Is(err, ErrInvalidLanguage) ||
		errors.Is(err, ErrInvalidArtistID) ||
		errors.Is(err, ErrInvalidGenreID)
}
