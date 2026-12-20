package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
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
		FROM media_assets m
		JOIN tracks t ON t.id = m.track_id
		WHERE m.track_id = $1 AND m.media_type = 'image' AND m.deleted_at IS NULL
		  AND COALESCE(t.is_public, true) = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)

	if err == nil {
		return &MediaAsset{
			ObjectKey: objectKey,
			MimeType:  derefString(mimeType),
			FileSize:  derefInt64(fileSize),
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// Fall back to tracks.cover_url when no media_assets row exists.
	err = r.db.QueryRowContext(ctx, `
		SELECT t.cover_url, NULL::text, NULL::bigint
		FROM tracks t
		WHERE t.id = $1 AND t.cover_url IS NOT NULL AND t.cover_url != ''
		  AND COALESCE(t.is_public, true) = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)
	if err != nil {
		return nil, err
	}

	objectKey = normalizeAudioKey(objectKey)
	if objectKey == "" {
		return nil, sql.ErrNoRows
	}

	return &MediaAsset{
		ObjectKey: objectKey,
		MimeType:  "",
		FileSize:  0,
	}, nil
}

// GetAudioByTrackID looks up the track's audio_media_id, then the matching
// media_assets row, returning the object key, MIME type and file size.
// Falls back to tracks.audio_url (legacy ingestion stores the object key there
// instead of creating a media_assets row).
func (r *Repository) GetAudioByTrackID(ctx context.Context, trackID uuid.UUID) (*MediaAsset, error) {
	var objectKey string
	var mimeType *string
	var fileSize *int64

	err := r.db.QueryRowContext(ctx, `
		SELECT m.object_key, m.mime_type, m.file_size
		FROM media_assets m
		JOIN tracks t ON t.id = m.track_id
		WHERE m.track_id = $1 AND m.media_type = 'audio' AND m.deleted_at IS NULL
		  AND COALESCE(t.is_public, true) = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)

	if err == nil {
		return &MediaAsset{
			ObjectKey: objectKey,
			MimeType:  derefString(mimeType),
			FileSize:  derefInt64(fileSize),
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// Fall back to tracks.audio_url (legacy ingestion path).
	err = r.db.QueryRowContext(ctx, `
		SELECT t.audio_url, NULL::text, NULL::bigint
		FROM tracks t
		WHERE t.id = $1 AND t.audio_url IS NOT NULL AND t.audio_url != ''
		  AND COALESCE(t.is_public, true) = TRUE
	`, trackID).Scan(&objectKey, &mimeType, &fileSize)
	if err != nil {
		return nil, err
	}

	// Normalize audio_url to storage key (same as player.ResolveAudioStorageKey).
	objectKey = normalizeAudioKey(objectKey)

	return &MediaAsset{
		ObjectKey: objectKey,
		MimeType:  "",
		FileSize:  0,
	}, nil
}

// normalizeAudioKey converts a stored audio_url into a storage key, mirroring
// player.ResolveAudioStorageKey. Handles bare paths, absolute paths, and URLs.
func normalizeAudioKey(audioURL string) string {
	audioURL = strings.TrimSpace(audioURL)
	if audioURL == "" {
		return ""
	}

	isURL := false
	if parsedURL, err := url.Parse(audioURL); err == nil && parsedURL.Scheme != "" {
		audioURL = parsedURL.Path
		isURL = true
	}

	audioURL = strings.ReplaceAll(audioURL, "\\", "/")
	audioURL = strings.TrimSpace(audioURL)
	audioURL = strings.TrimPrefix(audioURL, "/")

	// Match known storage key prefixes (stripping any leading path-style bucket or wrapper prefix).
	if !strings.Contains("/"+audioURL+"/", "/../") {
		keyPrefixes := []string{
			"catalog-audio/",
			"catalog-covers/",
			"ingestion-audio/",
			"track-covers/",
			"track-audio/",
		}
		wrapperPrefixes := []string{
			"uploads/",
			"media/",
		}

		matched := false
		withSlash := "/" + audioURL
		for _, p := range keyPrefixes {
			if strings.HasPrefix(audioURL, p) {
				matched = true
				break
			}
			if idx := strings.Index(withSlash, "/"+p); idx >= 0 {
				audioURL = withSlash[idx+1:]
				matched = true
				break
			}
		}
		if !matched {
			for _, p := range wrapperPrefixes {
				if idx := strings.Index(withSlash, "/"+p); idx >= 0 {
					audioURL = withSlash[idx+len("/"+p):]
					matched = true
					break
				}
			}
		}
		if !matched && isURL {
			if _, rest, ok := strings.Cut(audioURL, "/"); ok && rest != "" {
				audioURL = rest
			}
		}
	}

	if audioURL == "" {
		return ""
	}

	cleanKey := filepath.Clean(audioURL)
	cleanKey = strings.ReplaceAll(cleanKey, "\\", "/")

	if cleanKey == "." ||
		strings.HasPrefix(cleanKey, "../") ||
		strings.Contains(cleanKey, "/../") {
		return ""
	}

	return cleanKey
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
