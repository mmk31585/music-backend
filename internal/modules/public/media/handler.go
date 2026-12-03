package media

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	appErr "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/mmk31585/music-backend/internal/platform/streaming"
)

// ServiceInterface defines the service methods needed by the public HTTP handler.
type ServiceInterface interface {
	GetCoverByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error)
	GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error)
	Storage() platformstorage.Storage
}

// Handler serves public media assets (cover images and track audio) without
// authentication so that guests can browse and preview content.
type Handler struct {
	service ServiceInterface
	rdb     *redis.Client
}

func NewHandler(service ServiceInterface, rdb *redis.Client) *Handler {
	return &Handler{service: service, rdb: rdb}
}

// ServeCover godoc
// @Summary Serve track cover image
// @Description Returns the cover image for a track. Publicly accessible, no authentication required.
// @Tags public-media
// @Produce image/*
// @Param trackID path string true "Track ID (UUID)"
// @Success 200 {file} binary "Cover image"
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /public/media/cover/{trackID} [get]
func (h *Handler) ServeCover(c *gin.Context) {
	trackID := c.Param("trackID")
	log := zap.L().With(
		zap.String("step", "public_media_cover"),
		zap.String("track_id", trackID),
		zap.String("path", c.Request.URL.Path),
		zap.String("method", c.Request.Method),
		zap.String("range", c.Request.Header.Get("Range")),
	)

	log.Debug("public media cover request received")

	parsedID, err := uuid.Parse(trackID)
	if err != nil {
		log.Debug("public media cover: invalid track ID", zap.Error(err))
		response.Error(c, appErr.New(http.StatusBadRequest, appErr.CodeBadRequest, "invalid track ID", err))
		return
	}

	asset, err := h.service.GetCoverByTrackID(c.Request.Context(), parsedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			log.Debug("public media cover: cover not found in DB")
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "cover not found", nil))
			return
		}
		log.Debug("public media cover: DB query failed", zap.Error(err))
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to load cover", err))
		return
	}

	log.Debug("public media cover: cover asset resolved", zap.String("object_key", asset.ObjectKey), zap.String("mime", asset.MimeType), zap.Int64("size", asset.FileSize))

	// Verify the object exists in storage before streaming.
	info, err := h.service.Storage().Stat(c.Request.Context(), asset.ObjectKey)
	if err != nil {
		if errors.Is(err, platformstorage.ErrNotFound) {
			log.Debug("public media cover: object not found in storage", zap.String("object_key", asset.ObjectKey))
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "cover object not found in storage", nil))
			return
		}
		log.Debug("public media cover: stat failed", zap.Error(err))
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to stat cover object", err))
		return
	}

	log.Debug("public media cover: calling streaming.Serve")
	streaming.Serve(c.Writer, c.Request, streaming.Source{
		Storage:  h.service.Storage(),
		Key:      asset.ObjectKey,
		Info:     info,
		MimeType: asset.MimeType,
	}, streaming.ServeOpts{})

	log.Debug("public media cover: streaming.Serve returned")
}

// ServeAudio godoc
// @Summary Serve track audio stream
// @Description Streams track audio with Range/206 support. Publicly accessible, no authentication required.
// @Tags public-media
// @Produce audio/*
// @Param trackID path string true "Track ID (UUID)"
// @Param Range header string false "Byte range (e.g. bytes=0-1023)"
// @Success 200 {file} binary "Audio stream"
// @Success 206 {file} binary "Partial audio stream"
// @Failure 404 {object} response.ErrorResponse
// @Failure 416 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /public/media/audio/{trackID} [get]
func (h *Handler) ServeAudio(c *gin.Context) {
	trackID := c.Param("trackID")
	log := zap.L().With(
		zap.String("step", "public_media_audio"),
		zap.String("track_id", trackID),
		zap.String("path", c.Request.URL.Path),
		zap.String("method", c.Request.Method),
		zap.String("range", c.Request.Header.Get("Range")),
	)

	log.Debug("public media audio request received")

	parsedID, err := uuid.Parse(trackID)
	if err != nil {
		log.Debug("public media audio: invalid track ID", zap.Error(err))
		response.Error(c, appErr.New(http.StatusBadRequest, appErr.CodeBadRequest, "invalid track ID", err))
		return
	}

	asset, err := h.service.GetAudioByTrackID(c.Request.Context(), parsedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			log.Debug("public media audio: audio not found in DB")
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "audio not found", nil))
			return
		}
		log.Debug("public media audio: DB query failed", zap.Error(err))
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to load audio", err))
		return
	}

	log.Debug("public media audio: audio asset resolved", zap.String("object_key", asset.ObjectKey), zap.String("mime", asset.MimeType), zap.Int64("size", asset.FileSize))

	// Verify the object exists in storage before streaming.
	info, err := h.service.Storage().Stat(c.Request.Context(), asset.ObjectKey)
	if err != nil {
		if errors.Is(err, platformstorage.ErrNotFound) {
			log.Debug("public media audio: object not found in storage", zap.String("object_key", asset.ObjectKey))
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "audio object not found in storage", nil))
			return
		}
		log.Debug("public media audio: stat failed", zap.Error(err))
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to stat audio object", err))
		return
	}

	log.Debug("public media audio: calling streaming.Serve")
	streaming.Serve(c.Writer, c.Request, streaming.Source{
		Storage:  h.service.Storage(),
		Key:      asset.ObjectKey,
		Info:     info,
		MimeType: asset.MimeType,
	}, streaming.ServeOpts{})

	log.Debug("public media audio: streaming.Serve returned")
}

// MediaAsset is a minimal public-facing media asset view.
type MediaAsset struct {
	ObjectKey string
	MimeType  string
	FileSize  int64
}
