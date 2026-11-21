package media

import (
	"context"
	"io"

	"github.com/google/uuid"
)

// Service wraps the repository to provide public media access without auth.
type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) GetCoverByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	return s.repo.GetCoverByTrackID(ctx, trackID)
}

func (s *Service) GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	return s.repo.GetAudioByTrackID(ctx, trackID)
}

func (s *Service) GetMediaObject(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	return s.repo.GetMediaObject(ctx, objectKey)
}
