package player

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	apperrors "music/internal/common/errors"
	"music/internal/common/response"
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
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "track", h.service.BuildPlaybackResponse(track))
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
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "track", h.service.BuildAdminPlaybackResponse(track))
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
		response.Error(c, err)
		return
	}

	log.Println("StreamTrack track audio_url:", track.AudioURL)

	stream, contentType, err := h.service.GetAudioContent(c.Request.Context(), track.AudioURL)
	if err != nil {
		log.Println("GetAudioContent error:", err)
		response.Error(c, err)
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
		response.Error(c, err)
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
		response.Error(c, err)
		return
	}

	stream, contentType, err := h.service.GetAudioContent(c.Request.Context(), track.AudioURL)
	if err != nil {
		log.Println("GetAudioContent error:", err)
		response.Error(c, err)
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
		response.Error(c, err)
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
		response.Error(c, err)
		return
	}

	if track.CoverURL == nil || *track.CoverURL == "" {
		response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track has no cover image", nil))
		return
	}

	stream, contentType, err := h.service.GetCoverContent(c.Request.Context(), *track.CoverURL)
	if err != nil {
		log.Println("GetCoverContent error:", err)
		response.Error(c, err)
		return
	}
	defer stream.Close()

	c.Header("Content-Type", contentType)
	c.Header("Cache-Control", "public, max-age=3600, immutable")
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	io.Copy(c.Writer, stream)
}
