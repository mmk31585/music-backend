package home

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrInvalidCursor is returned when a cursor is malformed or tampered.
var ErrInvalidCursor = fmt.Errorf("invalid cursor")

// cursorPayload is the decoded contents of a base64 cursor.
type cursorPayload struct {
	PublishedAtUnixMicro int64
	ID                   string
}

// EncodeCursor produces an opaque base64 cursor from (published_at, id).
// Format: base64("<published_at_unix_micro>|<id>").
func EncodeCursor(publishedAt time.Time, id string) string {
	payload := fmt.Sprintf("%d|%s", publishedAt.UnixMicro(), id)
	return base64.URLEncoding.EncodeToString([]byte(payload))
}

// DecodeCursor decodes a base64 cursor back to (published_at, id).
// Returns ErrInvalidCursor if the cursor is malformed or tampered.
func DecodeCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.URLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return time.Time{}, "", ErrInvalidCursor
	}
	micro, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	id := parts[1]
	if _, err := uuid.Parse(id); err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	return time.UnixMicro(micro).UTC(), id, nil
}

// TrackCard is the shared, minimal track representation used by every Home
// section and the batch lookup endpoint. It never exposes storage keys,
// internal URLs, signed URLs, owner PII, or draft fields.
type TrackCard struct {
	ID          string     `json:"id" db:"id"`
	Title       string     `json:"title" db:"title"`
	ArtistID    *string    `json:"artist_id,omitempty" db:"artist_id"`
	ArtistName  *string    `json:"artist_name,omitempty" db:"artist_name"`
	AlbumID     *string    `json:"album_id,omitempty" db:"album_id"`
	AlbumTitle  *string    `json:"album_title,omitempty" db:"album_title"`
	CoverSmall  *string    `json:"cover_small,omitempty" db:"cover_small"`
	CoverMedium *string    `json:"cover_medium,omitempty" db:"cover_medium"`
	CoverLarge  *string    `json:"cover_large,omitempty" db:"cover_large"`
	DurationMs  *int       `json:"duration_ms,omitempty" db:"duration_ms"`
	PublishedAt *time.Time `json:"published_at,omitempty" db:"published_at"`
	Playable    bool       `json:"playable" db:"-"`
}

// LookupResult is the per-ID result of the batch lookup endpoint.
type LookupResult struct {
	ID     string     `json:"id"`
	Status string     `json:"status"` // ok | unavailable | not_found
	Card   *TrackCard `json:"card,omitempty"`
	Reason string     `json:"reason,omitempty"`
}

// DiscoverableSQL is the reusable WHERE clause for "discoverable" tracks:
// published status AND public visibility AND published_at <= now() AND not deleted.
// It is intentionally NOT a complete query — callers append it to their own SELECT.
// The `now()` check is runtime-evaluated, never embedded in an index predicate.
const DiscoverableSQL = `
t.status = 'published'
AND t.is_public = TRUE
AND t.published_at <= NOW()
AND t.deleted_at IS NULL
`

// PlayableBySQL extends DiscoverableSQL with an ownership OR clause:
// discoverable OR owned by the given user. The caller binds the userID parameter.
const PlayableBySQL = `
(t.status = 'published'
 AND t.is_public = TRUE
 AND t.published_at <= NOW()
 AND t.deleted_at IS NULL)
 OR (t.artist_id = ? AND t.deleted_at IS NULL)
`

// Compile-time UUID check.
var _ = uuid.Nil
