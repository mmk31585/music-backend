package player

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/mmk31585/music-backend/internal/platform/streaming"
)

// Handler handles player-related HTTP requests.
type Handler struct {
	service *Service
	limiter *streaming.Limiter
}

func NewHandler(service *Service, limiter *streaming.Limiter) *Handler {
	return &Handler{
		service: service,
		limiter: limiter,
	}
}

// GetPlaybackTrack godoc
//
//	@Summary		Get public track playback information
//	@Description	Returns public playback metadata for a track
//	@Tags			Player
//	@Produce		json
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	{object}	PlaybackTrackResponse
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		403	{object}	ErrorResponse	"Track is private"
//	@Failure		404	{object}	ErrorResponse	"Track not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/player/tracks/{id} [get]
func (h *Handler) GetPlaybackTrack(c *gin.Context) {
	userID := auth.UserIDFromContext(c)
	track, err := h.service.GetPlaybackTrack(c.Request.Context(), c.Param("id"), userID)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			response.Error(c, appErr)
		} else {
			response.Error(c, err)
		}
		return
	}

	response.Success(c, http.StatusOK, "track", h.service.BuildPlaybackResponse(c.Request.Context(), track))
}

// GetAdminPlaybackTrack godoc
//
//	@Summary		Get admin playback track
//	@Description	Returns playback metadata including private tracks
//	@Tags			Player Admin
//	@Produce		json
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	{object}	PlaybackTrackResponse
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

	response.Success(c, http.StatusOK, "track", h.service.BuildAdminPlaybackResponse(c.Request.Context(), track))
}

// StreamTrack godoc
//
//	@Summary		Stream track audio
//	@Description	Serves the audio file directly or redirects to a presigned URL depending on STREAM_MODE.
//	@Tags			Player
//	@Produce		plain
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	"Audio file content"
//	@Success		302	"Redirect to presigned storage URL"
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		403	{object}	ErrorResponse	"Track is private"
//	@Failure		404	{object}	ErrorResponse	"Track or audio not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/player/tracks/{id}/stream [get]
func (h *Handler) StreamTrack(c *gin.Context) {
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	trackID := c.Param("id")
	userID := auth.UserIDFromContext(c)

	log := zap.L().With(
		zap.String("step", "stream_track"),
		zap.String("track_id", trackID),
		zap.String("path", c.Request.URL.Path),
		zap.String("method", c.Request.Method),
		zap.String("range", c.Request.Header.Get("Range")),
		zap.String("user_id", userID),
	)

	log.Debug("stream track request received")

	track, err := h.service.GetPlaybackTrack(c.Request.Context(), trackID, userID)
	if err != nil {
		log.Debug("stream track: get playback track failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream track: playback track resolved", zap.String("audio_url", track.AudioURL))

	if h.service.StreamMode() == "redirect" {
		log.Debug("stream track: redirecting to presigned URL")
		h.redirectStream(c, track)
		return
	}

	key, err := h.service.ResolveAudioStorageKey(track.AudioURL)
	if err != nil {
		log.Debug("stream track: resolve storage key failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream track: storage key resolved", zap.String("key", key))

	info, err := h.service.Storage().Stat(c.Request.Context(), key)
	if err != nil {
		log.Debug("stream track: stat object failed", zap.Error(err))
		if errors.Is(err, platformstorage.ErrNotFound) {
			response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track audio not found", err))
		} else {
			response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "audio storage temporarily unavailable", err))
		}
		return
	}

	log.Debug("stream track: object stat resolved", zap.String("key", key), zap.Int64("size", info.Size), zap.String("mime", info.ContentType))

	log.Debug("stream track: calling streaming.Serve")
	streaming.Serve(c.Writer, c.Request, streaming.Source{
		Storage: h.service.Storage(),
		Key:     key,
		Info:    info,
	}, streaming.ServeOpts{
		Limiter: h.limiter,
	})

	log.Debug("stream track: streaming.Serve returned")
}

// StreamAdminTrack godoc
//
//	@Summary		Stream admin track audio
//	@Description	Serves the audio file directly or redirects to a presigned URL depending on STREAM_MODE.
//	@Tags			Player Admin
//	@Produce		plain
//	@Security		BearerAuth
//	@Param			id	path		string	true	"Track ID"
//	@Success		200	"Audio file content"
//	@Success		302	"Redirect to presigned storage URL"
//	@Failure		400	{object}	ErrorResponse	"Invalid Track ID"
//	@Failure		404	{object}	ErrorResponse	"Track or audio not found"
//	@Failure		500	{object}	ErrorResponse	"Internal server error"
//	@Router			/admin/player/tracks/{id}/stream [get]
func (h *Handler) StreamAdminTrack(c *gin.Context) {
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	trackID := c.Param("id")
	log := zap.L().With(
		zap.String("step", "stream_admin_track"),
		zap.String("track_id", trackID),
		zap.String("path", c.Request.URL.Path),
		zap.String("method", c.Request.Method),
		zap.String("range", c.Request.Header.Get("Range")),
	)

	log.Debug("stream admin track request received")

	track, err := h.service.GetAdminPlaybackTrack(c.Request.Context(), trackID)
	if err != nil {
		log.Debug("stream admin track: get playback track failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream admin track: playback track resolved", zap.String("audio_url", track.AudioURL))

	if h.service.StreamMode() == "redirect" {
		log.Debug("stream admin track: redirecting to presigned URL")
		h.redirectStream(c, track)
		return
	}

	key, err := h.service.ResolveAudioStorageKey(track.AudioURL)
	if err != nil {
		log.Debug("stream admin track: resolve storage key failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream admin track: storage key resolved", zap.String("key", key))

	info, err := h.service.Storage().Stat(c.Request.Context(), key)
	if err != nil {
		log.Debug("stream admin track: stat object failed", zap.Error(err))
		if errors.Is(err, platformstorage.ErrNotFound) {
			response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track audio not found", err))
		} else {
			response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "audio storage temporarily unavailable", err))
		}
		return
	}

	log.Debug("stream admin track: object stat resolved", zap.String("key", key), zap.Int64("size", info.Size), zap.String("mime", info.ContentType))

	log.Debug("stream admin track: calling streaming.Serve")
	streaming.Serve(c.Writer, c.Request, streaming.Source{
		Storage: h.service.Storage(),
		Key:     key,
		Info:    info,
	}, streaming.ServeOpts{
		Limiter: h.limiter,
	})

	log.Debug("stream admin track: streaming.Serve returned")
}

// redirectStream replies with a 302 redirect to a presigned storage URL and records
// a play event so play counting does not depend on byte proxying.
func (h *Handler) redirectStream(c *gin.Context, track *PlaybackTrack) {
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	url, err := h.service.PresignStreamTrack(c.Request.Context(), track.AudioURL)
	if err != nil {
		response.Error(c, err)
		return
	}

	// Record play event off the critical path so the 302 redirect returns immediately.
	// Redirect mode does not proxy bytes, so play counting happens here.
	userID := getUserIDFromContext(c)
	if userID != nil {
		h.service.DispatchPlayStarted(userID.String(), track, 0, false, "redirect")
	}

	// Never cache /stream redirects publicly so private access checks and play counting run.
	c.Header("Cache-Control", "private, no-store")
	c.Header("Access-Control-Expose-Headers", "Content-Range, Accept-Ranges, Content-Length")
	c.Redirect(http.StatusFound, url)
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
	c.Header("Cross-Origin-Resource-Policy", "cross-origin")
	trackID := c.Param("id")
	log := zap.L().With(
		zap.String("step", "stream_cover_track"),
		zap.String("track_id", trackID),
		zap.String("path", c.Request.URL.Path),
		zap.String("method", c.Request.Method),
	)

	log.Debug("stream cover track request received")

	userID := auth.UserIDFromContext(c)
	track, err := h.service.GetPlaybackTrack(c.Request.Context(), trackID, userID)
	if err != nil {
		log.Debug("stream cover track: get playback track failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream cover track: playback track resolved",
		zap.String("cover_url", derefString(track.CoverURL)),
		zap.String("cover_key", derefString(track.CoverKey)),
	)

	coverSource := derefString(track.CoverKey)
	if coverSource == "" {
		coverSource = derefString(track.CoverURL)
	}
	if coverSource == "" {
		log.Debug("stream cover track: no cover URL or key")
		response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track has no cover image", nil))
		return
	}

	// If cover is a non-presigned external URL (not a known storage object key),
	// redirect directly so external album art renders without a 404.
	if (strings.HasPrefix(coverSource, "https://") || strings.HasPrefix(coverSource, "http://")) &&
		!platformstorage.IsPresignedURL(coverSource) &&
		platformstorage.ExtractCoverObjectKey(coverSource) == "" {
		if track.IsPublic {
			c.Header("Cache-Control", "public, max-age=86400")
		} else {
			c.Header("Cache-Control", "private, max-age=3600")
		}
		c.Redirect(http.StatusFound, coverSource)
		return
	}

	key, err := h.service.ResolveAudioStorageKey(coverSource)
	if err != nil {
		log.Debug("stream cover track: resolve storage key failed", zap.Error(err))
		response.Error(c, err)
		return
	}

	log.Debug("stream cover track: storage key resolved", zap.String("key", key))

	// In redirect mode (production S3), redirect directly to the presigned/public
	// storage URL instead of issuing Stat + multiple GetObjectRange calls through Go.
	if h.service.StreamMode() == "redirect" {
		if coverURL, urlErr := h.service.Storage().GetURL(c.Request.Context(), key); urlErr == nil && coverURL != "" {
			// Keep redirect TTL well below the default 900s S3 presign TTL.
			if track.IsPublic {
				c.Header("Cache-Control", "public, max-age=300")
			} else {
				c.Header("Cache-Control", "private, max-age=300")
			}
			c.Redirect(http.StatusFound, coverURL)
			return
		}
	}

	info, err := h.service.Storage().Stat(c.Request.Context(), key)
	if err != nil {
		log.Debug("stream cover track: stat object failed", zap.Error(err))
		response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track cover not found", err))
		return
	}

	log.Debug("stream cover track: object stat resolved", zap.String("key", key), zap.Int64("size", info.Size), zap.String("mime", info.ContentType))

	// Private tracks must never be marked public in shared caches/CDNs.
	cacheControl := "private, max-age=3600"
	if track.IsPublic {
		if streaming.IsVersionedFilename(filepath.Base(key)) {
			cacheControl = "public, max-age=31536000, immutable"
		} else {
			cacheControl = "public, max-age=86400"
		}
	}

	log.Debug("stream cover track: calling streaming.Serve")
	streaming.Serve(c.Writer, c.Request, streaming.Source{
		Storage: h.service.Storage(),
		Key:     key,
		Info:    info,
	}, streaming.ServeOpts{
		CacheControl: cacheControl,
		Limiter:      h.limiter,
	})

	log.Debug("stream cover track: streaming.Serve returned")
}

// getUserIDFromContext extracts the authenticated user ID from the Gin context.
// It checks common context keys set by auth middleware.
func getUserIDFromContext(c *gin.Context) *uuid.UUID {
	keys := []string{"auth_user_id", "user_id", "userID", "userId", "sub"}

	for _, key := range keys {
		raw, exists := c.Get(key)
		if !exists || raw == nil {
			continue
		}

		switch v := raw.(type) {
		case uuid.UUID:
			return &v
		case *uuid.UUID:
			return v
		case string:
			if v == "" {
				continue
			}
			parsed, err := uuid.Parse(v)
			if err == nil {
				return &parsed
			}
		}
	}

	return nil
}

// derefString returns the string value of a *string, or empty string if nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
