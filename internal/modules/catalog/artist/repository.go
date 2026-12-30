package artist

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/mmk31585/music-backend/internal/modules/catalog/common"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, req CreateRequest) (*Artist, error) {
	slug := common.Slugify(req.Name)

	var item Artist
	err := r.db.GetContext(ctx, &item, `
		INSERT INTO artists (
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners
		)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6, $7, COALESCE($8, FALSE), COALESCE($9, 0))
		RETURNING
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners,
			created_at,
			updated_at
	`,
		req.Name,
		slug,
		req.Bio,
		req.ImageURL,
		req.AvatarMediaID,
		req.BannerMediaID,
		req.Country,
		req.IsVerified,
		req.MonthlyListeners,
	)
	if err != nil {
		return nil, common.MapPGError(err)
	}

	return &item, nil
}

func (r *Repository) GetByID(ctx context.Context, id uuid.UUID) (*Artist, error) {
	var item Artist
	err := r.db.GetContext(ctx, &item, `
		SELECT
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners,
			created_at,
			updated_at
		FROM artists
		WHERE id = $1
	`, id)
	if err == sql.ErrNoRows {
		return nil, common.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return &item, nil
}

func (r *Repository) List(ctx context.Context, limit, offset int) ([]Artist, error) {
	var items []Artist
	err := r.db.SelectContext(ctx, &items, `
		SELECT
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners,
			created_at,
			updated_at
		FROM artists
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)

	return items, err
}

func (r *Repository) Update(ctx context.Context, id uuid.UUID, req UpdateRequest) (*Artist, error) {
	current, err := r.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	name := current.Name
	if req.Name != nil {
		name = *req.Name
	}
	slug := common.Slugify(name)

	var item Artist
	err = r.db.GetContext(ctx, &item, `
		UPDATE artists
		SET
			name = COALESCE($2, name),
			slug = $3,
			bio = COALESCE($4, bio),
			image_url = COALESCE($5, image_url),
			avatar_media_id = COALESCE($6, avatar_media_id),
			banner_media_id = COALESCE($7, banner_media_id),
			country = COALESCE($8, country),
			is_verified = COALESCE($9, is_verified),
			monthly_listeners = COALESCE($10, monthly_listeners),
			updated_at = NOW()
		WHERE id = $1
		RETURNING
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners,
			created_at,
			updated_at
	`,
		id,
		req.Name,
		slug,
		req.Bio,
		req.ImageURL,
		req.AvatarMediaID,
		req.BannerMediaID,
		req.Country,
		req.IsVerified,
		req.MonthlyListeners,
	)
	if err == sql.ErrNoRows {
		return nil, common.ErrNotFound
	}
	if err != nil {
		return nil, common.MapPGError(err)
	}

	return &item, nil
}

func (r *Repository) Delete(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM artists WHERE id = $1`, id)
	if err != nil {
		return common.MapPGError(err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return common.ErrNotFound
	}
	return nil
}

func (r *Repository) Search(ctx context.Context, q string, limit, offset int) ([]Artist, error) {
	var items []Artist
	pattern := fmt.Sprintf("%%%s%%", q)

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			id,
			name,
			slug,
			bio,
			image_url,
			avatar_media_id,
			banner_media_id,
			country,
			is_verified,
			monthly_listeners,
			created_at,
			updated_at
		FROM artists
		WHERE name ILIKE $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, pattern, limit, offset)

	return items, err
}
func (r *Repository) ListTracks(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]ArtistTrack, error) {
	var items []ArtistTrack

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			t.id,
			t.title,
			t.slug,
			t.album_id,
			t.duration_seconds,
			t.track_number,
			t.explicit,
			t.audio_url,
			t.cover_url,
			t.play_count,
			ta.role AS artist_role,
			ta.position AS artist_position,
			t.created_at
		FROM track_artists ta
		INNER JOIN tracks t ON t.id = ta.track_id
		WHERE ta.artist_id = $1
		  AND t.is_public = TRUE
		ORDER BY t.created_at DESC
		LIMIT $2 OFFSET $3
	`, artistID, limit, offset)

	return items, err
}

func (r *Repository) ListAppearsOn(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]ArtistTrack, error) {
	var items []ArtistTrack

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			t.id,
			t.title,
			t.slug,
			t.album_id,
			COALESCE(pa.id, t.artist_id) AS artist_id,
			COALESCE(pa.name, ta_legacy.name) AS artist_name,
			t.duration_seconds,
			t.track_number,
			t.explicit,
			t.audio_url,
			t.cover_url,
			t.play_count,
			ta.role AS artist_role,
			ta.position AS artist_position,
			t.created_at
		FROM track_artists ta
		INNER JOIN tracks t ON t.id = ta.track_id
		LEFT JOIN LATERAL (
			SELECT a.id, a.name
			FROM track_artists tap
			INNER JOIN artists a ON a.id = tap.artist_id
			WHERE tap.track_id = t.id
			  AND LOWER(tap.role) = 'primary'
			ORDER BY tap.position ASC
			LIMIT 1
		) pa ON TRUE
		LEFT JOIN artists ta_legacy ON ta_legacy.id = t.artist_id
		WHERE ta.artist_id = $1
		  AND LOWER(ta.role) <> 'primary'
		  AND NOT EXISTS (
			  SELECT 1
			  FROM track_artists tap
			  WHERE tap.track_id = t.id
				AND tap.artist_id = $1
				AND LOWER(tap.role) = 'primary'
		  )
		  AND t.is_public = TRUE
		ORDER BY t.created_at DESC
		LIMIT $2 OFFSET $3
	`, artistID, limit, offset)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []ArtistTrack{}, nil
	}

	return items, nil
}

func (r *Repository) ListAlbumsByType(ctx context.Context, artistID uuid.UUID, albumTypes []string, limit, offset int) ([]ArtistAlbum, error) {
	var items []ArtistAlbum

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			al.id,
			al.title,
			al.slug,
			al.cover_url,
			al.release_date,
			al.album_type,
			aa.role AS artist_role,
			al.created_at
		FROM album_artists aa
		INNER JOIN albums al ON al.id = aa.album_id
		WHERE aa.artist_id = $1
		  AND LOWER(al.album_type) = ANY($2)
		ORDER BY al.release_date DESC NULLS LAST, al.created_at DESC
		LIMIT $3 OFFSET $4
	`, artistID, albumTypes, limit, offset)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []ArtistAlbum{}, nil
	}

	return items, nil
}

func (r *Repository) GetFollowerCount(ctx context.Context, artistID uuid.UUID) int64 {
	var count int64
	if err := r.db.GetContext(ctx, &count, `
		SELECT COUNT(*)
		FROM artist_follows
		WHERE artist_id = $1
	`, artistID); err != nil {
		return 0
	}
	return count
}

func (r *Repository) GetOverview(ctx context.Context, artistID uuid.UUID) (*Overview, error) {
	artist, err := r.GetByID(ctx, artistID)
	if err != nil {
		return nil, err
	}

	topTracks, err := r.ListTopTracks(ctx, artistID, 10, 0)
	if err != nil {
		return nil, err
	}

	albums, err := r.ListAlbumsByType(ctx, artistID, []string{"album", "ep", "compilation", "live"}, 10, 0)
	if err != nil {
		return nil, err
	}

	singles, err := r.ListAlbumsByType(ctx, artistID, []string{"single"}, 10, 0)
	if err != nil {
		return nil, err
	}

	appearsOn, err := r.ListAppearsOn(ctx, artistID, 10, 0)
	if err != nil {
		return nil, err
	}

	related, err := r.ListRelated(ctx, artistID, 12, 0)
	if err != nil {
		related = []RelatedArtist{}
	}

	followerCount := r.GetFollowerCount(ctx, artistID)

	return &Overview{
		Artist:         artist,
		TopTracks:      topTracks,
		Albums:         albums,
		Singles:        singles,
		AppearsOn:      appearsOn,
		RelatedArtists: related,
		FollowerCount:  followerCount,
	}, nil
}
func (r *Repository) ListTopTracks(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]ArtistTrack, error) {
	var items []ArtistTrack

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			t.id,
			t.title,
			t.slug,
			t.album_id,
			t.duration_seconds,
			t.track_number,
			t.explicit,
			t.audio_url,
			t.cover_url,
			t.play_count,
			COALESCE(ta.role, 'primary') AS artist_role,
			COALESCE(ta.position, att.position) AS artist_position,
			t.created_at
		FROM artist_top_tracks att
		INNER JOIN tracks t ON t.id = att.track_id
		LEFT JOIN track_artists ta
			ON ta.track_id = t.id
		   AND ta.artist_id = att.artist_id
		WHERE att.artist_id = $1
		  AND t.is_public = TRUE
		ORDER BY att.position ASC, t.play_count DESC, t.created_at DESC
		LIMIT $2 OFFSET $3
	`, artistID, limit, offset)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 && offset == 0 {
		// Fall back to tracks linked via track_artists or legacy tracks.artist_id
		// when artist_top_tracks hasn't been manually curated for this artist.
		err = r.db.SelectContext(ctx, &items, `
			SELECT
				sub.id,
				sub.title,
				sub.slug,
				sub.album_id,
				sub.duration_seconds,
				sub.track_number,
				sub.explicit,
				sub.audio_url,
				sub.cover_url,
				sub.play_count,
				sub.artist_role,
				sub.artist_position,
				sub.created_at
			FROM (
				SELECT DISTINCT ON (t.id)
					t.id,
					t.title,
					t.slug,
					t.album_id,
					t.duration_seconds,
					t.track_number,
					t.explicit,
					t.audio_url,
					t.cover_url,
					t.play_count,
					COALESCE(ta.role, 'primary') AS artist_role,
					COALESCE(ta.position, 0) AS artist_position,
					t.created_at
				FROM tracks t
				LEFT JOIN track_artists ta
					ON ta.track_id = t.id
				   AND ta.artist_id = $1
				WHERE t.is_public = TRUE
				  AND (ta.artist_id = $1 OR t.artist_id = $1)
				ORDER BY t.id, COALESCE(ta.position, 0) ASC
			) sub
			ORDER BY sub.play_count DESC, sub.created_at DESC
			LIMIT $2 OFFSET $3
		`, artistID, limit, offset)
		if err != nil {
			return nil, err
		}
	}
	if items == nil {
		return []ArtistTrack{}, nil
	}

	return items, nil
}
func normalizeArtistTopTracks(tracks []ArtistTopTrackRequest) []ArtistTopTrackRequest {
	for i := range tracks {
		if tracks[i].Position <= 0 {
			tracks[i].Position = i + 1
		}
	}

	return tracks
}

func (r *Repository) ReplaceTopTracks(ctx context.Context, artistID uuid.UUID, tracks []ArtistTopTrackRequest) ([]ArtistTrack, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists bool
	err = tx.GetContext(ctx, &exists, `
		SELECT EXISTS (
			SELECT 1
			FROM artists
			WHERE id = $1
		)
	`, artistID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, common.ErrNotFound
	}

	tracks = normalizeArtistTopTracks(tracks)

	for _, item := range tracks {
		if item.TrackID == uuid.Nil {
			return nil, common.ErrInvalidInput
		}
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artist_top_tracks
		WHERE artist_id = $1
	`, artistID); err != nil {
		return nil, common.MapPGError(err)
	}

	for _, item := range tracks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artist_top_tracks (
				artist_id,
				track_id,
				position
			)
			VALUES ($1, $2, $3)
		`,
			artistID,
			item.TrackID,
			item.Position,
		); err != nil {
			return nil, common.MapPGError(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return r.ListTopTracks(ctx, artistID, 50, 0)
}

func (r *Repository) ListRelated(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]RelatedArtist, error) {
	if limit <= 0 {
		return []RelatedArtist{}, nil
	}
	if offset < 0 {
		offset = 0
	}

	var items []RelatedArtist

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			a.id,
			a.name,
			a.slug,
			a.bio,
			a.image_url,
			a.avatar_media_id,
			a.banner_media_id,
			a.is_verified,
			a.monthly_listeners,
			ra.score AS related_score,
			ra.source AS related_source,
			ra.created_at AS related_at
		FROM related_artists ra
		INNER JOIN artists a ON a.id = ra.related_artist_id
		WHERE ra.artist_id = $1
		ORDER BY ra.score DESC, a.monthly_listeners DESC, a.name ASC
		LIMIT $2 OFFSET $3
	`, artistID, limit, offset)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []RelatedArtist{}
	}

	if len(items) >= limit {
		return items, nil
	}

	remaining := limit - len(items)
	fallbackOffset := 0
	if offset > 0 && len(items) == 0 {
		var curatedCount int
		if err := r.db.GetContext(ctx, &curatedCount, `
			SELECT COUNT(*)
			FROM related_artists
			WHERE artist_id = $1
		`, artistID); err != nil {
			return nil, err
		}
		if offset > curatedCount {
			fallbackOffset = offset - curatedCount
		}
	}

	fallback, err := r.listRelatedFallback(ctx, artistID, remaining, fallbackOffset)
	if err != nil {
		return nil, err
	}

	seen := make(map[uuid.UUID]struct{}, len(items)+1)
	seen[artistID] = struct{}{}
	for _, item := range items {
		seen[item.ID] = struct{}{}
	}

	for _, candidate := range fallback {
		if _, exists := seen[candidate.ID]; exists {
			continue
		}
		seen[candidate.ID] = struct{}{}
		items = append(items, candidate)
		if len(items) >= limit {
			break
		}
	}

	return items, nil
}

func (r *Repository) listRelatedFallback(ctx context.Context, artistID uuid.UUID, limit, offset int) ([]RelatedArtist, error) {
	if limit <= 0 {
		return []RelatedArtist{}, nil
	}

	var items []RelatedArtist

	err := r.db.SelectContext(ctx, &items, `
		WITH artist_tracks AS (
			SELECT ta.track_id
			FROM track_artists ta
			INNER JOIN tracks t ON t.id = ta.track_id
			WHERE ta.artist_id = $1
			  AND t.is_public = TRUE
			UNION
			SELECT tc.track_id
			FROM track_credits tc
			INNER JOIN tracks t ON t.id = tc.track_id
			WHERE tc.artist_id = $1
			  AND t.is_public = TRUE
		),
		artist_albums AS (
			SELECT aa.album_id
			FROM album_artists aa
			WHERE aa.artist_id = $1
		),
		collaborators AS (
			SELECT
				collab.artist_id,
				COUNT(*)::double precision AS collab_score
			FROM (
				SELECT ta.artist_id, 'track' AS item_type, ta.track_id AS item_id
				FROM track_artists ta
				INNER JOIN artist_tracks atr ON atr.track_id = ta.track_id
				WHERE ta.artist_id <> $1
				UNION
				SELECT tc.artist_id, 'track' AS item_type, tc.track_id AS item_id
				FROM track_credits tc
				INNER JOIN artist_tracks atr ON atr.track_id = tc.track_id
				WHERE tc.artist_id IS NOT NULL
				  AND tc.artist_id <> $1
				UNION
				SELECT aa.artist_id, 'album' AS item_type, aa.album_id AS item_id
				FROM album_artists aa
				INNER JOIN artist_albums aal ON aal.album_id = aa.album_id
				WHERE aa.artist_id <> $1
			) collab
			GROUP BY collab.artist_id
		),
		artist_genres AS (
			SELECT DISTINCT tg.genre_id
			FROM track_genres tg
			INNER JOIN artist_tracks atr ON atr.track_id = tg.track_id
		),
		shared_genres AS (
			SELECT
				tg_other.artist_id,
				COUNT(DISTINCT tg_other.genre_id)::double precision AS genre_score
			FROM (
				SELECT ta.artist_id, tg.genre_id
				FROM track_artists ta
				INNER JOIN tracks t ON t.id = ta.track_id AND t.is_public = TRUE
				INNER JOIN track_genres tg ON tg.track_id = ta.track_id
				INNER JOIN artist_genres ag ON ag.genre_id = tg.genre_id
				WHERE ta.artist_id <> $1
				UNION
				SELECT tc.artist_id, tg.genre_id
				FROM track_credits tc
				INNER JOIN tracks t ON t.id = tc.track_id AND t.is_public = TRUE
				INNER JOIN track_genres tg ON tg.track_id = tc.track_id
				INNER JOIN artist_genres ag ON ag.genre_id = tg.genre_id
				WHERE tc.artist_id IS NOT NULL
				  AND tc.artist_id <> $1
			) tg_other
			GROUP BY tg_other.artist_id
		)
		SELECT
			a.id,
			a.name,
			a.slug,
			a.bio,
			a.image_url,
			a.avatar_media_id,
			a.banner_media_id,
			a.is_verified,
			a.monthly_listeners,
			CASE
				WHEN c.artist_id IS NOT NULL THEN c.collab_score
				ELSE sg.genre_score
			END AS related_score,
			CASE
				WHEN c.artist_id IS NOT NULL THEN 'collaboration'
				ELSE 'genre'
			END AS related_source,
			COALESCE(a.updated_at, a.created_at) AS related_at
		FROM artists a
		LEFT JOIN collaborators c ON c.artist_id = a.id
		LEFT JOIN shared_genres sg ON sg.artist_id = a.id
		WHERE a.id <> $1
		  AND (c.artist_id IS NOT NULL OR sg.artist_id IS NOT NULL)
		  AND NOT EXISTS (
			  SELECT 1
			  FROM related_artists ra
			  WHERE ra.artist_id = $1
				AND ra.related_artist_id = a.id
		  )
		ORDER BY
			CASE WHEN c.artist_id IS NOT NULL THEN 0 ELSE 1 END ASC,
			COALESCE(c.collab_score, sg.genre_score, 0) DESC,
			a.monthly_listeners DESC,
			a.name ASC
		LIMIT $2 OFFSET $3
	`, artistID, limit, offset)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []RelatedArtist{}, nil
	}

	return items, nil
}

func (r *Repository) ReplaceRelated(ctx context.Context, artistID uuid.UUID, related []RelatedArtistRequest) ([]RelatedArtist, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists bool
	err = tx.GetContext(ctx, &exists, `
		SELECT EXISTS (
			SELECT 1
			FROM artists
			WHERE id = $1
		)
	`, artistID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, common.ErrNotFound
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM related_artists
		WHERE artist_id = $1
	`, artistID); err != nil {
		return nil, common.MapPGError(err)
	}

	for _, item := range related {
		if item.RelatedArtistID == uuid.Nil || item.RelatedArtistID == artistID {
			return nil, common.ErrInvalidInput
		}

		source := item.Source
		if source == "" {
			source = "manual"
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO related_artists (
				artist_id,
				related_artist_id,
				score,
				source
			)
			VALUES ($1, $2, $3, $4)
		`,
			artistID,
			item.RelatedArtistID,
			item.Score,
			source,
		); err != nil {
			return nil, common.MapPGError(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return r.ListRelated(ctx, artistID, 50, 0)
}
