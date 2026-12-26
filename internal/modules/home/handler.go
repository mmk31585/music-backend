package home

import (
	"context"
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

	windowDays := 0
	if v := c.Query("window_days"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			if parsed > 365 {
				parsed = 365
			}
			windowDays = parsed
		}
	}

	var (
		results    []TrackCardResponse
		hasMore    bool
		nextCursor string
		err        error
	)
	if windowDays > 0 {
		if ws, ok := h.service.(interface {
			NewReleasesWithWindow(ctx context.Context, limit int, cursor string, scope string, windowDays int) ([]TrackCardResponse, bool, string, error)
		}); ok {
			results, hasMore, nextCursor, err = ws.NewReleasesWithWindow(c.Request.Context(), limit, cursor, scope, windowDays)
		} else {
			results, hasMore, nextCursor, err = h.service.NewReleases(c.Request.Context(), limit, cursor, scope)
		}
	} else {
		results, hasMore, nextCursor, err = h.service.NewReleases(c.Request.Context(), limit, cursor, scope)
	}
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

// GetPopularHandler handles GET /tracks/popular.
func (h *Handler) GetPopularHandler(c *gin.Context) {
	limit := 20
	if v := c.Query("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 50 {
		limit = 50
	}

	results, err := h.service.GetPopular(c.Request.Context(), limit)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "popular tracks listed", results)
}

// RecentlyPlayedHandler handles GET /home/recently-played.
func (h *Handler) RecentlyPlayedHandler(c *gin.Context) {
	limit := 10
	if v := c.Query("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 50 {
		limit = 50
	}

	cursor := c.Query("cursor")
	userID := authUserID(c)

	results, hasMore, nextCursor, err := h.service.GetRecentlyPlayed(
		c.Request.Context(), userID, limit, cursor,
	)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "recently played tracks listed", NewReleasesResponse{
		Items:      results,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	})
}

// GetFeaturedHandler handles GET /tracks/featured.
// @Summary Featured tracks (public)
// @Description Return live featured campaigns joined with discoverable tracks.
// @Tags tracks
// @Produce json
// @Param limit query int false "page size (default 5, max 10)"
// @Param cursor query string false "opaque keyset cursor from previous page"
// @Success 200 {object} response.SuccessResponseData[FeaturedListResponse]
// @Failure 500 {object} response.ErrorResponse
// @Router /tracks/featured [get]
func (h *Handler) GetFeaturedHandler(c *gin.Context) {
	limit := FeaturedDefaultLimit
	if v := c.Query("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > FeaturedMaxLimit {
		limit = FeaturedMaxLimit
	}

	cursor := c.Query("cursor")

	resp, err := h.service.ListLiveFeaturedForPublic(c.Request.Context(), limit, cursor)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "featured tracks listed", resp)
}

// CreateFeaturedHandler handles POST /admin/featured.
// @Summary Create featured track (admin)
// @Description Create a new featured track campaign.
// @Tags admin, featured
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body CreateFeaturedRequest true "featured track request"
// @Success 201 {object} response.SuccessResponseData[FeaturedTrackResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/featured [post]
func (h *Handler) CreateFeaturedHandler(c *gin.Context) {
	actorID := authUserID(c)
	if actorID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	var req CreateFeaturedRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed", nil))
		return
	}

	resp, err := h.service.CreateFeatured(c.Request.Context(), actorID, req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusCreated, "featured track created", resp)
}

// ListFeaturedAdminHandler handles GET /admin/featured.
// @Summary List featured tracks (admin)
// @Description List featured tracks with optional filters (status, live, expired).
// @Tags admin, featured
// @Produce json
// @Security Bearer
// @Param limit query int false "page size (default 20, max 100)"
// @Param offset query int false "offset (default 0)"
// @Param status query string false "filter by status (draft, published, disabled)"
// @Param live query string false "filter to live items (true)"
// @Param expired query string false "filter to expired items (true)"
// @Success 200 {object} response.SuccessResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/featured [get]
func (h *Handler) ListFeaturedAdminHandler(c *gin.Context) {
	actorID := authUserID(c)
	if actorID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	limit := 20
	if v := c.Query("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if v := c.Query("offset"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	items, total, err := h.service.ListFeaturedAdmin(
		c.Request.Context(), limit, offset,
		c.Query("status"), c.Query("live"), c.Query("expired"),
	)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "featured tracks listed", gin.H{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// GetFeaturedAdminHandler handles GET /admin/featured/:id.
// @Summary Get featured track (admin)
// @Description Get a featured track by ID.
// @Tags admin, featured
// @Produce json
// @Security Bearer
// @Param id path string true "featured track ID"
// @Success 200 {object} response.SuccessResponseData[FeaturedTrackResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/featured/{id} [get]
func (h *Handler) GetFeaturedAdminHandler(c *gin.Context) {
	actorID := authUserID(c)
	if actorID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	id := c.Param("id")
	resp, err := h.service.GetFeaturedByID(c.Request.Context(), id)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "featured track retrieved", resp)
}

// UpdateFeaturedHandler handles PATCH /admin/featured/:id.
// @Summary Update featured track (admin)
// @Description Update a featured track campaign.
// @Tags admin, featured
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "featured track ID"
// @Param request body map[string]any true "featured track updates"
// @Success 200 {object} response.SuccessResponseData[FeaturedTrackResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/featured/{id} [patch]
func (h *Handler) UpdateFeaturedHandler(c *gin.Context) {
	actorID := authUserID(c)
	if actorID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	id := c.Param("id")
	var updates map[string]any
	if err := c.ShouldBindJSON(&updates); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	resp, err := h.service.UpdateFeatured(c.Request.Context(), id, actorID, updates)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "featured track updated", resp)
}

// DeleteFeaturedHandler handles DELETE /admin/featured/:id.
// @Summary Delete featured track (admin)
// @Description Soft-delete a featured track campaign.
// @Tags admin, featured
// @Produce json
// @Security Bearer
// @Param id path string true "featured track ID"
// @Success 200 {object} response.SuccessResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/featured/{id} [delete]
func (h *Handler) DeleteFeaturedHandler(c *gin.Context) {
	actorID := authUserID(c)
	if actorID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	id := c.Param("id")
	if err := h.service.DeleteFeatured(c.Request.Context(), id, actorID); err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "featured track deleted", struct{}{})
}

// PlaybackEventsHandler handles POST /playback/events.
// @Summary Record playback event
// @Description Record a playback_started or qualified_play event. Optional auth.
// @Tags playback
// @Accept json
// @Produce json
// @Param request body PlaybackEventRequest true "playback event request"
// @Success 200 {object} response.SuccessResponseData[PlaybackEventResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /playback/events [post]
func (h *Handler) PlaybackEventsHandler(c *gin.Context) {
	var req PlaybackEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed", nil))
		return
	}

	actorID := authUserID(c) // empty if not authenticated

	var anonymousID *string
	if actorID == "" {
		// Guests must provide anonymous_id
		if req.AnonymousID == nil || *req.AnonymousID == "" {
			response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "anonymous_id required for unauthenticated requests", nil))
			return
		}
		anonymousID = req.AnonymousID
	}

	resp, err := h.service.RecordPlaybackEvent(c.Request.Context(), actorID, anonymousID, req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "playback event recorded", resp)
}

// authUserID extracts the authenticated user ID from the Gin context.
func authUserID(c *gin.Context) string {
	if v, ok := c.Get("auth_user_id"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Compile-time checks.
var _ = apperrors.CodeInternal
