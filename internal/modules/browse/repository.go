package browse

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// RepositoryInterface defines the data access contract for browse queries.
type RepositoryInterface interface {
	ListGenres(ctx context.Context, parentID *uuid.UUID) ([]GenreSummary, error)
	ListYears(ctx context.Context) ([]YearSummary, error)
	ListAlbums(ctx context.Context, filter AlbumFilter) ([]AlbumItem, int64, error)
	ListArtists(ctx context.Context, filter ArtistFilter) ([]ArtistItem, int64, error)
}

// Repository executes browse & exploration queries against PostgreSQL.
type Repository struct {
	db *sqlx.DB
}

// NewRepository creates a new browse Repository.
func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

// ListGenres returns genres with discoverable track and album counts.
// Note: The current genres migration schema is flat (id, name, slug, created_at)
// with no parent_id column, so any non-nil parentID filter yields an empty slice.
func (r *Repository) ListGenres(ctx context.Context, parentID *uuid.UUID) ([]GenreSummary, error) {
	if parentID != nil {
		return []GenreSummary{}, nil
	}

	items := make([]GenreSummary, 0)
	err := r.db.SelectContext(ctx, &items, `
		SELECT
			g.id,
			g.name,
			g.slug,
			COUNT(DISTINCT t.id) AS track_count,
			COUNT(DISTINCT t.album_id) AS album_count,
			g.created_at
		FROM genres g
		LEFT JOIN track_genres tg ON tg.genre_id = g.id
		LEFT JOIN tracks t ON t.id = tg.track_id
			AND t.is_public = TRUE
			AND t.status = 'published'
			AND t.deleted_at IS NULL
		GROUP BY g.id, g.name, g.slug, g.created_at
		ORDER BY album_count DESC, track_count DESC, g.name ASC, g.id ASC
	`)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []GenreSummary{}
	}
	return items, nil
}

// ListYears returns release years and decades derived from actual albums.release_date values.
func (r *Repository) ListYears(ctx context.Context) ([]YearSummary, error) {
	items := make([]YearSummary, 0)
	err := r.db.SelectContext(ctx, &items, `
		SELECT
			EXTRACT(YEAR FROM a.release_date)::int AS year,
			(FLOOR(EXTRACT(YEAR FROM a.release_date) / 10) * 10)::int AS decade,
			COUNT(a.id) AS album_count
		FROM albums a
		WHERE a.release_date IS NOT NULL
		GROUP BY year, decade
		ORDER BY year DESC
	`)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []YearSummary{}
	}
	return items, nil
}

// ListAlbums returns filtered, sorted albums and the total matching count.
func (r *Repository) ListAlbums(ctx context.Context, filter AlbumFilter) ([]AlbumItem, int64, error) {
	whereClauses := make([]string, 0, 5)
	args := make([]any, 0, 7)

	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if g := strings.TrimSpace(filter.Genre); g != "" {
		if gid, err := uuid.Parse(g); err == nil {
			p := addArg(gid)
			whereClauses = append(whereClauses, fmt.Sprintf(`EXISTS (
				SELECT 1
				FROM tracks tf
				INNER JOIN track_genres tg ON tg.track_id = tf.id
				WHERE tf.album_id = a.id
				  AND tf.is_public = TRUE
				  AND tf.status = 'published'
				  AND tf.deleted_at IS NULL
				  AND tg.genre_id = %s
			)`, p))
		} else {
			p := addArg(strings.ToLower(g))
			whereClauses = append(whereClauses, fmt.Sprintf(`EXISTS (
				SELECT 1
				FROM tracks tf
				INNER JOIN track_genres tg ON tg.track_id = tf.id
				INNER JOIN genres g ON g.id = tg.genre_id
				WHERE tf.album_id = a.id
				  AND tf.is_public = TRUE
				  AND tf.status = 'published'
				  AND tf.deleted_at IS NULL
				  AND LOWER(g.slug) = %s
			)`, p))
		}
	}

	if filter.YearFrom != nil {
		p := addArg(*filter.YearFrom)
		whereClauses = append(whereClauses, fmt.Sprintf(`a.release_date IS NOT NULL AND EXTRACT(YEAR FROM a.release_date)::int >= %s`, p))
	}

	if filter.YearTo != nil {
		p := addArg(*filter.YearTo)
		whereClauses = append(whereClauses, fmt.Sprintf(`a.release_date IS NOT NULL AND EXTRACT(YEAR FROM a.release_date)::int <= %s`, p))
	}

	if filter.ArtistID != nil {
		p := addArg(*filter.ArtistID)
		whereClauses = append(whereClauses, fmt.Sprintf(`(a.artist_id = %s OR EXISTS (
			SELECT 1
			FROM album_artists aa
			WHERE aa.album_id = a.id
			  AND aa.artist_id = %s
		))`, p, p))
	}

	if rt := strings.TrimSpace(filter.ReleaseType); rt != "" {
		p := addArg(strings.ToLower(rt))
		whereClauses = append(whereClauses, fmt.Sprintf(`LOWER(a.album_type) = %s`, p))
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	var total int64
	countQuery := `SELECT COUNT(DISTINCT a.id) FROM albums a` + whereSQL
	if err := r.db.GetContext(ctx, &total, countQuery, args...); err != nil {
		return nil, 0, err
	}

	if total == 0 || filter.Limit <= 0 {
		return []AlbumItem{}, total, nil
	}

	orderSQL := albumOrderClause(filter.Sort)

	selectArgs := make([]any, len(args), len(args)+2)
	copy(selectArgs, args)
	selectArgs = append(selectArgs, filter.Limit, filter.Offset)
	limitParam := len(selectArgs) - 1
	offsetParam := len(selectArgs)

	selectQuery := fmt.Sprintf(`
		SELECT
			a.id,
			a.artist_id,
			ar.name AS artist_name,
			ar.slug AS artist_slug,
			a.title,
			a.slug,
			a.cover_url,
			a.cover_key,
			a.release_date,
			a.album_type,
			COALESCE(ts.track_count, 0) AS track_count,
			COALESCE(ts.play_count, 0) AS play_count,
			a.created_at
		FROM albums a
		LEFT JOIN artists ar ON ar.id = a.artist_id
		LEFT JOIN (
			SELECT
				album_id,
				COUNT(*) AS track_count,
				COALESCE(SUM(play_count), 0) AS play_count
			FROM tracks
			WHERE album_id IS NOT NULL
			  AND is_public = TRUE
			  AND status = 'published'
			  AND deleted_at IS NULL
			GROUP BY album_id
		) ts ON ts.album_id = a.id
		%s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, whereSQL, orderSQL, limitParam, offsetParam)

	items := make([]AlbumItem, 0)
	if err := r.db.SelectContext(ctx, &items, selectQuery, selectArgs...); err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []AlbumItem{}
	}
	return items, total, nil
}

// ListArtists returns filtered, sorted artists and the total matching count.
func (r *Repository) ListArtists(ctx context.Context, filter ArtistFilter) ([]ArtistItem, int64, error) {
	whereClauses := make([]string, 0, 2)
	args := make([]any, 0, 4)

	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if g := strings.TrimSpace(filter.Genre); g != "" {
		if gid, err := uuid.Parse(g); err == nil {
			p := addArg(gid)
			whereClauses = append(whereClauses, fmt.Sprintf(`EXISTS (
				SELECT 1
				FROM tracks tf
				INNER JOIN track_genres tg ON tg.track_id = tf.id
				LEFT JOIN track_artists ta ON ta.track_id = tf.id
				WHERE (tf.artist_id = ar.id OR ta.artist_id = ar.id)
				  AND tf.is_public = TRUE
				  AND tf.status = 'published'
				  AND tf.deleted_at IS NULL
				  AND tg.genre_id = %s
			)`, p))
		} else {
			p := addArg(strings.ToLower(g))
			whereClauses = append(whereClauses, fmt.Sprintf(`EXISTS (
				SELECT 1
				FROM tracks tf
				INNER JOIN track_genres tg ON tg.track_id = tf.id
				INNER JOIN genres g ON g.id = tg.genre_id
				LEFT JOIN track_artists ta ON ta.track_id = tf.id
				WHERE (tf.artist_id = ar.id OR ta.artist_id = ar.id)
				  AND tf.is_public = TRUE
				  AND tf.status = 'published'
				  AND tf.deleted_at IS NULL
				  AND LOWER(g.slug) = %s
			)`, p))
		}
	}

	if country := strings.TrimSpace(filter.Country); country != "" {
		p := addArg(strings.ToUpper(country))
		whereClauses = append(whereClauses, fmt.Sprintf(`UPPER(ar.country) = %s`, p))
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = " WHERE " + strings.Join(whereClauses, " AND ")
	}

	var total int64
	countQuery := `SELECT COUNT(DISTINCT ar.id) FROM artists ar` + whereSQL
	if err := r.db.GetContext(ctx, &total, countQuery, args...); err != nil {
		return nil, 0, err
	}

	if total == 0 || filter.Limit <= 0 {
		return []ArtistItem{}, total, nil
	}

	orderSQL := artistOrderClause(filter.Sort)

	selectArgs := make([]any, len(args), len(args)+2)
	copy(selectArgs, args)
	selectArgs = append(selectArgs, filter.Limit, filter.Offset)
	limitParam := len(selectArgs) - 1
	offsetParam := len(selectArgs)

	selectQuery := fmt.Sprintf(`
		SELECT
			ar.id,
			ar.name,
			ar.slug,
			ar.image_url,
			ar.image_key,
			ar.country,
			ar.is_verified,
			ar.monthly_listeners,
			COALESCE(al_stats.album_count, 0) AS album_count,
			COALESCE(tr_stats.track_count, 0) AS track_count,
			ar.created_at
		FROM artists ar
		LEFT JOIN (
			SELECT artist_id, COUNT(DISTINCT album_id) AS album_count
			FROM (
				SELECT artist_id, id AS album_id FROM albums
				UNION ALL
				SELECT artist_id, album_id FROM album_artists
			) combined_albums
			GROUP BY artist_id
		) al_stats ON al_stats.artist_id = ar.id
		LEFT JOIN (
			SELECT artist_id, COUNT(DISTINCT track_id) AS track_count
			FROM (
				SELECT t.artist_id, t.id AS track_id
				FROM tracks t
				WHERE t.is_public = TRUE
				  AND t.status = 'published'
				  AND t.deleted_at IS NULL
				UNION ALL
				SELECT ta.artist_id, t.id AS track_id
				FROM track_artists ta
				INNER JOIN tracks t ON t.id = ta.track_id
				WHERE t.is_public = TRUE
				  AND t.status = 'published'
				  AND t.deleted_at IS NULL
			) combined_tracks
			GROUP BY artist_id
		) tr_stats ON tr_stats.artist_id = ar.id
		%s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, whereSQL, orderSQL, limitParam, offsetParam)

	items := make([]ArtistItem, 0)
	if err := r.db.SelectContext(ctx, &items, selectQuery, selectArgs...); err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []ArtistItem{}
	}
	return items, total, nil
}

func albumOrderClause(sort string) string {
	switch sort {
	case AlbumSortReleaseDateAsc:
		return "a.release_date ASC NULLS LAST, a.created_at ASC, a.id ASC"
	case AlbumSortPopular:
		return "play_count DESC, a.release_date DESC NULLS LAST, a.id DESC"
	case AlbumSortTitle:
		return "LOWER(a.title) ASC, a.title ASC, a.id ASC"
	default:
		return "a.release_date DESC NULLS LAST, a.created_at DESC, a.id DESC"
	}
}

func artistOrderClause(sort string) string {
	switch sort {
	case ArtistSortNewest:
		return "ar.created_at DESC, ar.id DESC"
	case ArtistSortName:
		return "LOWER(ar.name) ASC, ar.name ASC, ar.id ASC"
	default:
		return "ar.monthly_listeners DESC, ar.name ASC, ar.id ASC"
	}
}
