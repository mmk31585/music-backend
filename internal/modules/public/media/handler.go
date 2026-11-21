package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	appErr "music/internal/common/errors"
	"music/internal/common/response"
)

// ServiceInterface defines the service methods needed by the public HTTP handler.
type ServiceInterface interface {
	GetCoverByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error)
	GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error)
	GetMediaObject(ctx context.Context, objectKey string) (io.ReadCloser, error)
}

// Handler serves public media assets (cover images and track audio) without
// authentication so that guests can browse and preview content.
type Handler struct {
	service ServiceInterface
}

func NewHandler(service ServiceInterface) *Handler {
	return &Handler{service: service}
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
	trackID, err := uuid.Parse(c.Param("trackID"))
	if err != nil {
		response.Error(c, appErr.New(http.StatusBadRequest, appErr.CodeBadRequest, "invalid track ID", err))
		return
	}

	asset, err := h.service.GetCoverByTrackID(c.Request.Context(), trackID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "cover not found", nil))
			return
		}
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to load cover", err))
		return
	}

	h.serveAsset(c, asset.ObjectKey, asset.MimeType, asset.FileSize)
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
	trackID, err := uuid.Parse(c.Param("trackID"))
	if err != nil {
		response.Error(c, appErr.New(http.StatusBadRequest, appErr.CodeBadRequest, "invalid track ID", err))
		return
	}

	asset, err := h.service.GetAudioByTrackID(c.Request.Context(), trackID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "audio not found", nil))
			return
		}
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to load audio", err))
		return
	}

	h.serveAsset(c, asset.ObjectKey, asset.MimeType, asset.FileSize)
}

// serveAsset streams a media asset from storage with Range/206/416 support.
// When fileSize is unknown (<=0), falls back to a full 200 response with
// chunked transfer encoding (Range requests are not satisfiable without a size).
func (h *Handler) serveAsset(c *gin.Context, objectKey, mimeType string, fileSize int64) {
	obj, err := h.service.GetMediaObject(c.Request.Context(), objectKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			response.Error(c, appErr.New(http.StatusNotFound, appErr.CodeNotFound, "media file not found", nil))
			return
		}
		response.Error(c, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "failed to read media", err))
		return
	}
	defer obj.Close()

	contentType := "application/octet-stream"
	if mimeType != "" {
		contentType = mimeType
	}

	c.Header("Content-Type", contentType)
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "public, max-age=3600, immutable")
	c.Header("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, Content-Length")

	// Unknown size: stream the whole file with chunked transfer encoding.
	if fileSize <= 0 {
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, obj)
		return
	}

	rangeHeader := c.GetHeader("Range")
	if rangeHeader == "" {
		c.Header("Content-Length", strconv.FormatInt(fileSize, 10))
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, obj)
		return
	}

	if !strings.HasPrefix(rangeHeader, "bytes=") {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", "bytes */"+strconv.FormatInt(fileSize, 10))
		return
	}

	ranges := strings.TrimPrefix(rangeHeader, "bytes=")
	parts := strings.Split(ranges, "-")
	if len(parts) != 2 {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", "bytes */"+strconv.FormatInt(fileSize, 10))
		return
	}

	startStr := strings.TrimSpace(parts[0])
	endStr := strings.TrimSpace(parts[1])

	var start, end int64
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n < 0 {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", "bytes */"+strconv.FormatInt(fileSize, 10))
			return
		}
		start = fileSize - n
		if start < 0 {
			start = 0
		}
		end = fileSize - 1
	} else {
		start, err = strconv.ParseInt(startStr, 10, 64)
		if err != nil || start < 0 || start >= fileSize {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", "bytes */"+strconv.FormatInt(fileSize, 10))
			return
		}
		if endStr == "" {
			end = fileSize - 1
		} else {
			end, err = strconv.ParseInt(endStr, 10, 64)
			if err != nil || end < start {
				c.Status(http.StatusRequestedRangeNotSatisfiable)
				c.Header("Content-Range", "bytes */"+strconv.FormatInt(fileSize, 10))
				return
			}
			if end >= fileSize {
				end = fileSize - 1
			}
		}
	}

	contentLength := end - start + 1
	c.Header("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(fileSize, 10))
	c.Header("Content-Length", strconv.FormatInt(contentLength, 10))
	c.Status(http.StatusPartialContent)

	if seeker, ok := obj.(interface{ Seek(int64, int) (int64, error) }); ok {
		_, _ = seeker.Seek(start, io.SeekStart)
	}

	limitReader := io.LimitReader(obj, contentLength)
	_, _ = io.Copy(c.Writer, limitReader)
}

// MediaAsset is a minimal public-facing media asset view.
type MediaAsset struct {
	ObjectKey string
	MimeType  string
	FileSize  int64
}
