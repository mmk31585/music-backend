package notification

import (
	"context"
	"fmt"

	"github.com/mmk31585/music-backend/internal/platform/events"
)

type EventHandler struct {
	service *Service
}

func NewEventHandler(service *Service) *EventHandler {
	return &EventHandler{service: service}
}

func (h *EventHandler) OnUserRegistered(ctx context.Context, event events.Event) error {
	e, ok := event.(events.UserRegisteredEvent)
	if !ok {
		return nil
	}

	_, err := h.service.repo.Create(ctx, CreateNotificationInput{
		UserID: e.UserID.String(),
		Type:   "welcome",
		Title:  "به میوز خوش آمدید",
		Body:   fmt.Sprintf("سلام %s! حساب کاربری شما با موفقیت ساخته شد.", e.Name),
		Payload: map[string]any{
			"userId": e.UserID.String(),
			"email":  e.Email,
			"phone":  e.Phone,
			"name":   e.Name,
		},
	})

	return err
}

func (h *EventHandler) OnSubscriptionPurchased(ctx context.Context, event events.Event) error {
	e, ok := event.(events.SubscriptionPurchasedEvent)
	if !ok {
		return nil
	}

	entityType := "subscription"
	entityID := e.SubscriptionID.String()

	_, err := h.service.repo.Create(ctx, CreateNotificationInput{
		UserID:     e.UserID.String(),
		Type:       "subscription_purchased",
		Title:      "اشتراک فعال شد",
		Body:       fmt.Sprintf("اشتراک %s شما با موفقیت فعال شد.", e.Plan),
		EntityType: &entityType,
		EntityID:   &entityID,
		Payload: map[string]any{
			"subscriptionId": e.SubscriptionID.String(),
			"plan":           e.Plan,
			"amount":         e.Amount,
			"currency":       e.Currency,
		},
	})

	return err
}

func (h *EventHandler) OnPlaylistCreated(_ context.Context, _ events.Event) error {
	// Creating one's own playlist is a user-initiated action and should not spam notifications.
	return nil
}

func (h *EventHandler) OnUploadPublished(ctx context.Context, event events.Event) error {
	e, ok := event.(events.UploadPublishedEvent)
	if !ok || e.TrackID.String() == "" {
		return nil
	}
	return h.service.repo.NotifyArtistFollowersForTrack(ctx, e.TrackID.String(), e.Title)
}
