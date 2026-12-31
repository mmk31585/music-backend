package recommendation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
)

var ErrTrackNotFound = errors.New("track not found")

type TrackMeta struct {
	ID       string  `db:"id"`
	ArtistID *string `db:"artist_id"`
	AlbumID  *string `db:"album_id"`
	Genre    *string `db:"genre"`
}

type Repository interface {
	GetPopularTracks(ctx context.Context, limit int) ([]TrackItem, error)
	GetBestTracks(ctx context.Context, limit int) ([]TrackItem, error)
	GetRecentTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error)

	GetTrackMeta(ctx context.Context, trackID string) (*TrackMeta, error)
	GetSimilarTracksByMeta(ctx context.Context, trackID string, artistID, albumID, genre *string, limit int) ([]TrackItem, error)

	GetTracksByArtist(ctx context.Context, artistID string, limit int) ([]TrackItem, error)
	GetTracksByGenre(ctx context.Context, genre string, limit int) ([]TrackItem, error)

	GetFollowedArtistIDs(ctx context.Context, userID string, limit int) ([]string, error)
	GetTopArtistIDs(ctx context.Context, userID string, limit int) ([]string, error)
	GetTopGenres(ctx context.Context, userID string, limit int) ([]string, error)
	GetLikedTrackIDs(ctx context.Context, userID string, limit int) ([]string, error)

	GetTracksFromArtists(ctx context.Context, artistIDs []string, limit int) ([]TrackItem, error)
	GetTracksFromGenres(ctx context.Context, genres []string, limit int) ([]TrackItem, error)
	GetTracksByIDs(ctx context.Context, trackIDs []string) ([]TrackItem, error)
	GetPopularTrackIDs(ctx context.Context, limit int) ([]string, error)
	GetUserAffinities(ctx context.Context, userID string, targetType string, limit int) ([]UserAffinity, error)
	GetGenreNames(ctx context.Context, genreIDs []string) ([]string, error)
	GetAllUserPlayedTrackIDs(ctx context.Context, userID string) ([]string, error)
	GetPopularGenreIDs(ctx context.Context, limit int) ([]string, error)
}

type repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) Repository {
	return &repository{db: db}
}

func baseTrackSelect() string {
	return `
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
`
}

func (r *repository) GetPopularTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	// First try: tracks with play history in the last 30 days
	query := `
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds
FROM tracks t
JOIN listening_history ph ON ph.track_id = t.id
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
WHERE ph.played_at >= NOW() - INTERVAL '30 days'
GROUP BY t.id, t.title, t.artist_id, a.name, t.album_id, al.title, COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')), t.audio_url, t.duration_seconds
ORDER BY COUNT(ph.id) DESC, t.title ASC
LIMIT $1
`
	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, limit); err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return items, nil
	}

	// Fallback: return recently added tracks
	fallback := baseTrackSelect() + `
ORDER BY t.created_at DESC
LIMIT $1
`
	if err := r.db.SelectContext(ctx, &items, fallback, limit); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetBestTracks(ctx context.Context, limit int) ([]TrackItem, error) {
	query := `
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds,
	(COALESCE(lt.like_count, 0) * 3 + COALESCE(ph.play_count, 0))::float AS score
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
LEFT JOIN (
	SELECT track_id, COUNT(*) AS like_count
	FROM liked_tracks
	GROUP BY track_id
) lt ON lt.track_id = t.id
LEFT JOIN (
	SELECT track_id, COUNT(*) AS play_count
	FROM listening_history
	WHERE played_at >= NOW() - INTERVAL '30 days'
	GROUP BY track_id
) ph ON ph.track_id = t.id
ORDER BY score DESC NULLS LAST, RANDOM()
LIMIT $1
`
	var rows []struct {
		ID              string          `db:"id"`
		Title           string          `db:"title"`
		ArtistID        *string         `db:"artist_id"`
		ArtistName      *string         `db:"artist_name"`
		AlbumID         *string         `db:"album_id"`
		AlbumTitle      *string         `db:"album_title"`
		Genre           *string         `db:"genre"`
		CoverURL        *string         `db:"cover_url"`
		AudioURL        *string         `db:"audio_url"`
		DurationSeconds *int            `db:"duration_seconds"`
		Score           sql.NullFloat64 `db:"score"`
	}

	if err := r.db.SelectContext(ctx, &rows, query, limit); err != nil {
		return nil, err
	}

	items := make([]TrackItem, 0, len(rows))
	for _, row := range rows {
		item := TrackItem{
			ID:              row.ID,
			Title:           row.Title,
			ArtistID:        row.ArtistID,
			ArtistName:      row.ArtistName,
			AlbumID:         row.AlbumID,
			AlbumTitle:      row.AlbumTitle,
			Genre:           row.Genre,
			CoverURL:        row.CoverURL,
			AudioURL:        row.AudioURL,
			DurationSeconds: row.DurationSeconds,
		}
		if row.Score.Valid {
			score := row.Score.Float64
			item.Score = &score
		}
		items = append(items, item)
	}

	return items, nil
}

func (r *repository) GetRecentTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	query := `
SELECT
	x.id,
	x.title,
	x.artist_id,
	x.artist_name,
	x.album_id,
	x.album_title,
	x.genre,
	x.cover_url,
	x.audio_url,
	x.duration_seconds
FROM (
	SELECT DISTINCT ON (t.id)
		t.id,
		t.title,
		t.artist_id,
		a.name AS artist_name,
		t.album_id,
		al.title AS album_title,
		(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
		COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
		t.audio_url,
		t.duration_seconds,
		ph.played_at
	FROM listening_history ph
	JOIN tracks t ON t.id = ph.track_id
	LEFT JOIN artists a ON a.id = t.artist_id
	LEFT JOIN albums al ON al.id = t.album_id
	LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
	WHERE ph.user_id = $1
	ORDER BY t.id, ph.played_at DESC
) x
ORDER BY x.played_at DESC
LIMIT $2
`
	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, userID, limit); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetTrackMeta(ctx context.Context, trackID string) (*TrackMeta, error) {
	query := `
SELECT t.id, t.artist_id, t.album_id, (SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre
FROM tracks t
WHERE t.id = $1
LIMIT 1
`
	var meta TrackMeta
	err := r.db.GetContext(ctx, &meta, query, trackID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTrackNotFound
		}
		return nil, err
	}
	return &meta, nil
}

func (r *repository) GetSimilarTracksByMeta(ctx context.Context, trackID string, artistID, albumID, genre *string, limit int) ([]TrackItem, error) {
	scoreParts := make([]string, 0, 4)
	args := []any{trackID}
	argPos := 2

	// Shared artist via primary artist_id OR track_artists collaborations (feat.).
	collabSubq := `EXISTS (
		SELECT 1 FROM track_artists ta1
		JOIN track_artists ta2 ON ta2.artist_id = ta1.artist_id
		WHERE ta1.track_id = $1 AND ta2.track_id = t.id
	)`
	if artistID != nil && *artistID != "" {
		scoreParts = append(scoreParts, fmt.Sprintf("CASE WHEN (t.artist_id = $%d OR %s) THEN 5.0 ELSE 0.0 END", argPos, collabSubq))
		args = append(args, *artistID)
		argPos++
	} else {
		scoreParts = append(scoreParts, fmt.Sprintf("CASE WHEN %s THEN 5.0 ELSE 0.0 END", collabSubq))
	}

	if albumID != nil && *albumID != "" {
		scoreParts = append(scoreParts, fmt.Sprintf("CASE WHEN t.album_id = $%d THEN 2.5 ELSE 0.0 END", argPos))
		args = append(args, *albumID)
		argPos++
	}

	if genre != nil && strings.TrimSpace(*genre) != "" {
		exactPos := argPos
		args = append(args, strings.ToLower(strings.TrimSpace(*genre)))
		argPos++

		exactSubq := fmt.Sprintf("SELECT 1 FROM track_genres tg_%[1]d JOIN genres g_%[1]d ON g_%[1]d.id = tg_%[1]d.genre_id WHERE tg_%[1]d.track_id = t.id AND LOWER(g_%[1]d.name) = $%[1]d", exactPos)
		scoreParts = append(scoreParts, fmt.Sprintf("CASE WHEN EXISTS (%s) THEN 4.0 ELSE 0.0 END", exactSubq))

		expanded := ExpandGenreSynonyms([]string{*genre})
		if len(expanded) > 0 {
			inClause, synArgs := buildInClause(argPos, expanded)
			args = append(args, synArgs...)
			argPos += len(synArgs)

			directSynSubq := fmt.Sprintf(
				"SELECT 1 FROM track_genres tg_syn JOIN genres g_syn ON g_syn.id = tg_syn.genre_id WHERE tg_syn.track_id = t.id AND LOWER(g_syn.name) IN (%s)",
				inClause,
			)
			inferredSynSubq := fmt.Sprintf(
				`(NOT EXISTS (SELECT 1 FROM track_genres tg_none WHERE tg_none.track_id = t.id) AND EXISTS (
					SELECT 1 FROM tracks t_sib
					JOIN track_genres tg_sib ON tg_sib.track_id = t_sib.id
					JOIN genres g_sib ON g_sib.id = tg_sib.genre_id
					WHERE (t_sib.artist_id = t.artist_id OR EXISTS (
						SELECT 1 FROM track_artists ta_c JOIN track_artists ta_s ON ta_s.artist_id = ta_c.artist_id
						WHERE ta_c.track_id = t.id AND ta_s.track_id = t_sib.id
					))
					AND LOWER(g_sib.name) IN (%s)
				))`,
				inClause,
			)
			scoreParts = append(scoreParts, fmt.Sprintf("CASE WHEN (EXISTS (%s) OR %s) THEN 2.5 ELSE 0.0 END", directSynSubq, inferredSynSubq))
		}
	}

	if len(scoreParts) == 0 {
		return []TrackItem{}, nil
	}

	metaScoreExpr := strings.Join(scoreParts, " + ")
	engagementExpr := "0.5 * LN(1 + COALESCE(lt.like_count, 0) * 3 + COALESCE(ph.play_count, 0))"
	query := fmt.Sprintf(`
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds,
	((%s) + %s)::float AS score
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
LEFT JOIN (
	SELECT track_id, COUNT(*) AS like_count
	FROM liked_tracks
	GROUP BY track_id
) lt ON lt.track_id = t.id
LEFT JOIN (
	SELECT track_id, COUNT(*) AS play_count
	FROM listening_history
	GROUP BY track_id
) ph ON ph.track_id = t.id
WHERE t.id <> $1
ORDER BY (CASE WHEN (%s) > 0 THEN 1 ELSE 0 END) DESC, ((%s) + %s) DESC, t.title ASC
LIMIT $%d
`, metaScoreExpr, engagementExpr, metaScoreExpr, metaScoreExpr, engagementExpr, argPos)

	args = append(args, limit)

	var rows []struct {
		ID              string          `db:"id"`
		Title           string          `db:"title"`
		ArtistID        *string         `db:"artist_id"`
		ArtistName      *string         `db:"artist_name"`
		AlbumID         *string         `db:"album_id"`
		AlbumTitle      *string         `db:"album_title"`
		Genre           *string         `db:"genre"`
		CoverURL        *string         `db:"cover_url"`
		AudioURL        *string         `db:"audio_url"`
		DurationSeconds *int            `db:"duration_seconds"`
		Score           sql.NullFloat64 `db:"score"`
	}

	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, err
	}

	items := make([]TrackItem, 0, len(rows))
	for _, row := range rows {
		item := TrackItem{
			ID:              row.ID,
			Title:           row.Title,
			ArtistID:        row.ArtistID,
			ArtistName:      row.ArtistName,
			AlbumID:         row.AlbumID,
			AlbumTitle:      row.AlbumTitle,
			Genre:           row.Genre,
			CoverURL:        row.CoverURL,
			AudioURL:        row.AudioURL,
			DurationSeconds: row.DurationSeconds,
		}
		if row.Score.Valid {
			score := row.Score.Float64
			item.Score = &score
		}
		items = append(items, item)
	}

	return items, nil
}

func (r *repository) GetTracksByArtist(ctx context.Context, artistID string, limit int) ([]TrackItem, error) {
	query := baseTrackSelect() + `
WHERE t.artist_id = $1
ORDER BY t.title ASC
LIMIT $2
`
	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, artistID, limit); err != nil {
		return nil, err
	}
	return items, nil
}

func isPersianPopGenreQuery(genre string) bool {
	s := strings.ToLower(strings.TrimSpace(genre))
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	switch s {
	case "persian pop", "farsi pop", "iranian pop", "پاپ فارسی", "پاپ ایرانی":
		return true
	default:
		return false
	}
}

func (r *repository) GetTracksByGenre(ctx context.Context, genre string, limit int) ([]TrackItem, error) {
	persianPop := isPersianPopGenreQuery(genre)
	baseGenre := genre
	if persianPop {
		baseGenre = "pop"
	}

	expanded := ExpandGenreSynonyms([]string{baseGenre})
	if len(expanded) == 0 {
		return []TrackItem{}, nil
	}
	inClause, args := buildInClause(1, expanded)
	genreMatch := fmt.Sprintf(
		"EXISTS (SELECT 1 FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id AND (LOWER(g.name) IN (%s) OR LOWER(g.slug) IN (%s)))",
		inClause,
		inClause,
	)

	whereClause := genreMatch
	if persianPop {
		// Strictly keep Persian-script tracks (title/artist) or tracks explicitly tagged Persian/Iranian/Farsi
		// so English Pop songs never leak into the "پاپ فارسی" category.
		whereClause = genreMatch + ` AND (
			COALESCE(t.title, '') ~ '[آ-ی]'
			OR COALESCE(a.name, '') ~ '[آ-ی]'
			OR EXISTS (
				SELECT 1 FROM track_genres tgp
				JOIN genres gp ON gp.id = tgp.genre_id
				WHERE tgp.track_id = t.id
				  AND (
					LOWER(gp.name) LIKE '%persian%'
					OR LOWER(gp.name) LIKE '%farsi%'
					OR LOWER(gp.name) LIKE '%iran%'
					OR gp.name LIKE '%فارسی%'
					OR gp.name LIKE '%ایرانی%'
				  )
			)
		)`
	}

	query := baseTrackSelect() + fmt.Sprintf(`
WHERE %s
ORDER BY COALESCE(t.play_count, 0) DESC, t.title ASC
LIMIT $%d
`, whereClause, len(args)+1)
	args = append(args, limit)

	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetFollowedArtistIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	query := `
SELECT artist_id
FROM (
	SELECT artist_id, MAX(created_at) AS created_at
	FROM (
		SELECT artist_id, created_at FROM followed_artists WHERE user_id = $1
		UNION ALL
		SELECT artist_id, created_at FROM artist_follows WHERE user_id = $1
	) combined
	GROUP BY artist_id
) f
ORDER BY created_at DESC
LIMIT $2
`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, userID, limit); err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *repository) GetTopArtistIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	query := `
SELECT t.artist_id
FROM listening_history ph
JOIN tracks t ON t.id = ph.track_id
WHERE ph.user_id = $1
  AND t.artist_id IS NOT NULL
GROUP BY t.artist_id
ORDER BY COUNT(*) DESC
LIMIT $2
`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, userID, limit); err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *repository) GetTopGenres(ctx context.Context, userID string, limit int) ([]string, error) {
	query := `
SELECT g.name
FROM listening_history ph
JOIN tracks t ON t.id = ph.track_id
JOIN track_genres tg ON tg.track_id = t.id
JOIN genres g ON g.id = tg.genre_id
WHERE ph.user_id = $1
  AND g.name IS NOT NULL
  AND g.name <> ''
GROUP BY g.name
ORDER BY COUNT(*) DESC
LIMIT $2
`
	var genres []string
	if err := r.db.SelectContext(ctx, &genres, query, userID, limit); err != nil {
		return nil, err
	}
	return genres, nil
}

func (r *repository) GetLikedTrackIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	query := `
SELECT track_id
FROM liked_tracks
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2
`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, userID, limit); err != nil {
		return nil, err
	}
	return ids, nil
}

func buildInClause(startPos int, values []string) (string, []any) {
	parts := make([]string, 0, len(values))
	args := make([]any, 0, len(values))
	for i, v := range values {
		parts = append(parts, fmt.Sprintf("$%d", startPos+i))
		args = append(args, v)
	}
	return strings.Join(parts, ","), args
}

func (r *repository) GetTracksFromArtists(ctx context.Context, artistIDs []string, limit int) ([]TrackItem, error) {
	if len(artistIDs) == 0 {
		return []TrackItem{}, nil
	}

	inClause, args := buildInClause(1, artistIDs)
	query := baseTrackSelect() + fmt.Sprintf(`
WHERE t.artist_id IN (%s) AND t.deleted_at IS NULL
ORDER BY RANDOM()
LIMIT $%d
`, inClause, len(args)+1)

	args = append(args, limit)

	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetTracksFromGenres(ctx context.Context, genres []string, limit int) ([]TrackItem, error) {
	expanded := ExpandGenreSynonyms(genres)
	if len(expanded) == 0 {
		return []TrackItem{}, nil
	}

	inClause, args := buildInClause(1, expanded)
	query := fmt.Sprintf(`
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
WHERE EXISTS (SELECT 1 FROM track_genres tg_2 JOIN genres g_2 ON g_2.id = tg_2.genre_id WHERE tg_2.track_id = t.id AND LOWER(g_2.name) IN (%s))
  AND t.deleted_at IS NULL
ORDER BY RANDOM()
LIMIT $%d
`, inClause, len(args)+1)

	args = append(args, limit)

	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetTracksByIDs(ctx context.Context, trackIDs []string) ([]TrackItem, error) {
	if len(trackIDs) == 0 {
		return []TrackItem{}, nil
	}

	inClause, args := buildInClause(1, trackIDs)
	query := baseTrackSelect() + fmt.Sprintf(`
WHERE t.id IN (%s)
`, inClause)

	items := make([]TrackItem, 0)
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *repository) GetPopularTrackIDs(ctx context.Context, limit int) ([]string, error) {
	query := `
SELECT t.id
FROM tracks t
JOIN listening_history ph ON ph.track_id = t.id
WHERE ph.played_at >= NOW() - INTERVAL '30 days'
GROUP BY t.id
ORDER BY COUNT(ph.id) DESC, t.id ASC
LIMIT $1
`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, limit); err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *repository) GetGenreNames(ctx context.Context, genreIDs []string) ([]string, error) {
	if len(genreIDs) == 0 {
		return nil, nil
	}

	inClause, args := buildInClause(1, genreIDs)
	query := fmt.Sprintf(`SELECT name FROM genres WHERE id IN (%s)`, inClause)

	var names []string
	if err := r.db.SelectContext(ctx, &names, query, args...); err != nil {
		return nil, err
	}
	return names, nil
}

func (r *repository) GetAllUserPlayedTrackIDs(ctx context.Context, userID string) ([]string, error) {
	query := `
		SELECT DISTINCT track_id::text
		FROM listening_history
		WHERE user_id = $1
	`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, userID); err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

func (r *repository) GetPopularGenreIDs(ctx context.Context, limit int) ([]string, error) {
	query := `
		SELECT g.id::text
		FROM genres g
		JOIN track_genres tg ON tg.genre_id = g.id
		JOIN tracks t ON t.id = tg.track_id
		JOIN listening_history ph ON ph.track_id = t.id
		WHERE ph.played_at >= NOW() - INTERVAL '30 days'
		GROUP BY g.id
		ORDER BY COUNT(ph.id) DESC
		LIMIT $1
	`
	var ids []string
	if err := r.db.SelectContext(ctx, &ids, query, limit); err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

// discoveryRepo is an optional extension implemented by *repository (and test
// fakes) to surface unplayed and least-played tracks across the full catalog.
type discoveryRepo interface {
	GetDiscoveryTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error)
}

// GetDiscoveryTracks returns published, non-deleted tracks prioritized by:
//  1. Never played by userID
//  2. Fewest plays by userID
//  3. Random order within each tier
//
// This guarantees tracks with few plays, late alphabetical titles, or no genre
// tags are regularly surfaced in recommendations instead of staying buried.
func (r *repository) GetDiscoveryTracks(ctx context.Context, userID string, limit int) ([]TrackItem, error) {
	if limit <= 0 {
		return []TrackItem{}, nil
	}
	query := `
SELECT
	t.id,
	t.title,
	t.artist_id,
	a.name AS artist_name,
	t.album_id,
	al.title AS album_title,
	(SELECT g.name FROM track_genres tg JOIN genres g ON g.id = tg.genre_id WHERE tg.track_id = t.id LIMIT 1) AS genre,
	COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url, NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_url,
	t.audio_url,
	t.duration_seconds
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
LEFT JOIN (
	SELECT track_id, COUNT(*) AS play_cnt
	FROM listening_history
	WHERE user_id = $1
	GROUP BY track_id
) uh ON uh.track_id = t.id
WHERE t.status = 'published' AND t.deleted_at IS NULL
ORDER BY
	CASE WHEN uh.track_id IS NULL THEN 0 ELSE 1 END ASC,
	COALESCE(uh.play_cnt, 0) ASC,
	RANDOM()
LIMIT $2
`
	items := make([]TrackItem, 0, limit)
	if err := r.db.SelectContext(ctx, &items, query, userID, limit); err != nil {
		return nil, err
	}
	return items, nil
}

type scoredTrack struct {
	Item  TrackItem
	Score float64
}

func sortScoredTracks(items map[string]*scoredTrack) []TrackItem {
	list := make([]scoredTrack, 0, len(items))
	for _, item := range items {
		list = append(list, *item)
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].Score == list[j].Score {
			return list[i].Item.Title < list[j].Item.Title
		}
		return list[i].Score > list[j].Score
	})

	result := make([]TrackItem, 0, len(list))
	for _, item := range list {
		score := item.Score
		item.Item.Score = &score
		result = append(result, item.Item)
	}

	return result
}
