package track

import (
	"context"

	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/modules/catalog/common"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

type Service struct {
	repo    *Repository
	storage platformstorage.Storage
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// SetStorage wires object storage so cover_key values are signed into fresh URLs at read time.
func (s *Service) SetStorage(st platformstorage.Storage) {
	s.storage = st
}

func (s *Service) resolveTrack(ctx context.Context, t *Track) *Track {
	if t == nil {
		return nil
	}
	t.CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, t.CoverKey, t.CoverURL)
	return t
}

func (s *Service) resolveTracks(ctx context.Context, items []Track) []Track {
	for i := range items {
		items[i].CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, items[i].CoverKey, items[i].CoverURL)
	}
	return items
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (*Track, error) {
	t, err := s.repo.Create(ctx, req)
	if err != nil {
		return nil, err
	}
	return s.resolveTrack(ctx, t), nil
}

func (s *Service) GetByID(ctx context.Context, id string) (*Track, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.GetByID(ctx, uid)
	if err != nil {
		return nil, err
	}
	return s.resolveTrack(ctx, t), nil
}

func (s *Service) List(ctx context.Context, limit, offset int, publicOnly bool, opts ...ListOptions) ([]Track, error) {
	var o ListOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	items, err := s.repo.List(ctx, limit, offset, publicOnly, o)
	if err != nil {
		return nil, err
	}
	return s.resolveTracks(ctx, items), nil
}

func (s *Service) ListByAlbum(ctx context.Context, albumID string) ([]Track, error) {
	uid, err := common.ParseUUID(albumID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.List(ctx, 1000, 0, true, ListOptions{AlbumID: &uid})
	if err != nil {
		return nil, err
	}
	return s.resolveTracks(ctx, items), nil
}

func (s *Service) ListByArtist(ctx context.Context, artistID string) ([]Track, error) {
	uid, err := common.ParseUUID(artistID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.List(ctx, 1000, 0, true, ListOptions{ArtistID: &uid})
	if err != nil {
		return nil, err
	}
	return s.resolveTracks(ctx, items), nil
}

func (s *Service) Random(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	items, err := s.repo.Random(ctx, limit)
	if err != nil {
		return nil, err
	}
	return s.resolveTracks(ctx, items), nil
}

func (s *Service) Update(ctx context.Context, id string, req UpdateRequest) (*Track, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.Update(ctx, uid, req)
	if err != nil {
		return nil, err
	}
	return s.resolveTrack(ctx, t), nil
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
