package gamification

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/platform/events"
)

type EventHandler struct {
	service *Service
}

func NewEventHandler(service *Service) *EventHandler {
	return &EventHandler{service: service}
}

func (h *EventHandler) OnTrackPlayed(ctx context.Context, event events.Event) error {
	e, ok := event.(events.TrackPlayedEvent)
	if !ok {
		return nil
	}

	// Only qualify listens that completed or reached at least 30 seconds.
	if !e.Completed && e.Duration < 30 {
		return nil
	}

	idempotencyKey := fmt.Sprintf("stream:%s:%s:%s", e.UserID.String(), e.TrackID.String(), e.OccurredAt().Format("2006-01-02T15:04"))
	if e.SessionID != uuid.Nil {
		idempotencyKey = fmt.Sprintf("stream:%s:%s:%s", e.UserID.String(), e.TrackID.String(), e.SessionID.String())
	}

	_, awarded, err := h.service.AddXPWithIdempotency(ctx, e.UserID.String(), XPForStream, "stream", idempotencyKey)
	if err != nil {
		return err
	}
	if !awarded {
		return nil
	}

	// Track streaming challenge progress
	return h.service.IncrementChallengeProgress(ctx, e.UserID.String(), "streams")
}

func (h *EventHandler) OnTrackLiked(ctx context.Context, event events.Event) error {
	e, ok := event.(events.TrackLikedEvent)
	if !ok {
		return nil
	}

	// Reward only the first like per user+track (prevents like/unlike farming).
	idempotencyKey := fmt.Sprintf("like:%s:%s", e.UserID.String(), e.TrackID.String())
	_, awarded, err := h.service.AddXPWithIdempotency(ctx, e.UserID.String(), XPForLike, "like", idempotencyKey)
	if err != nil {
		return err
	}
	if !awarded {
		return nil
	}

	return h.service.IncrementChallengeProgress(ctx, e.UserID.String(), "likes")
}

func (h *EventHandler) OnTrackUploaded(ctx context.Context, event events.Event) error {
	e, ok := event.(events.TrackUploadedEvent)
	if !ok {
		return nil
	}

	_, err := h.service.AddXP(ctx, e.UserID.String(), XPForUpload, "upload")
	if err != nil {
		return err
	}

	return h.service.IncrementChallengeProgress(ctx, e.UserID.String(), "upload")
}

func (h *EventHandler) OnUploadPublished(ctx context.Context, event events.Event) error {
	e, ok := event.(events.UploadPublishedEvent)
	if !ok {
		return nil
	}

	_, err := h.service.AddXP(ctx, e.UserID.String(), XPForUploadPublished, "upload_published")
	if err != nil {
		return err
	}

	return h.service.IncrementChallengeProgress(ctx, e.UserID.String(), "publish")
}

func (h *EventHandler) OnContributionAccepted(ctx context.Context, event events.Event) error {
	e, ok := event.(events.ContributionAcceptedEvent)
	if !ok {
		return nil
	}

	_, err := h.service.AddXP(ctx, e.UserID.String(), XPForContributionAccepted, "contribution_accepted")
	if err != nil {
		return err
	}

	return h.service.IncrementChallengeProgress(ctx, e.UserID.String(), "contribute")
}
