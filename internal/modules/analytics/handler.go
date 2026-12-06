package analytics

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/mmk31585/music-backend/internal/platform/web"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// GetOverview godoc
// @Summary Get platform analytics overview
// @Description Returns platform-wide stats: total tracks, users, albums, plays, active users, storage.
// @Tags analytics
// @Produce json
// @Success 200 {object} OverviewResponse
// @Failure 500 {object} map[string]interface{}
// @Router /admin/analytics/overview [get]
func (h *Handler) GetOverview(c *gin.Context) {
	ov, err := h.service.GetOverview(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch analytics overview"})
		return
	}

	c.JSON(http.StatusOK, ov.ToOverviewResponse())
}

// batchEvent is used to detect a batch submission: { "events": [...] }.
type batchEvent struct {
	Events []json.RawMessage `json:"events"`
}

// TrackEvent godoc
// @Summary Track analytics event(s)
// @Description Records a single analytics event, or a batch of home-page
// analytics events when the body is { "events": [...] }. Home events use the
// allowlisted names (home_viewed, home_section_viewed, track_clicked,
// section_view_all_clicked, featured_track_clicked, history_track_clicked)
// and allowlisted properties (section, position, track_id, kind, surface);
// anything else is dropped. Anonymous and authenticated (optional auth) users
// are both accepted.
// @Tags analytics
// @Accept json
// @Produce json
// @Param request body object true "Single event or { events: [...] } batch"
// @Success 200 {object} HomeAnalyticsBatchResponse
// @Success 201 {object} TrackEventResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 413 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /analytics/events [post]
func (h *Handler) TrackEvent(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	// Restore the body so legacy single-event binding below can re-read it.
	c.Request.Body = io.NopCloser(bytes.NewReader(body))

	// Detect a batch submission: { "events": [...] }
	var batch batchEvent
	if json.Unmarshal(body, &batch) == nil && len(batch.Events) > 0 {
		h.trackEventsBatch(c, batch.Events)
		return
	}

	// Legacy single-event submission (play/pause/skip/... from the event
	// handler). Kept for backward compatibility.
	var req TrackEventRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	userID := web.GetOptionalUserUUID(c)

	err = h.service.TrackEvent(c.Request.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidEventType):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid event type"})
		case errors.Is(err, ErrInvalidTrackID):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid track id"})
		case errors.Is(err, ErrInvalidArtistID):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid artist id"})
		case errors.Is(err, ErrInvalidAlbumID):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid album id"})
		case errors.Is(err, ErrInvalidPlaylistID):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid playlist id"})
		case errors.Is(err, ErrSearchQueryRequired):
			c.JSON(http.StatusBadRequest, gin.H{"error": "search query is required"})
		case errors.Is(err, ErrTrackIDRequired):
			c.JSON(http.StatusBadRequest, gin.H{"error": "track id is required for this event"})
		case errors.Is(err, ErrTrackNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "track not found"})
		case errors.Is(err, ErrArtistNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "artist not found"})
		case errors.Is(err, ErrAlbumNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "album not found"})
		case errors.Is(err, ErrPlaylistNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "playlist not found"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record analytics event"})
		}
		return
	}

	c.JSON(http.StatusCreated, TrackEventResponse{
		Message: "analytics event recorded",
	})
}

// trackEventsBatch processes a batch of home-page analytics events.
func (h *Handler) trackEventsBatch(c *gin.Context, rawEvents []json.RawMessage) {
	if len(rawEvents) > MaxHomeEventsBatch {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "batch too large",
			"max":   MaxHomeEventsBatch,
		})
		return
	}

	events := make([]HomeAnalyticsEvent, 0, len(rawEvents))
	for _, raw := range rawEvents {
		var e HomeAnalyticsEvent
		if err := json.Unmarshal(raw, &e); err != nil {
			// Malformed individual event: skip it.
			continue
		}
		events = append(events, e)
	}

	userID := web.GetOptionalUserUUID(c)
	accepted, rejected := h.service.TrackHomeEvents(c.Request.Context(), userID, events)

	c.JSON(http.StatusOK, HomeAnalyticsBatchResponse{
		Accepted: accepted,
		Rejected: rejected,
	})
}
