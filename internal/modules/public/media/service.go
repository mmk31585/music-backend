package media

import (
	"context"

	"github.com/google/uuid"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

// Service wraps the repository to provide public media access without auth.
type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// Storage returns the underlying storage provider.
func (s *Service) Storage() platformstorage.Storage {
	return s.repo.store
}

func (s *Service) GetCoverByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	return s.repo.GetCoverByTrackID(ctx, trackID)
}

func (s *Service) GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	return s.repo.GetAudioByTrackID(ctx, trackID)
}
