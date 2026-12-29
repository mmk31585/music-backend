package library

import (
	"context"
	"errors"

	"github.com/jmoiron/sqlx"
)

var (
	ErrTrackNotFound          = errors.New("track not found")
	ErrAlbumNotFound          = errors.New("album not found")
	ErrArtistNotFound         = errors.New("artist not found")
	ErrTrackAlreadyLiked      = errors.New("track already liked")
	ErrAlbumAlreadyLiked      = errors.New("album already liked")
	ErrArtistAlreadyFollowed  = errors.New("artist already followed")
	ErrLikedTrackNotFound     = errors.New("liked track not found")
	ErrLikedAlbumNotFound     = errors.New("liked album not found")
	ErrFollowedArtistNotFound = errors.New("followed artist not found")
)

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) TrackExists(ctx context.Context, trackID string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM tracks WHERE id = $1::uuid)`,
		trackID,
	).Scan(&exists)
	return exists, err
}

func (r *Repository) AlbumExists(ctx context.Context, albumID string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM albums WHERE id = $1::uuid)`,
		albumID,
	).Scan(&exists)
	return exists, err
}

func (r *Repository) ArtistExists(ctx context.Context, artistID string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM artists WHERE id = $1::uuid)`,
		artistID,
	).Scan(&exists)
	return exists, err
}

func (r *Repository) LikeTrack(ctx context.Context, userID, trackID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO liked_tracks (user_id, track_id) VALUES ($1::uuid, $2::uuid)
		ON CONFLICT (user_id, track_id) DO NOTHING`,
		userID, trackID,
	)
	return err
}

func (r *Repository) UnlikeTrack(ctx context.Context, userID, trackID string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM liked_tracks WHERE user_id = $1::uuid AND track_id = $2::uuid`,
		userID, trackID,
	)
	if err != nil {
		return err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrLikedTrackNotFound
	}
	return nil
}

func (r *Repository) LikeAlbum(ctx context.Context, userID, albumID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO liked_albums (user_id, album_id) VALUES ($1::uuid, $2::uuid)
		 ON CONFLICT (user_id, album_id) DO NOTHING`,
		userID, albumID,
	)
	return err
}

func (r *Repository) UnlikeAlbum(ctx context.Context, userID, albumID string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM liked_albums WHERE user_id = $1::uuid AND album_id = $2::uuid`,
		userID, albumID,
	)
	if err != nil {
		return err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrLikedAlbumNotFound
	}
	return nil
}

func (r *Repository) FollowArtist(ctx context.Context, userID, artistID string) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO followed_artists (user_id, artist_id) VALUES ($1::uuid, $2::uuid)
		 ON CONFLICT (user_id, artist_id) DO NOTHING`,
		userID, artistID,
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO artist_follows (user_id, artist_id) VALUES ($1::uuid, $2::uuid)
		 ON CONFLICT (user_id, artist_id) DO NOTHING`,
		userID, artistID,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *Repository) UnfollowArtist(ctx context.Context, userID, artistID string) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res1, err := tx.ExecContext(ctx,
		`DELETE FROM followed_artists WHERE user_id = $1::uuid AND artist_id = $2::uuid`,
		userID, artistID,
	)
	if err != nil {
		return err
	}
	rows1, err := res1.RowsAffected()
	if err != nil {
		return err
	}

	res2, err := tx.ExecContext(ctx,
		`DELETE FROM artist_follows WHERE user_id = $1::uuid AND artist_id = $2::uuid`,
		userID, artistID,
	)
	if err != nil {
		return err
	}
	rows2, err := res2.RowsAffected()
	if err != nil {
		return err
	}

	if rows1 == 0 && rows2 == 0 {
		return ErrFollowedArtistNotFound
	}
	return tx.Commit()
}

func (r *Repository) AddPlayHistory(ctx context.Context, userID, trackID string, duration *int, completed *bool) error {
	// completed has a NOT NULL constraint with DEFAULT FALSE in the DB.
	// When the JSON body omits the field, the Go *bool is nil, so we
	// default it here to avoid sending SQL NULL.
	if completed == nil {
		f := false
		completed = &f
	}

	_, err := r.db.ExecContext(ctx,
		`INSERT INTO listening_history (user_id, track_id, duration, completed) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		userID, trackID, duration, completed,
	)
	return err
}

func (r *Repository) ListLikedTracks(ctx context.Context, userID string, limit, offset int) ([]LibraryTrackItem, error) {
	query := `
		SELECT
			t.id,
			t.title,
			ar.id,
			ar.name,
			al.id,
			al.title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')) AS cover_url,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.audio_url,
			t.duration_seconds,
			lt.created_at,
			NULL
		FROM liked_tracks lt
		JOIN tracks t ON t.id = lt.track_id
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		WHERE lt.user_id = $1::uuid
		ORDER BY lt.created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]LibraryTrackItem, 0)
	for rows.Next() {
		var item LibraryTrackItem
		if err := rows.Scan(
			&item.TrackID,
			&item.Title,
			&item.ArtistID,
			&item.ArtistName,
			&item.AlbumID,
			&item.AlbumTitle,
			&item.CoverURL,
			&item.CoverKey,
			&item.AudioURL,
			&item.DurationSeconds,
			&item.AddedAt,
			&item.LastPlayedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func (r *Repository) ListLikedAlbums(ctx context.Context, userID string, limit, offset int) ([]LibraryAlbumItem, error) {
	query := `
		SELECT
			al.id,
			al.title,
			ar.id,
			ar.name,
			al.cover_url,
			al.cover_key,
			al.release_date,
			la.created_at
		FROM liked_albums la
		JOIN albums al ON al.id = la.album_id
		LEFT JOIN artists ar ON ar.id = al.artist_id
		WHERE la.user_id = $1::uuid
		ORDER BY la.created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]LibraryAlbumItem, 0)
	for rows.Next() {
		var item LibraryAlbumItem
		if err := rows.Scan(
			&item.AlbumID,
			&item.Title,
			&item.ArtistID,
			&item.ArtistName,
			&item.CoverURL,
			&item.CoverKey,
			&item.ReleaseDate,
			&item.AddedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func (r *Repository) ListFollowedArtists(ctx context.Context, userID string, limit, offset int) ([]LibraryArtistItem, error) {
	query := `
		WITH all_follows AS (
			SELECT artist_id, MAX(created_at) AS created_at
			FROM (
				SELECT artist_id, created_at FROM followed_artists WHERE user_id = $1::uuid
				UNION ALL
				SELECT artist_id, created_at FROM artist_follows WHERE user_id = $1::uuid
			) combined
			GROUP BY artist_id
		)
		SELECT
			ar.id,
			ar.name,
			ar.image_url AS cover_url,
			ar.image_key,
			af.created_at
		FROM all_follows af
		JOIN artists ar ON ar.id = af.artist_id
		ORDER BY af.created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]LibraryArtistItem, 0)
	for rows.Next() {
		var item LibraryArtistItem
		if err := rows.Scan(
			&item.ArtistID,
			&item.Name,
			&item.CoverURL,
			&item.ImageKey,
			&item.FollowedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func (r *Repository) ListPlayHistory(ctx context.Context, userID string, limit int) ([]LibraryTrackItem, error) {
	query := `
		SELECT
			t.id,
			t.title,
			ar.id,
			ar.name,
			al.id,
			al.title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')) AS cover_url,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.audio_url,
			t.duration_seconds,
			ph.played_at,
			ph.played_at
		FROM listening_history ph
		JOIN tracks t ON t.id = ph.track_id
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		WHERE ph.user_id = $1::uuid
		ORDER BY ph.played_at DESC
		LIMIT $2
	`

	rows, err := r.db.QueryContext(ctx, query, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]LibraryTrackItem, 0)
	for rows.Next() {
		var item LibraryTrackItem
		if err := rows.Scan(
			&item.TrackID,
			&item.Title,
			&item.ArtistID,
			&item.ArtistName,
			&item.AlbumID,
			&item.AlbumTitle,
			&item.CoverURL,
			&item.CoverKey,
			&item.AudioURL,
			&item.DurationSeconds,
			&item.AddedAt,
			&item.LastPlayedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func (r *Repository) ListRecentlyPlayed(ctx context.Context, userID string, limit int) ([]LibraryTrackItem, error) {
	query := `
		SELECT
			t.id,
			t.title,
			ar.id,
			ar.name,
			al.id,
			al.title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')) AS cover_url,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.audio_url,
			t.duration_seconds,
			MAX(ph.played_at) AS added_at,
			MAX(ph.played_at) AS last_played_at
		FROM listening_history ph
		JOIN tracks t ON t.id = ph.track_id
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		WHERE ph.user_id = $1::uuid
		GROUP BY
			t.id, t.title,
			ar.id, ar.name,
			al.id, al.title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')),
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')),
			t.audio_url, t.duration_seconds
		ORDER BY MAX(ph.played_at) DESC
		LIMIT $2
	`

	rows, err := r.db.QueryContext(ctx, query, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]LibraryTrackItem, 0)
	for rows.Next() {
		var item LibraryTrackItem
		if err := rows.Scan(
			&item.TrackID,
			&item.Title,
			&item.ArtistID,
			&item.ArtistName,
			&item.AlbumID,
			&item.AlbumTitle,
			&item.CoverURL,
			&item.CoverKey,
			&item.AudioURL,
			&item.DurationSeconds,
			&item.AddedAt,
			&item.LastPlayedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}
