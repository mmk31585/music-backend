package home

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const (
	// MaxIDs is the maximum number of track IDs allowed in a batch lookup.
	MaxIDs = 50

	// Status values for tracks.status.
	StatusPublished = "published"
	StatusDraft     = "draft"
	StatusArchived  = "archived"
)

// ErrTooManyIDs is returned when the batch lookup exceeds MaxIDs.
var ErrTooManyIDs = errors.New("too many track IDs (max 50)")

// ErrInvalidID is returned when a track ID is not a valid UUID.
var ErrInvalidID = errors.New("invalid track ID")

// RepositoryInterface defines the data access contract for the home module.
type RepositoryInterface interface {
	Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error)
	PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error)
	BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error)
	NewReleases(ctx context.Context, limit int, cursorPublishedAt *time.Time, cursorID string, windowDays *int) ([]TrackCard, bool, error)
}

// Repository implements RepositoryInterface using sqlx.
type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

// Discoverable returns tracks matching the discoverable predicate, newest first.
func (r *Repository) Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	query := fmt.Sprintf(`
		SELECT
			t.id,
			t.title,
			t.artist_id,
			a.name AS artist_name,
			t.album_id,
			al.title AS album_title,
			m_cover.public_url AS cover_small,
			t.duration_seconds * 1000 AS duration_ms,
			t.published_at
		FROM tracks t
		LEFT JOIN artists a ON a.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
		WHERE %s
		ORDER BY t.published_at DESC, t.id DESC
		LIMIT ? OFFSET ?
	`, DiscoverableSQL)

	var cards []TrackCard
	err := r.db.SelectContext(ctx, &cards, r.db.Rebind(query), limit, offset)
	if err != nil {
		return nil, err
	}
	// DiscoverableSQL already guarantees playable status.
	for i := range cards {
		cards[i].Playable = true
	}
	return cards, nil
}

// PlayableBy returns tracks playable by the given user: discoverable OR owned.
func (r *Repository) PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrInvalidID
	}

	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	query := fmt.Sprintf(`
		SELECT
			t.id,
			t.title,
			t.artist_id,
			a.name AS artist_name,
			t.album_id,
			al.title AS album_title,
			m_cover.public_url AS cover_small,
			t.duration_seconds * 1000 AS duration_ms,
			t.published_at
		FROM tracks t
		LEFT JOIN artists a ON a.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
		WHERE %s
		ORDER BY t.published_at DESC, t.id DESC
		LIMIT ? OFFSET ?
	`, PlayableBySQL)

	var cards []TrackCard
	err = r.db.SelectContext(ctx, &cards, r.db.Rebind(query), uid, limit, offset)
	if err != nil {
		return nil, err
	}
	// PlayableBySQL guarantees every result is playable by the given user
	// (discoverable OR owned).
	for i := range cards {
		cards[i].Playable = true
	}
	return cards, nil
}

// BatchLookup returns per-ID lookup results. IDs are deduplicated and the
// result preserves request order. Unknown IDs get status "not_found",
// non-discoverable IDs get status "unavailable".
func (r *Repository) BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxIDs {
		return nil, ErrTooManyIDs
	}

	// Validate and deduplicate, preserving first-seen order.
	seen := make(map[string]struct{}, len(ids))
	uniqueIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			continue // skip malformed IDs; they'll appear as not_found
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}

	if len(uniqueIDs) == 0 {
		return nil, nil
	}

	// Build the IN clause.
	args := make([]any, len(uniqueIDs))
	idPlaceholders := make([]string, len(uniqueIDs))
	for i, id := range uniqueIDs {
		args[i] = id
		idPlaceholders[i] = fmt.Sprintf("$%d", i+1)
	}

	query := fmt.Sprintf(`
		SELECT
			t.id,
			t.title,
			t.artist_id,
			a.name AS artist_name,
			t.album_id,
			al.title AS album_title,
			m_cover.public_url AS cover_small,
			t.duration_seconds * 1000 AS duration_ms,
			t.published_at,
			t.status,
			t.is_public,
			t.deleted_at
		FROM tracks t
		LEFT JOIN artists a ON a.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
		WHERE t.id IN (%s)
	`, strings.Join(idPlaceholders, ", "))

	rows, err := r.db.QueryxContext(ctx, r.db.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Map found tracks by ID.
	found := make(map[string]*TrackCard, len(uniqueIDs))
	now := timeNow()
	for rows.Next() {
		var c TrackCard
		var status sql.NullString
		var isPublic sql.NullBool
		var deletedAt sql.NullTime
		if err := rows.Scan(
			&c.ID, &c.Title, &c.ArtistID, &c.ArtistName,
			&c.AlbumID, &c.AlbumTitle, &c.CoverSmall,
			&c.DurationMs, &c.PublishedAt,
			&status, &isPublic, &deletedAt,
		); err != nil {
			return nil, err
		}
		if status.String == StatusPublished && isPublic.Bool && !deletedAt.Valid &&
			c.PublishedAt != nil && !c.PublishedAt.After(now) {
			c.Playable = true
		}
		found[c.ID] = &c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Build results in request order.
	results := make([]LookupResult, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			results = append(results, LookupResult{ID: id, Status: "not_found", Reason: "empty id"})
			continue
		}
		card, ok := found[id]
		if !ok {
			results = append(results, LookupResult{ID: id, Status: "not_found", Reason: "track not found"})
			continue
		}
		if card.Playable {
			results = append(results, LookupResult{ID: id, Status: "ok", Card: card})
		} else {
			results = append(results, LookupResult{ID: id, Status: "unavailable", Reason: "track not discoverable", Card: card})
		}
	}
	return results, nil
}

// timeNow returns the current time. Extracted for testability.
var timeNow = time.Now

// newReleasesQuery is the base SELECT for new-releases keyset pagination.
// It uses the discoverable predicate plus an optional window_days filter.
// Keyset WHERE clause is appended by the caller.
const newReleasesQuery = `
	SELECT
		t.id,
		t.title,
		t.artist_id,
		a.name AS artist_name,
		t.album_id,
		al.title AS album_title,
		m_cover.public_url AS cover_small,
		t.duration_seconds * 1000 AS duration_ms,
		t.published_at
	FROM tracks t
	LEFT JOIN artists a ON a.id = t.artist_id
	LEFT JOIN albums al ON al.id = t.album_id
	LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
	WHERE %s
`

// NewReleases returns up to limit+1 discoverable tracks ordered by
// published_at DESC, id DESC (keyset pagination, no OFFSET).
// cursorPublishedAt/cursorID define the keyset boundary (exclusive).
// windowDays, when non-nil, restricts to tracks published within the last N days.
// Returns has_more=true if more than limit rows were fetched (last row dropped).
func (r *Repository) NewReleases(
	ctx context.Context,
	limit int,
	cursorPublishedAt *time.Time,
	cursorID string,
	windowDays *int,
) ([]TrackCard, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	// Build the WHERE clause: discoverable + optional window + keyset boundary.
	whereParts := []string{DiscoverableSQL}
	args := []any{}

	if windowDays != nil && *windowDays > 0 {
		whereParts = append(whereParts,
			fmt.Sprintf("t.published_at > NOW() - interval '%d days'", *windowDays))
	}

	// Keyset pagination: rows strictly before the cursor in DESC order.
	if cursorPublishedAt != nil && cursorID != "" {
		whereParts = append(whereParts,
			"(t.published_at < ? OR (t.published_at = ? AND t.id < ?))")
		args = append(args, cursorPublishedAt.Truncate(time.Microsecond), cursorID)
	}

	whereClause := strings.Join(whereParts, " AND ")
	query := fmt.Sprintf(newReleasesQuery, whereClause) +
		" ORDER BY t.published_at DESC, t.id DESC LIMIT ?"

	// Fetch limit+1 to detect has_more.
	fetchLimit := limit + 1

	allArgs := append(args, fetchLimit)

	var cards []TrackCard
	err := r.db.SelectContext(ctx, &cards, r.db.Rebind(query), allArgs...)
	if err != nil {
		return nil, false, err
	}

	hasMore := false
	if len(cards) > limit {
		hasMore = true
		cards = cards[:limit]
	}

	// DiscoverableSQL guarantees playable status.
	for i := range cards {
		cards[i].Playable = true
	}

	return cards, hasMore, nil
}
