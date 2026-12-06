package home

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/common/validator"
)

// Handler handles track lookup HTTP requests.
type Handler struct {
	service   ServiceInterface
	validator *validator.Validator
}

// NewHandler creates a new track lookup handler.
func NewHandler(service ServiceInterface, validator *validator.Validator) *Handler {
	return &Handler{
		service:   service,
		validator: validator,
	}
}

// LookupTracksHandler handles POST /tracks/lookup.
// @Summary Batch lookup tracks
// @Description Look up multiple tracks by ID, returning per-ID status (ok/unavailable/not_found)
// @Tags tracks
// @Accept json
// @Produce json
// @Param request body LookupRequest true "track ID lookup request"
// @Success 200 {object} response.SuccessResponseData[LookupResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /tracks/lookup [post]
func (h *Handler) LookupTracksHandler(c *gin.Context) {
	var req LookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed", nil))
		return
	}

	results, err := h.service.BatchLookup(c.Request.Context(), req.IDs)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "tracks looked up", LookupResponse{Results: results})
}

// NewReleasesHandler handles GET /tracks/new-releases.
// @Summary New releases with keyset pagination
// @Description Return discoverable tracks ordered by published_at DESC, id DESC.
// Supports keyset pagination via cursor, optional home-section window, and
// optional auth. Invalid/tampered cursor returns 400 INVALID_CURSOR.
// @Tags tracks
// @Produce json
// @Param limit query int false "page size (default 20, max 50)"
// @Param cursor query string false "opaque keyset cursor from previous page"
// @Param scope query string false "home restricts to last HOME_NEW_RELEASES_WINDOW_DAYS days"
// @Param window_days query int false "override window days (home scope only)"
// @Success 200 {object} response.SuccessResponseData[NewReleasesResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /tracks/new-releases [get]
func (h *Handler) NewReleasesHandler(c *gin.Context) {
	limit := 20
	if v := c.Query("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 50 {
		limit = 50
	}

	cursor := c.Query("cursor")
	scope := c.Query("scope")

	results, hasMore, nextCursor, err := h.service.NewReleases(
		c.Request.Context(), limit, cursor, scope,
	)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "new releases listed", NewReleasesResponse{
		Items:      results,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	})
}

// Compile-time checks.
var _ = apperrors.CodeInternal
