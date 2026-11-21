package media

import (
	"context"
	"database/sql"
	"io"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	platformstorage "music/internal/platform/storage"
)

// Repository fetches media asset metadata for public (unauthenticated) access.
type Repository struct {
	db    *sqlx.DB
	store platformstorage.Storage
}

func NewRepository(db *sqlx.DB, store platformstorage.Storage) *Repository {
	return &Repository{db: db, store: store}
}

// GetCoverByTrackID looks up the track's cover_media_id, then the matching
// media_assets row, returning the object key, MIME type and file size.
func (r *Repository) GetCoverByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	var objectKey string
	var mimeType *string
	var fileSize *int64

	err := r.db.QueryRowContext(ctx, `
		SELECT m.object_key, m.mime_type, m.file_size
		FROM tracks t
		JOIN media_assets m ON m.id = t.cover_media_id
		WHERE t.id = $1 AND t.is_public = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)

	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	return &MediaAsset{
		ObjectKey: objectKey,
		MimeType:  derefString(mimeType),
		FileSize:  derefInt64(fileSize),
	}, nil
}

// GetAudioByTrackID looks up the track's audio_media_id, then the matching
// media_assets row, returning the object key, MIME type and file size.
func (r *Repository) GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	var objectKey string
	var mimeType *string
	var fileSize *int64

	err := r.db.QueryRowContext(ctx, `
		SELECT m.object_key, m.mime_type, m.file_size
		FROM tracks t
		JOIN media_assets m ON m.id = t.audio_media_id
		WHERE t.id = $1 AND t.is_public = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)

	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}

	return &MediaAsset{
		ObjectKey: objectKey,
		MimeType:  derefString(mimeType),
		FileSize:  derefInt64(fileSize),
	}, nil
}

// GetMediaObject returns a read closer for the media object from storage.
func (r *Repository) GetMediaObject(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	exists, err := r.store.Exists(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sql.ErrNoRows
	}

	obj, err := r.store.GetObject(ctx, objectKey)
	if err != nil {
		return nil, err
	}

	return obj, nil
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt64(i *int64) int64 {
	if i == nil {
		return 0
	}
	return *i
}
