package browse

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

// Handler handles HTTP requests for browsing and music exploration.
type Handler struct {
	service *Service
}

// NewHandler creates a new browse Handler.
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// Overview handles GET /api/v1/browse.
func (h *Handler) Overview(c *gin.Context) {
	overview, err := h.service.GetOverview(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "browse overview loaded", overview)
}

// Genres handles GET /api/v1/browse/genres.
func (h *Handler) Genres(c *gin.Context) {
	items, err := h.service.ListGenres(c.Request.Context(), c.Query("parent_id"))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "browse genres listed", items)
}

// Years handles GET /api/v1/browse/years.
func (h *Handler) Years(c *gin.Context) {
	data, err := h.service.ListYears(c.Request.Context())
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "browse years listed", data)
}

// Albums handles GET /api/v1/browse/albums.
func (h *Handler) Albums(c *gin.Context) {
	limit, offset := parsePagination(c)

	filter := AlbumFilter{
		Genre:       strings.TrimSpace(c.Query("genre")),
		ReleaseType: strings.TrimSpace(c.Query("release_type")),
		Sort:        strings.TrimSpace(c.Query("sort")),
		Limit:       limit,
		Offset:      offset,
	}

	if rawFrom := strings.TrimSpace(c.Query("year_from")); rawFrom != "" {
		y, err := strconv.Atoi(rawFrom)
		if err != nil || y < 1000 || y > 9999 {
			response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid year_from", nil))
			return
		}
		filter.YearFrom = &y
	}

	if rawTo := strings.TrimSpace(c.Query("year_to")); rawTo != "" {
		y, err := strconv.Atoi(rawTo)
		if err != nil || y < 1000 || y > 9999 {
			response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid year_to", nil))
			return
		}
		filter.YearTo = &y
	}

	if rawArtistID := strings.TrimSpace(c.Query("artist_id")); rawArtistID != "" {
		uid, err := uuid.Parse(rawArtistID)
		if err != nil {
			response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid artist_id", nil))
			return
		}
		filter.ArtistID = &uid
	}

	page, err := h.service.ListAlbums(c.Request.Context(), filter)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "browse albums listed", page)
}

// Artists handles GET /api/v1/browse/artists.
func (h *Handler) Artists(c *gin.Context) {
	limit, offset := parsePagination(c)

	filter := ArtistFilter{
		Genre:   strings.TrimSpace(c.Query("genre")),
		Country: strings.TrimSpace(c.Query("country")),
		Sort:    strings.TrimSpace(c.Query("sort")),
		Limit:   limit,
		Offset:  offset,
	}

	page, err := h.service.ListArtists(c.Request.Context(), filter)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "browse artists listed", page)
}

func parsePagination(c *gin.Context) (int, int) {
	limit := DefaultLimit
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}

	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			offset = parsed
		}
	}

	return normalizePagination(limit, offset)
}
