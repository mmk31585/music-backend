package player

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
)

var ErrTrackNotFound = apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track not found", nil)

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{
		db: db,
	}
}

func (r *Repository) GetTrackForPlayback(ctx context.Context, id string) (*PlaybackTrack, error) {
	query := `
		SELECT t.id, t.title,
		       COALESCE(t.artist_id::text, '') AS artist_id,
		       COALESCE(ar.name, '') AS artist_name,
		       COALESCE(t.album_id::text, '') AS album_id,
		       al.title AS album_title,
		       COALESCE(t.audio_url, '') AS audio_url,  
		       COALESCE(t.cover_url, '') AS cover_url,
		       COALESCE(t.cover_key, al.cover_key, '') AS cover_key,
		       t.duration_seconds,
		       COALESCE(t.is_public, true) AS is_public,
		       t.created_at
		FROM tracks t
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		WHERE t.id = $1 AND t.deleted_at IS NULL
		LIMIT 1
	`

	var track PlaybackTrack

	err := r.db.QueryRowxContext(ctx, query, id).Scan(
		&track.ID,
		&track.Title,
		&track.ArtistID,
		&track.ArtistName,
		&track.AlbumID,
		&track.AlbumTitle,
		&track.AudioURL,
		&track.CoverURL,
		&track.CoverKey,
		&track.DurationSeconds,
		&track.IsPublic,
		&track.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTrackNotFound
		}

		return nil, err
	}

	return &track, nil
}

func (r *Repository) IncrementPlayCount(ctx context.Context, trackID string) error {
	query := `UPDATE tracks SET play_count = COALESCE(play_count, 0) + 1 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, trackID)
	return err
}

// UserHasTrackAccess checks if a user has access to a private track.
// Access is granted if the track is in the user's liked_tracks (library).
func (r *Repository) UserHasTrackAccess(ctx context.Context, userID, trackID string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM liked_tracks WHERE user_id = $1::uuid AND track_id = $2::uuid)`,
		userID, trackID,
	).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// RecordPlay atomically increments play_count and records the play in
// listening_history within a single transaction.
func (r *Repository) RecordPlay(ctx context.Context, trackID, userID string, duration int, completed bool) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE tracks SET play_count = COALESCE(play_count, 0) + 1 WHERE id = $1`,
		trackID,
	); err != nil {
		return err
	}

	trimmedUserID := strings.TrimSpace(userID)
	if _, err := uuid.Parse(trimmedUserID); err == nil {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO listening_history (user_id, track_id, duration, completed) VALUES ($1, $2, $3, $4)`,
			trimmedUserID, trackID, duration, completed,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}
