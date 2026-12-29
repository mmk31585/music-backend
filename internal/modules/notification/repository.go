package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jmoiron/sqlx"
)

var ErrNotFound = errors.New("not found")

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, in CreateNotificationInput) (*Notification, error) {
	payload := json.RawMessage(`{}`)
	if in.Payload != nil {
		b, err := json.Marshal(in.Payload)
		if err != nil {
			return nil, err
		}
		payload = b
	}

	var n Notification
	err := r.db.GetContext(ctx, &n, `
		INSERT INTO notifications (
			user_id,
			type,
			title,
			body,
			entity_type,
			entity_id,
			payload,
			is_read
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, FALSE)
		RETURNING
			id,
			user_id,
			type,
			title,
			body,
			entity_type,
			entity_id,
			payload,
			is_read,
			read_at,
			created_at
	`,
		in.UserID,
		in.Type,
		in.Title,
		in.Body,
		in.EntityType,
		in.EntityID,
		payload,
	)
	if err != nil {
		return nil, err
	}

	return &n, nil
}

func (r *Repository) CreateBulk(ctx context.Context, inputs []CreateNotificationInput) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	query := `
		INSERT INTO notifications (
			user_id,
			type,
			title,
			body,
			entity_type,
			entity_id,
			payload,
			is_read
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, FALSE)
	`

	for _, in := range inputs {
		payload := json.RawMessage(`{}`)
		if in.Payload != nil {
			b, err := json.Marshal(in.Payload)
			if err != nil {
				return err
			}
			payload = b
		}

		if _, err := tx.ExecContext(
			ctx,
			query,
			in.UserID,
			in.Type,
			in.Title,
			in.Body,
			in.EntityType,
			in.EntityID,
			payload,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *Repository) ListByUser(ctx context.Context, userID string, limit, offset int) ([]Notification, error) {
	var items []Notification

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			id,
			user_id,
			type,
			title,
			body,
			entity_type,
			entity_id,
			payload,
			is_read,
			read_at,
			created_at
		FROM notifications
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, userID, limit, offset)

	return items, err
}

func (r *Repository) CountUnreadByUser(ctx context.Context, userID string) (int, error) {
	var count int
	err := r.db.GetContext(ctx, &count, `
		SELECT COUNT(*)
		FROM notifications
		WHERE user_id = $1
		  AND is_read = FALSE
	`, userID)
	return count, err
}

func (r *Repository) MarkAsRead(ctx context.Context, userID, notificationID string) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE notifications
		SET
			is_read = TRUE,
			read_at = NOW()
		WHERE id = $1
		  AND user_id = $2
		  AND is_read = FALSE
	`, notificationID, userID)
	if err != nil {
		return err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		var exists bool
		err = r.db.GetContext(ctx, &exists, `
			SELECT EXISTS(
				SELECT 1 FROM notifications WHERE id = $1 AND user_id = $2
			)
		`, notificationID, userID)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
	}

	return nil
}

func (r *Repository) MarkAllAsRead(ctx context.Context, userID string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE notifications
		SET
			is_read = TRUE,
			read_at = NOW()
		WHERE user_id = $1
		  AND is_read = FALSE
	`, userID)
	return err
}

func (r *Repository) GetByID(ctx context.Context, userID, notificationID string) (*Notification, error) {
	var n Notification
	err := r.db.GetContext(ctx, &n, `
		SELECT
			id,
			user_id,
			type,
			title,
			body,
			entity_type,
			entity_id,
			payload,
			is_read,
			read_at,
			created_at
		FROM notifications
		WHERE id = $1
		  AND user_id = $2
	`, notificationID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (r *Repository) Delete(ctx context.Context, userID, notificationID string) error {
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM notifications
		WHERE id = $1
		  AND user_id = $2
	`, notificationID, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// NotifyArtistFollowersForTrack fans out a Persian "new_release" notification
// to every follower of the track's artist(s) in a single SQL INSERT...SELECT.
// Checks both artist_follows (follow module) and followed_artists (library module),
// and matches both track_artists join rows and tracks.artist_id.
func (r *Repository) NotifyArtistFollowersForTrack(ctx context.Context, trackID, trackTitle string) error {
	if trackID == "" {
		return nil
	}
	body := "اثر جدیدی از هنرمندی که دنبال می\u200cکنید منتشر شد."
	if trackTitle != "" {
		body = "«" + trackTitle + "» از هنرمندی که دنبال می\u200cکنید منتشر شد."
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO notifications (user_id, type, title, body, entity_type, entity_id, payload)
		SELECT DISTINCT followers.user_id, 'new_release', 'آهنگ جدید منتشر شد', $2, 'track', $1,
		       jsonb_build_object('trackId', $1, 'title', $3)
		FROM (
			SELECT user_id, artist_id FROM artist_follows
			UNION
			SELECT user_id, artist_id FROM followed_artists
		) followers
		JOIN (
			SELECT artist_id FROM track_artists WHERE track_id = $1::uuid
			UNION
			SELECT artist_id FROM tracks WHERE id = $1::uuid AND artist_id IS NOT NULL
		) ta ON ta.artist_id = followers.artist_id
	`, trackID, body, trackTitle)
	return err
}

// NotifyArtistFollowersForAlbum fans out a Persian "new_release" notification
// to every follower of the album's artist(s) in a single SQL INSERT...SELECT.
// Checks both artist_follows (follow module) and followed_artists (library module),
// and matches both album_artists join rows and albums.artist_id.
func (r *Repository) NotifyArtistFollowersForAlbum(ctx context.Context, albumID, albumTitle string) error {
	if albumID == "" {
		return nil
	}
	body := "آلبوم جدیدی از هنرمندی که دنبال می\u200cکنید منتشر شد."
	if albumTitle != "" {
		body = "آلبوم «" + albumTitle + "» از هنرمندی که دنبال می\u200cکنید منتشر شد."
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO notifications (user_id, type, title, body, entity_type, entity_id, payload)
		SELECT DISTINCT followers.user_id, 'new_release', 'آلبوم جدید منتشر شد', $2, 'album', $1,
		       jsonb_build_object('albumId', $1, 'title', $3)
		FROM (
			SELECT user_id, artist_id FROM artist_follows
			UNION
			SELECT user_id, artist_id FROM followed_artists
		) followers
		JOIN (
			SELECT artist_id FROM album_artists WHERE album_id = $1::uuid
			UNION
			SELECT artist_id FROM albums WHERE id = $1::uuid AND artist_id IS NOT NULL
		) aa ON aa.artist_id = followers.artist_id
	`, albumID, body, albumTitle)
	return err
}
