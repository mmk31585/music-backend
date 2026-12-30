package analytics

import (
	"context"
	"errors"
	"math/rand"
	"strings"

	"github.com/google/uuid"
)

var (
	ErrInvalidEventType    = errors.New("invalid event type")
	ErrInvalidTrackID      = errors.New("invalid track id")
	ErrInvalidArtistID     = errors.New("invalid artist id")
	ErrInvalidAlbumID      = errors.New("invalid album id")
	ErrInvalidPlaylistID   = errors.New("invalid playlist id")
	ErrSearchQueryRequired = errors.New("search query is required")
	ErrTrackIDRequired     = errors.New("track id is required for this event")
)

type Service struct {
	repo       *Repository
	enabled    bool
	sampleRate float64
}

func NewService(repo *Repository, enabled bool, sampleRate float64) *Service {
	return &Service{
		repo:       repo,
		enabled:    enabled,
		sampleRate: sampleRate,
	}
}

func (s *Service) TrackEvent(
	ctx context.Context,
	userID *uuid.UUID,
	req TrackEventRequest,
) error {
	eventType, err := parseEventType(req.EventType)
	if err != nil {
		return err
	}

	params := CreateEventParams{
		UserID:    userID,
		EventType: eventType,
		Metadata:  req.Metadata,
	}

	if req.TrackID != "" {
		id, err := uuid.Parse(req.TrackID)
		if err != nil {
			return ErrInvalidTrackID
		}
		params.TrackID = &id
	}

	if req.ArtistID != "" {
		id, err := uuid.Parse(req.ArtistID)
		if err != nil {
			return ErrInvalidArtistID
		}
		params.ArtistID = &id
	}

	if req.AlbumID != "" {
		id, err := uuid.Parse(req.AlbumID)
		if err != nil {
			return ErrInvalidAlbumID
		}
		params.AlbumID = &id
	}

	if req.PlaylistID != "" {
		id, err := uuid.Parse(req.PlaylistID)
		if err != nil {
			return ErrInvalidPlaylistID
		}
		params.PlaylistID = &id
	}

	if trimmed := strings.TrimSpace(req.Query); trimmed != "" {
		params.Query = &trimmed
	}

	switch eventType {
	case EventSearch:
		if params.Query == nil {
			return ErrSearchQueryRequired
		}

	case EventPlay, EventPause, EventSkip, EventCompletion:
		if params.TrackID == nil {
			return ErrTrackIDRequired
		}
	}

	return s.repo.CreateEvent(ctx, params)
}

// TrackHomeEvents records a batch of home-page analytics events. Only
// allowlisted event names are stored; anything else is rejected. Events are
// subject to sampling (sampleRate): a fraction are accepted but not
// persisted. Returns the number of events accepted (persisted) and rejected
// (invalid event names or DB failures).
func (s *Service) TrackHomeEvents(
	ctx context.Context,
	userID *uuid.UUID,
	events []HomeAnalyticsEvent,
) (accepted int, rejected int) {
	if !s.enabled {
		return 0, 0
	}

	params := make([]HomeEventParams, 0, len(events))

	for _, e := range events {
		if !AllowedHomeEventNames[e.EventName] {
			rejected++
			continue
		}

		// Sampling: drop a fraction of accepted events without persisting.
		if rand.Float64() > s.sampleRate {
			continue
		}

		var anonID *uuid.UUID
		if e.AnonymousID != "" {
			if parsed, err := uuid.Parse(e.AnonymousID); err == nil {
				anonID = &parsed
			}
		}

		metadata := map[string]any{}
		if e.Section != "" {
			metadata["section"] = e.Section
		}
		if e.Position != nil {
			metadata["position"] = *e.Position
		}
		if e.TrackID != "" {
			metadata["track_id"] = e.TrackID
		}
		if e.Kind != "" {
			metadata["kind"] = e.Kind
		}
		if e.Surface != "" {
			metadata["surface"] = e.Surface
		}

		params = append(params, HomeEventParams{
			UserID:      userID,
			AnonymousID: anonID,
			EventType:   e.EventName,
			Metadata:    metadata,
		})
	}

	if err := s.repo.CreateHomeEvents(ctx, params); err != nil {
		// On a DB error nothing was persisted.
		rejected += len(params)
		return accepted, rejected
	}

	accepted = len(params)
	return accepted, rejected
}

func (s *Service) GetOverview(ctx context.Context) (Overview, error) {
	return s.repo.GetOverview(ctx)
}

func parseEventType(value string) (EventType, error) {
	switch EventType(strings.TrimSpace(strings.ToLower(value))) {
	case EventPlay:
		return EventPlay, nil
	case EventPause:
		return EventPause, nil
	case EventSkip:
		return EventSkip, nil
	case EventCompletion:
		return EventCompletion, nil
	case EventSearch:
		return EventSearch, nil
	case EventPlaylistOpen:
		return EventPlaylistOpen, nil
	default:
		return "", ErrInvalidEventType
	}
}
