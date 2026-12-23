package browse

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

// Service orchestrates browse and exploration use cases.
type Service struct {
	repo    RepositoryInterface
	storage platformstorage.Storage
}

// NewService creates a new browse Service.
func NewService(repo RepositoryInterface) *Service {
	return &Service{repo: repo}
}

// SetStorage wires object storage so album cover_key and artist image_key
// are signed into fresh URLs at read time.
func (s *Service) SetStorage(st platformstorage.Storage) {
	s.storage = st
}

func (s *Service) resolveAlbums(ctx context.Context, items []AlbumItem) []AlbumItem {
	for i := range items {
		items[i].CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, items[i].CoverKey, items[i].CoverURL)
	}
	return items
}

func (s *Service) resolveArtists(ctx context.Context, items []ArtistItem) []ArtistItem {
	for i := range items {
		items[i].ImageURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, items[i].ImageKey, items[i].ImageURL)
	}
	return items
}

// GetOverview returns the browse overview payload.
func (s *Service) GetOverview(ctx context.Context) (*OverviewResponse, error) {
	genres, err := s.repo.ListGenres(ctx, nil)
	if err != nil {
		return nil, err
	}

	years, err := s.repo.ListYears(ctx)
	if err != nil {
		return nil, err
	}

	popularAlbums, _, err := s.repo.ListAlbums(ctx, AlbumFilter{
		Sort:   AlbumSortPopular,
		Limit:  OverviewSectionLimit,
		Offset: 0,
	})
	if err != nil {
		return nil, err
	}

	newReleases, _, err := s.repo.ListAlbums(ctx, AlbumFilter{
		Sort:   AlbumSortReleaseDateDesc,
		Limit:  OverviewSectionLimit,
		Offset: 0,
	})
	if err != nil {
		return nil, err
	}

	popularArtists, _, err := s.repo.ListArtists(ctx, ArtistFilter{
		Sort:   ArtistSortPopular,
		Limit:  OverviewSectionLimit,
		Offset: 0,
	})
	if err != nil {
		return nil, err
	}

	return &OverviewResponse{
		Genres:         genres,
		Decades:        buildDecades(years),
		Years:          years,
		PopularAlbums:  s.resolveAlbums(ctx, popularAlbums),
		NewReleases:    s.resolveAlbums(ctx, newReleases),
		PopularArtists: s.resolveArtists(ctx, popularArtists),
	}, nil
}

// ListGenres returns genres with track and album counts, optionally filtered by parentID.
func (s *Service) ListGenres(ctx context.Context, parentIDRaw string) ([]GenreSummary, error) {
	var parentID *uuid.UUID
	if trimmed := strings.TrimSpace(parentIDRaw); trimmed != "" {
		uid, err := uuid.Parse(trimmed)
		if err != nil {
			return nil, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid parent_id", nil)
		}
		parentID = &uid
	}
	return s.repo.ListGenres(ctx, parentID)
}

// ListYears returns decades and years that have releases in the catalog.
func (s *Service) ListYears(ctx context.Context) (*YearsResponse, error) {
	years, err := s.repo.ListYears(ctx)
	if err != nil {
		return nil, err
	}
	return &YearsResponse{
		Decades: buildDecades(years),
		Years:   years,
	}, nil
}

// ListAlbums validates filters and returns a paginated list of albums.
func (s *Service) ListAlbums(ctx context.Context, filter AlbumFilter) (*PageResponse[AlbumItem], error) {
	if filter.YearFrom != nil && filter.YearTo != nil && *filter.YearFrom > *filter.YearTo {
		return nil, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "year_from must be less than or equal to year_to", nil)
	}

	sortKey, err := normalizeAlbumSort(filter.Sort)
	if err != nil {
		return nil, err
	}
	filter.Sort = sortKey
	filter.Limit, filter.Offset = normalizePagination(filter.Limit, filter.Offset)

	items, total, err := s.repo.ListAlbums(ctx, filter)
	if err != nil {
		return nil, err
	}

	return &PageResponse[AlbumItem]{
		Items:   s.resolveAlbums(ctx, items),
		Total:   total,
		Limit:   filter.Limit,
		Offset:  filter.Offset,
		HasMore: int64(filter.Offset+len(items)) < total,
	}, nil
}

// ListArtists validates filters and returns a paginated list of artists.
func (s *Service) ListArtists(ctx context.Context, filter ArtistFilter) (*PageResponse[ArtistItem], error) {
	if c := strings.TrimSpace(filter.Country); c != "" && len(c) != 2 {
		return nil, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "country must be a 2-letter ISO code", nil)
	}

	sortKey, err := normalizeArtistSort(filter.Sort)
	if err != nil {
		return nil, err
	}
	filter.Sort = sortKey
	filter.Limit, filter.Offset = normalizePagination(filter.Limit, filter.Offset)

	items, total, err := s.repo.ListArtists(ctx, filter)
	if err != nil {
		return nil, err
	}

	return &PageResponse[ArtistItem]{
		Items:   s.resolveArtists(ctx, items),
		Total:   total,
		Limit:   filter.Limit,
		Offset:  filter.Offset,
		HasMore: int64(filter.Offset+len(items)) < total,
	}, nil
}

func normalizePagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func normalizeAlbumSort(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", AlbumSortReleaseDateDesc:
		return AlbumSortReleaseDateDesc, nil
	case AlbumSortReleaseDateAsc:
		return AlbumSortReleaseDateAsc, nil
	case AlbumSortPopular:
		return AlbumSortPopular, nil
	case AlbumSortTitle:
		return AlbumSortTitle, nil
	default:
		return "", apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid sort value; allowed: release_date_desc, release_date_asc, popular, title", nil)
	}
}

func normalizeArtistSort(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ArtistSortPopular:
		return ArtistSortPopular, nil
	case ArtistSortNewest:
		return ArtistSortNewest, nil
	case ArtistSortName:
		return ArtistSortName, nil
	default:
		return "", apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid sort value; allowed: popular, newest, name", nil)
	}
}

func buildDecades(years []YearSummary) []DecadeSummary {
	if len(years) == 0 {
		return []DecadeSummary{}
	}

	decadeMap := make(map[int]*DecadeSummary)
	for _, y := range years {
		d, ok := decadeMap[y.Decade]
		if !ok {
			d = &DecadeSummary{
				Decade: y.Decade,
				Label:  fmt.Sprintf("%ds", y.Decade),
				Years:  []int{},
			}
			decadeMap[y.Decade] = d
		}
		d.AlbumCount += y.AlbumCount
		d.Years = append(d.Years, y.Year)
	}

	decades := make([]DecadeSummary, 0, len(decadeMap))
	for _, d := range decadeMap {
		sort.Sort(sort.Reverse(sort.IntSlice(d.Years)))
		decades = append(decades, *d)
	}

	sort.Slice(decades, func(i, j int) bool {
		return decades[i].Decade > decades[j].Decade
	})
	return decades
}
