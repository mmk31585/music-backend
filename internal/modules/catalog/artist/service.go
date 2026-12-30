package artist

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mmk31585/music-backend/internal/modules/catalog/common"
	"github.com/redis/go-redis/v9"
)

const overviewCacheTTL = 5 * time.Minute

type Service struct {
	repo *Repository
	rdb  *redis.Client
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// SetRedis enables L2 caching for aggregated artist overview payloads.
func (s *Service) SetRedis(rdb *redis.Client) {
	s.rdb = rdb
}

func overviewCacheKey(id string) string {
	return "artist:overview:" + id
}

func (s *Service) invalidateOverview(ctx context.Context, id string) {
	if s.rdb == nil || id == "" {
		return
	}
	_ = s.rdb.Del(ctx, overviewCacheKey(id)).Err()
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (*Artist, error) {
	return s.repo.Create(ctx, req)
}

func (s *Service) GetByID(ctx context.Context, id string) (*Artist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, uid)
}

func (s *Service) List(ctx context.Context, limit, offset int) ([]Artist, error) {
	return s.repo.List(ctx, limit, offset)
}

func (s *Service) Update(ctx context.Context, id string, req UpdateRequest) (*Artist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}
	item, err := s.repo.Update(ctx, uid, req)
	if err == nil {
		s.invalidateOverview(ctx, uid.String())
	}
	return item, err
}

func (s *Service) Delete(ctx context.Context, id string) error {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return err
	}
	err = s.repo.Delete(ctx, uid)
	if err == nil {
		s.invalidateOverview(ctx, uid.String())
	}
	return err
}

func (s *Service) Search(ctx context.Context, q string, limit, offset int) ([]Artist, error) {
	return s.repo.Search(ctx, q, limit, offset)
}

func (s *Service) GetOverview(ctx context.Context, id string) (*Overview, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	key := overviewCacheKey(uid.String())
	if s.rdb != nil {
		if raw, cacheErr := s.rdb.Get(ctx, key).Bytes(); cacheErr == nil && len(raw) > 0 {
			var cached Overview
			if json.Unmarshal(raw, &cached) == nil && cached.Artist != nil {
				return &cached, nil
			}
		}
	}

	overview, err := s.repo.GetOverview(ctx, uid)
	if err != nil {
		return nil, err
	}

	if s.rdb != nil && overview != nil {
		if encoded, mErr := json.Marshal(overview); mErr == nil {
			_ = s.rdb.Set(ctx, key, encoded, overviewCacheTTL).Err()
		}
	}

	return overview, nil
}

func (s *Service) ListTracks(ctx context.Context, id string, limit, offset int) ([]ArtistTrack, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListTracks(ctx, uid, limit, offset)
}

func (s *Service) ListAlbums(ctx context.Context, id string, limit, offset int) ([]ArtistAlbum, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListAlbumsByType(ctx, uid, []string{"album", "ep", "compilation", "live"}, limit, offset)
}

func (s *Service) ListSingles(ctx context.Context, id string, limit, offset int) ([]ArtistAlbum, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListAlbumsByType(ctx, uid, []string{"single"}, limit, offset)
}

func (s *Service) ListAppearsOn(ctx context.Context, id string, limit, offset int) ([]ArtistTrack, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListAppearsOn(ctx, uid, limit, offset)
}

func (s *Service) ListTopTracks(ctx context.Context, id string, limit, offset int) ([]ArtistTrack, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListTopTracks(ctx, uid, limit, offset)
}

func (s *Service) ListRelated(ctx context.Context, id string, limit, offset int) ([]RelatedArtist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	return s.repo.ListRelated(ctx, uid, limit, offset)
}

func (s *Service) ReplaceRelated(ctx context.Context, id string, related []RelatedArtistRequest) ([]RelatedArtist, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	items, err := s.repo.ReplaceRelated(ctx, uid, related)
	if err == nil {
		s.invalidateOverview(ctx, uid.String())
	}
	return items, err
}

func (s *Service) ReplaceTopTracks(ctx context.Context, id string, tracks []ArtistTopTrackRequest) ([]ArtistTrack, error) {
	uid, err := common.ParseUUID(id)
	if err != nil {
		return nil, err
	}

	items, err := s.repo.ReplaceTopTracks(ctx, uid, tracks)
	if err == nil {
		s.invalidateOverview(ctx, uid.String())
	}
	return items, err
}
