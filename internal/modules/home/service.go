package home

import (
	"context"
	"net/http"
	"time"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
)

// ServiceInterface defines the business logic contract for the home module.
type ServiceInterface interface {
	Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error)
	PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error)
	BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error)
	NewReleases(ctx context.Context, limit int, cursor string, scope string) ([]TrackCardResponse, bool, string, error)
}

// Service implements ServiceInterface.
type Service struct {
	repo       RepositoryInterface
	windowDays int
}

// NewService creates a new home service.
func NewService(repo RepositoryInterface, windowDays int) *Service {
	return &Service{repo: repo, windowDays: windowDays}
}

var _ ServiceInterface = (*Service)(nil)

func (s *Service) Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error) {
	cards, err := s.repo.Discoverable(ctx, limit, offset)
	if err != nil {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not list tracks", nil)
	}
	return cards, nil
}

func (s *Service) PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error) {
	cards, err := s.repo.PlayableBy(ctx, userID, limit, offset)
	if err != nil {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not list tracks", nil)
	}
	return cards, nil
}

func (s *Service) BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error) {
	if len(ids) == 0 {
		return []LookupResult{}, nil
	}
	if len(ids) > MaxIDs {
		return nil, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "too many track IDs (max 50)", nil)
	}
	return s.repo.BatchLookup(ctx, ids)
}

func (s *Service) NewReleases(ctx context.Context, limit int, cursor string, scope string) ([]TrackCardResponse, bool, string, error) {
	// Parse cursor if provided.
	var cursorPubAt *time.Time
	var cursorID string
	if cursor != "" {
		pubAt, id, err := DecodeCursor(cursor)
		if err != nil {
			return nil, false, "", apperrors.New(http.StatusBadRequest, apperrors.CodeInvalidCursor, "invalid or tampered cursor", nil)
		}
		cursorPubAt = &pubAt
		cursorID = id
	}

	// Determine window: home scope uses config window; view-all has none.
	var windowDaysPtr *int
	if scope == "home" {
		w := s.windowDays
		if w > 0 {
			windowDaysPtr = &w
		}
	}

	// Clamp limit.
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	cards, hasMore, err := s.repo.NewReleases(ctx, limit, cursorPubAt, cursorID, windowDaysPtr)
	if err != nil {
		return nil, false, "", apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not list new releases", nil)
	}

	// Repository already trimmed to limit and set hasMore.
	// Build next_cursor from the last returned card.
	nextCursor := ""
	if hasMore && len(cards) > 0 && cards[len(cards)-1].PublishedAt != nil {
		nextCursor = EncodeCursor(*cards[len(cards)-1].PublishedAt, cards[len(cards)-1].ID)
	}

	responses := make([]TrackCardResponse, 0, len(cards))
	for _, c := range cards {
		responses = append(responses, toCardResponse(&c))
	}

	return responses, hasMore, nextCursor, nil
}
