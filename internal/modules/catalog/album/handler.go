package album

import (
	"errors"
	"net/http"

	"github.com/mmk31585/music-backend/internal/modules/catalog/common"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// List godoc
// @Summary List albums
// @Description Returns a paginated list of albums. Supports optional filtering by artist_id.
// @Tags albums
// @Produce json
// @Param limit query int false "Maximum number of items to return"
// @Param offset query int false "Number of items to skip"
// @Param artist_id query string false "Filter by artist ID"
// @Success 200 {array} AlbumResponse
// @Failure 500 {object} map[string]interface{}
// @Router /albums [get]
func (h *Handler) List(c *gin.Context) {
	p := common.ParsePagination(c)

	var opts ListOptions
	if artistID := c.Query("artist_id"); artistID != "" {
		uid, err := uuid.Parse(artistID)
		if err == nil {
			opts.ArtistID = &uid
		}
	}

	items, err := h.service.List(c.Request.Context(), p.Limit, p.Offset, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list albums"})
		return
	}

	c.JSON(http.StatusOK, AlbumListToResponse(items))
}

// Get godoc
// @Summary Get album by ID
// @Description Returns a single album by its ID.
// @Tags albums
// @Produce json
// @Param albumID path string true "Album ID"
// @Success 200 {object} AlbumResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /albums/{albumID} [get]
func (h *Handler) Get(c *gin.Context) {
	item, err := h.service.GetByID(c.Request.Context(), c.Param("albumID"))
	if errors.Is(err, common.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "album not found"})
		return
	}
	if errors.Is(err, common.ErrInvalidInput) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid album id"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get album"})
		return
	}
	c.JSON(http.StatusOK, AlbumToResponse(item))
}

// Create godoc
// @Summary Create album
// @Description Creates a new album.
// @Tags albums
// @Accept json
// @Produce json
// @Param request body CreateRequest true "Album creation payload"
// @Success 201 {object} AlbumResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /albums [post]
func (h *Handler) Create(c *gin.Context) {
	var req CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	item, err := h.service.Create(c.Request.Context(), req)
	if errors.Is(err, common.ErrForeignKey) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid artist_id"})
		return
	}
	if errors.Is(err, common.ErrConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "album conflict"})
		return
	}
	if errors.Is(err, common.ErrInvalidInput) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid release_date"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create album"})
		return
	}
	c.JSON(http.StatusCreated, AlbumToResponse(item))
}

// Update godoc
// @Summary Update album
// @Description Updates an existing album by ID.
// @Tags albums
// @Accept json
// @Produce json
// @Param albumID path string true "Album ID"
// @Param request body UpdateRequest true "Album update payload"
// @Success 200 {object} AlbumResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /albums/{albumID} [put]
func (h *Handler) Update(c *gin.Context) {
	var req UpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	item, err := h.service.Update(c.Request.Context(), c.Param("albumID"), req)
	if errors.Is(err, common.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "album not found"})
		return
	}
	if errors.Is(err, common.ErrInvalidInput) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid input"})
		return
	}
	if errors.Is(err, common.ErrConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "album conflict"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update album"})
		return
	}
	c.JSON(http.StatusOK, AlbumToResponse(item))
}

// Delete godoc
// @Summary Delete album
// @Description Deletes an album by ID.
// @Tags albums
// @Produce json
// @Param albumID path string true "Album ID"
// @Success 204 "No Content"
// @Failure 400 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /albums/{albumID} [delete]
func (h *Handler) Delete(c *gin.Context) {
	err := h.service.Delete(c.Request.Context(), c.Param("albumID"))
	if errors.Is(err, common.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "album not found"})
		return
	}
	if errors.Is(err, common.ErrInvalidInput) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid album id"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete album"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) Tracks(c *gin.Context) {
	p := common.ParsePagination(c)

	items, err := h.service.ListTracks(
		c.Request.Context(),
		c.Param("albumID"),
		p.Limit,
		p.Offset,
	)
	if errors.Is(err, common.ErrInvalidInput) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid album id"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list album tracks"})
		return
	}

	c.JSON(http.StatusOK, AlbumTrackListToResponse(items))
}

func (h *Handler) Artists(c *gin.Context) {
	albumID := c.Param("albumID")

	items, err := h.service.ListArtists(c.Request.Context(), albumID)
	if err != nil {
		switch {
		case errors.Is(err, common.ErrInvalidInput):
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		case errors.Is(err, common.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to fetch album artists"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    AlbumArtistListToResponse(items),
	})
}

func (h *Handler) ReplaceArtists(c *gin.Context) {
	albumID := c.Param("albumID")

	var req []AlbumArtistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	items, err := h.service.ReplaceArtists(c.Request.Context(), albumID, req)
	if err != nil {
		switch {
		case errors.Is(err, common.ErrInvalidInput):
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		case errors.Is(err, common.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to replace album artists"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}
