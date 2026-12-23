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
	CoverKey    *string    `json:"-" db:"cover_key"`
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
AND NULLIF(TRIM(t.audio_url), '') IS NOT NULL
`

// PlayableBySQL extends DiscoverableSQL with an ownership OR clause:
// discoverable OR owned by the given user. The caller binds the userID parameter.
const PlayableBySQL = `
(t.status = 'published'
 AND t.is_public = TRUE
 AND t.published_at <= NOW()
 AND t.deleted_at IS NULL
 AND NULLIF(TRIM(t.audio_url), '') IS NOT NULL)
 OR (t.artist_id = ? AND t.deleted_at IS NULL AND NULLIF(TRIM(t.audio_url), '') IS NOT NULL)
`

// Compile-time UUID check.
var _ = uuid.Nil

// FeaturedTrack is the DB model for a featured track campaign.
type FeaturedTrack struct {
	ID          string     `json:"id" db:"id"`
	TrackID     string     `json:"track_id" db:"track_id"`
	Title       *string    `json:"title,omitempty" db:"title"`
	Description *string    `json:"description,omitempty" db:"description"`
	Priority    int        `json:"priority" db:"priority"`
	Status      string     `json:"status" db:"status"`
	StartAt     *time.Time `json:"start_at" db:"start_at"`
	EndAt       *time.Time `json:"end_at" db:"end_at"`
	CreatedBy   *string    `json:"created_by,omitempty" db:"created_by"`
	UpdatedBy   *string    `json:"updated_by,omitempty" db:"updated_by"`
	CreatedAt   time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at" db:"updated_at"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty" db:"deleted_at"`
}

// FeaturedTrackResponse is the public API representation of a featured track.
// It embeds the TrackCard plus featured-specific metadata.
type FeaturedTrackResponse struct {
	Card       *TrackCard `json:"card"`
	FeaturedID string     `json:"featured_id"`
	Priority   int        `json:"priority"`
	Title      *string    `json:"title,omitempty"`
	StartAt    *time.Time `json:"start_at,omitempty"`
	EndAt      *time.Time `json:"end_at,omitempty"`
}

// FeaturedListResponse is the public response for GET /tracks/featured.
type FeaturedListResponse struct {
	Items      []FeaturedTrackResponse `json:"items"`
	HasMore    bool                    `json:"has_more"`
	NextCursor string                  `json:"next_cursor,omitempty"`
	Kind       string                  `json:"kind,omitempty"` // "featured" | "starter_picks" (T-H6)
}

// LivePredSQL is the reusable WHERE clause for "live" featured campaigns:
// status='published' AND start_at <= now() < end_at AND not deleted.
// It is intentionally NOT a complete query — callers append it to their own
// SELECT. The `now()` check is runtime-evaluated, never embedded in an index
// predicate.
const LivePredSQL = `
ft.status = 'published'
AND ft.start_at <= NOW()
AND ft.end_at > NOW()
AND ft.deleted_at IS NULL
`

// FeaturedStatus values.
const (
	FeaturedStatusDraft     = "draft"
	FeaturedStatusPublished = "published"
	FeaturedStatusDisabled  = "disabled"
)

// validation limits.
const (
	FeaturedTitleMaxRunes  = 120
	FeaturedDescMaxRunes   = 400
	FeaturedPriorityMin    = 0
	FeaturedPriorityMax    = 1000
	FeaturedDefaultLimit   = 5
	FeaturedMaxLimit       = 10
	FeaturedLiveCapDefault = 20 // max simultaneously live items
)

// NextBoundary returns the nearest future start_at or end_at among the given
// published featured tracks, relative to `now`. Used for cache TTL (T-H7).
// If no future boundary exists, returns the zero time.
func NextBoundary(now time.Time, items []FeaturedTrack) time.Time {
	var nearest time.Time
	for _, it := range items {
		if it.Status != FeaturedStatusPublished || it.DeletedAt != nil {
			continue
		}
		if it.StartAt != nil && it.StartAt.After(now) {
			if nearest.IsZero() || it.StartAt.Before(nearest) {
				nearest = *it.StartAt
			}
		}
		if it.EndAt != nil && it.EndAt.After(now) {
			if nearest.IsZero() || it.EndAt.Before(nearest) {
				nearest = *it.EndAt
			}
		}
	}
	return nearest
}

// runeCount returns the number of runes in s (Persian-safe).
func runeCount(s string) int {
	return len([]rune(s))
}

// Playback event types.
const (
	EventTypePlaybackStarted = "playback_started"
	EventTypeQualifiedPlay   = "qualified_play"
)

// AllEventTypes returns all valid event types.
var AllEventTypes = map[string]struct{}{
	EventTypePlaybackStarted: {},
	EventTypeQualifiedPlay:   {},
}

// ValidEventType returns true if et is a recognized event type.
func ValidEventType(et string) bool {
	_, ok := AllEventTypes[et]
	return ok
}

// PlaybackEventRequest is the payload for POST /playback/events.
type PlaybackEventRequest struct {
	PlaySessionID string  `json:"play_session_id" validate:"required"`
	TrackID       string  `json:"track_id" validate:"required"`
	EventType     string  `json:"event_type" validate:"required,oneof=playback_started qualified_play"`
	ListenedMs    *int    `json:"listened_ms,omitempty" validate:"omitempty,gte=0"`
	AnonymousID   *string `json:"anonymous_id,omitempty"`
}

// PlaybackEventResponse is the response for POST /playback/events.
type PlaybackEventResponse struct {
	Status  string `json:"status"` // accepted | duplicate | rejected
	EventID string `json:"event_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// ListeningEvent is the DB model for a listening event.
type ListeningEvent struct {
	ID            string     `json:"id" db:"id"`
	PlaySessionID string     `json:"play_session_id" db:"play_session_id"`
	UserID        *string    `json:"user_id,omitempty" db:"user_id"`
	AnonymousID   *string    `json:"anonymous_id,omitempty" db:"anonymous_id"`
	TrackID       string     `json:"track_id" db:"track_id"`
	EventType     string     `json:"event_type" db:"event_type"`
	OccurredAt    *time.Time `json:"occurred_at" db:"occurred_at"`
	ListenedMs    *int       `json:"listened_ms,omitempty" db:"listened_ms"`
	CreatedAt     *time.Time `json:"created_at,omitempty" db:"created_at"`
}

// UserRecentTrack is the DB model for a user's recent track.
type UserRecentTrack struct {
	UserID       string     `json:"user_id" db:"user_id"`
	TrackID      string     `json:"track_id" db:"track_id"`
	LastPlayedAt *time.Time `json:"last_played_at" db:"last_played_at"`
}

// PlaybackEventConfig holds playback event configuration.
type PlaybackEventConfig struct {
	// QualifiedPlayThresholdSeconds is the minimum elapsed time (seconds)
	// before a qualified_play is accepted.
	QualifiedPlayThresholdSeconds int `default:"30"`
	// QualifiedPlayToleranceSeconds is the tolerance window (seconds)
	// before the threshold.
	QualifiedPlayToleranceSeconds int `default:"2"`
	// QualifiedPlayMinDurationPercent is the minimum duration percentage
	// for tracks under 60 seconds.
	QualifiedPlayMinDurationPercent int `default:"50"`
	// ShortTrackThresholdSeconds is the duration below which the
	// percentage-based rule applies instead of the fixed threshold.
	ShortTrackThresholdSeconds int `default:"60"`
	// RateLimitEventsPerMinute is the max events per minute per key.
	RateLimitEventsPerMinute int `default:"60"`
	// ListeningEventsRetentionDays is the retention window for raw events.
	ListeningEventsRetentionDays int `default:"90"`
}

// DefaultPlaybackEventConfig returns the default config.
func DefaultPlaybackEventConfig() PlaybackEventConfig {
	return PlaybackEventConfig{
		QualifiedPlayThresholdSeconds: 30,
		QualifiedPlayToleranceSeconds: 2,
		QualifiedPlayMinDurationPercent: 50,
		ShortTrackThresholdSeconds:    60,
		RateLimitEventsPerMinute:      60,
		ListeningEventsRetentionDays:  90,
	}
}

// Compile-time checks.
var _ = time.Time{}
