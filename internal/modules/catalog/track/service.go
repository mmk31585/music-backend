package track

import (
	"context"

	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/modules/catalog/common"
)

type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (*Track, error) {
	return s.repo.Create(ctx, req)
}

func (s *Service) GetByID(ctx context.Context, id string) (*Track, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, uid)
}

func (s *Service) List(ctx context.Context, limit, offset int, publicOnly bool, opts ...ListOptions) ([]Track, error) {
	var o ListOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return s.repo.List(ctx, limit, offset, publicOnly, o)
}

func (s *Service) ListByAlbum(ctx context.Context, albumID string) ([]Track, error) {
	uid, err := common.ParseUUID(albumID)
	if err != nil {
		return nil, err
	}
	return s.repo.List(ctx, 1000, 0, true, ListOptions{AlbumID: &uid})
}

func (s *Service) ListByArtist(ctx context.Context, artistID string) ([]Track, error) {
	uid, err := common.ParseUUID(artistID)
	if err != nil {
		return nil, err
	}
	return s.repo.List(ctx, 1000, 0, true, ListOptions{ArtistID: &uid})
}

func (s *Service) Random(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.repo.Random(ctx, limit)
}

func (s *Service) Update(ctx context.Context, id string, req UpdateRequest) (*Track, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	return s.repo.Update(ctx, uid, req)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return err
	}
	return s.repo.Delete(ctx, uid)
}
func (s *Service) ListCredits(ctx context.Context, id string) ([]TrackCredit, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListCredits(ctx, uid)
}

func (s *Service) ReplaceCredits(ctx context.Context, id string, credits []TrackCreditRequest) ([]TrackCredit, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ReplaceCredits(ctx, uid, credits)
}
func (s *Service) ListArtists(ctx context.Context, id string) ([]TrackArtist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListArtists(ctx, uid)
}

func (s *Service) ReplaceArtists(ctx context.Context, id string, artists []TrackArtistRequest) ([]TrackArtist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ReplaceArtists(ctx, uid, artists)
}

func (s *Service) Publish(ctx context.Context, id string) (*Track, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.Publish(ctx, uid)
}

func (s *Service) FindOrCreateGenreIDsByNames(ctx context.Context, names []string) ([]uuid.UUID, error) {
	return s.repo.FindOrCreateGenreIDsByNames(ctx, names)
}
