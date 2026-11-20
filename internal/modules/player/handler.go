package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{
		service: service,
	}
}

type PlaybackResponse struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
}

type ErrorResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// GetPlaybackTrack godoc
//
//	@Summary		Get public track playback information
//	@Description	Returns public playback metadata for a track
//	@Tags			Player
//	@Produce		json
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	{object}	PlaybackResponse
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		403	{object}	ErrorResponse	"Track is private"
//	@Failure		404	{object}	ErrorResponse	"Track not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/player/tracks/{id} [get]
func (h *Handler) GetPlaybackTrack(c *gin.Context) {
	track, err := h.service.GetPlaybackTrack(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    h.service.BuildPlaybackResponse(track),
	})
}

// GetAdminPlaybackTrack godoc
//
//	@Summary		Get admin playback track
//	@Description	Returns playback metadata including private tracks
//	@Tags			Player Admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	{object}	PlaybackResponse
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		404	{object}	ErrorResponse	"Track not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/admin/player/tracks/{id} [get]
func (h *Handler) GetAdminPlaybackTrack(c *gin.Context) {
	track, err := h.service.GetAdminPlaybackTrack(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    h.service.BuildAdminPlaybackResponse(track),
	})
}

// StreamTrack godoc
//
//	@Summary		Stream track audio
//	@Description	Serves the audio file directly instead of redirecting to a storage URL.
//	@Tags			Player
//	@Produce		plain
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	"Audio file content"
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		403	{object}	ErrorResponse	"Track is private"
//	@Failure		404	{object}	ErrorResponse	"Track or audio not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/player/tracks/{id}/stream [get]
func (h *Handler) StreamTrack(c *gin.Context) {
	log.Println("StreamTrack handler hit, id:", c.Param("id"))

	track, err := h.service.GetPlaybackTrack(c.Request.Context(), c.Param("id"))
	if err != nil {
		log.Println("GetPlaybackTrack error:", err)
		h.handleError(c, err)
		return
	}

	log.Println("StreamTrack track audio_url:", track.AudioURL)

	stream, contentType, err := h.service.GetAudioContent(c.Request.Context(), track.AudioURL)
	if err != nil {
		log.Println("GetAudioContent error:", err)
		h.handleError(c, err)
		return
	}
	defer stream.Close()

	c.Header("Content-Type", contentType)
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "public, max-age=3600, immutable")
	c.Header("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, Content-Length")
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")

	// Read the full stream into memory to support Range requests.
	// For large files this uses memory; a production implementation should
	// use storage-level range reads (e.g. S3 GetObject Range header).
	data, err := io.ReadAll(stream)
	if err != nil {
		log.Println("read stream error:", err)
		h.handleError(c, err)
		return
	}

	size := int64(len(data))

	rangeHeader := c.GetHeader("Range")
	if rangeHeader == "" {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write(data)
		return
	}

	// Parse "bytes=start-end" or "bytes=start-"
	if !strings.HasPrefix(rangeHeader, "bytes=") {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
		return
	}

	ranges := strings.TrimPrefix(rangeHeader, "bytes=")
	parts := strings.Split(ranges, "-")
	if len(parts) != 2 {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
		return
	}

	startStr := strings.TrimSpace(parts[0])
	endStr := strings.TrimSpace(parts[1])

	var start, end int64
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n < 0 {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
			return
		}
		start = size - n
		if start < 0 {
			start = 0
		}
		end = size - 1
	} else {
		start, err = strconv.ParseInt(startStr, 10, 64)
		if err != nil || start < 0 || start >= size {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
			return
		}
		if endStr == "" {
			end = size - 1
		} else {
			end, err = strconv.ParseInt(endStr, 10, 64)
			if err != nil || end < start {
				c.Status(http.StatusRequestedRangeNotSatisfiable)
				c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
				return
			}
			if end >= size {
				end = size - 1
			}
		}
	}

	contentLength := end - start + 1
	c.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	c.Header("Content-Length", strconv.FormatInt(contentLength, 10))
	c.Status(http.StatusPartialContent)
	_, _ = c.Writer.Write(data[start : end+1])
}

// StreamAdminTrack godoc
//
//	@Summary		Stream admin track audio
//	@Description	Serves the audio file directly including private tracks.
//	@Tags			Player Admin
//	@Produce		plain
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	"Audio file content"
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		404	{object}	ErrorResponse	"Track or audio not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/admin/player/tracks/{id}/stream [get]
func (h *Handler) StreamAdminTrack(c *gin.Context) {
	track, err := h.service.GetAdminPlaybackTrack(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}

	stream, contentType, err := h.service.GetAudioContent(c.Request.Context(), track.AudioURL)
	if err != nil {
		log.Println("GetAudioContent error:", err)
		h.handleError(c, err)
		return
	}
	defer stream.Close()

	c.Header("Content-Type", contentType)
	c.Header("Accept-Ranges", "bytes")
	c.Header("Cache-Control", "public, max-age=3600, immutable")
	c.Header("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, Content-Length")
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")

	data, err := io.ReadAll(stream)
	if err != nil {
		log.Println("read stream error:", err)
		h.handleError(c, err)
		return
	}

	size := int64(len(data))

	rangeHeader := c.GetHeader("Range")
	if rangeHeader == "" {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write(data)
		return
	}

	if !strings.HasPrefix(rangeHeader, "bytes=") {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
		return
	}

	ranges := strings.TrimPrefix(rangeHeader, "bytes=")
	parts := strings.Split(ranges, "-")
	if len(parts) != 2 {
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
		return
	}

	startStr := strings.TrimSpace(parts[0])
	endStr := strings.TrimSpace(parts[1])

	var start, end int64
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n < 0 {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
			return
		}
		start = size - n
		if start < 0 {
			start = 0
		}
		end = size - 1
	} else {
		start, err = strconv.ParseInt(startStr, 10, 64)
		if err != nil || start < 0 || start >= size {
			c.Status(http.StatusRequestedRangeNotSatisfiable)
			c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
			return
		}
		if endStr == "" {
			end = size - 1
		} else {
			end, err = strconv.ParseInt(endStr, 10, 64)
			if err != nil || end < start {
				c.Status(http.StatusRequestedRangeNotSatisfiable)
				c.Header("Content-Range", fmt.Sprintf("bytes */%d", size))
				return
			}
			if end >= size {
				end = size - 1
			}
		}
	}

	contentLength := end - start + 1
	c.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	c.Header("Content-Length", strconv.FormatInt(contentLength, 10))
	c.Status(http.StatusPartialContent)
	_, _ = c.Writer.Write(data[start : end+1])
}

// StreamCoverTrack godoc
//
//	@Summary		Stream track cover image
//	@Description	Proxies the track cover image from storage so it is served
//	@Description	through the backend instead of a direct private-bucket URL.
//	@Tags			Player
//	@Produce		image/jpeg, image/png, image/webp
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	{file}	bytes	"Cover image content"
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		404	{object}	ErrorResponse	"Track or cover not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/player/tracks/{id}/cover [get]
func (h *Handler) StreamCoverTrack(c *gin.Context) {
	track, err := h.service.GetPlaybackTrack(c.Request.Context(), c.Param("id"))
	if err != nil {
		log.Println("StreamCoverTrack GetPlaybackTrack error:", err)
		h.handleError(c, err)
		return
	}

	if track.CoverURL == nil || *track.CoverURL == "" {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "track has no cover image",
		})
		return
	}

	stream, contentType, err := h.service.GetCoverContent(c.Request.Context(), *track.CoverURL)
	if err != nil {
		log.Println("GetCoverContent error:", err)
		h.handleError(c, err)
		return
	}
	defer stream.Close()

	c.Header("Content-Type", contentType)
	c.Header("Cache-Control", "public, max-age=3600, immutable")
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	io.Copy(c.Writer, stream)
}

func (h *Handler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidTrackID):
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid track id",
		})

	case errors.Is(err, ErrTrackNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "track not found",
		})

	case errors.Is(err, ErrAudioNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "track audio not found",
		})

	case errors.Is(err, ErrPrivateTrack):
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "track is private",
		})

	case errors.Is(err, ErrInvalidMediaURL):
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid media url",
		})

	case errors.Is(err, context.Canceled):
		c.JSON(499, gin.H{
			"success": false,
			"message": "request cancelled",
		})

	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{
			"success": false,
			"message": "request timeout",
		})

	default:
		log.Println("player handler unexpected error:", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "internal server error",
		})
	}
}
