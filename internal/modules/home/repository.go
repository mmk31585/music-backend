package home

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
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
	Popular(ctx context.Context, limit int) ([]TrackCard, error)
	CreateFeatured(ctx context.Context, ft FeaturedTrack) (FeaturedTrack, error)
	ListFeaturedAdmin(ctx context.Context, limit, offset int, statusFilter, liveFilter, expiredFilter string) ([]FeaturedTrack, int, error)
	GetFeaturedByID(ctx context.Context, id string) (FeaturedTrack, error)
	UpdateFeatured(ctx context.Context, id string, updates map[string]any) (FeaturedTrack, error)
	DeleteFeatured(ctx context.Context, id string) (bool, error)
	ListLiveFeaturedForPublic(ctx context.Context, limit int, cursorKey string) ([]FeaturedTrack, bool, string, error)
	NextBoundary(ctx context.Context) (time.Time, error)
	CountLiveFeatured(ctx context.Context) (int, error)
	InsertListeningEvent(ctx context.Context, le ListeningEvent) (string, bool, error)
	UpsertUserRecentTrack(ctx context.Context, userID, trackID string) error
	GetUserRecentTracks(ctx context.Context, userID string, limit int, cursorLastPlayedAt *time.Time, cursorTrackID string) ([]TrackCard, bool, string, error)
	GetStartedEvent(ctx context.Context, playSessionID string) (*ListeningEvent, error)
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
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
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
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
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
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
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
	defer func() { _ = rows.Close() }()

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
		COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
		COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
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
		ts := cursorPublishedAt.Truncate(time.Microsecond)
		whereParts = append(whereParts,
			"(t.published_at < ? OR (t.published_at = ? AND t.id < ?))")
		args = append(args, ts, ts, cursorID)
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

// Popular returns popular tracks for the home section.
func (r *Repository) Popular(ctx context.Context, limit int) ([]TrackCard, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	var cards []TrackCard
	query := fmt.Sprintf(`
		SELECT
			t.id,
			t.title,
			t.artist_id,
			a.name AS artist_name,
			t.album_id,
			al.title AS album_title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.duration_seconds * 1000 AS duration_ms,
			t.published_at
		FROM tracks t
		LEFT JOIN artists a ON a.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
		WHERE %s
		ORDER BY t.play_count DESC, t.id DESC
		LIMIT $1
	`, DiscoverableSQL)
	err := r.db.SelectContext(ctx, &cards, query, limit)
	if err != nil {
		return nil, err
	}
	// DiscoverableSQL guarantees playable status.
	for i := range cards {
		cards[i].Playable = true
	}
	return cards, nil
}

// CreateFeatured inserts a new featured track campaign.
func (r *Repository) CreateFeatured(ctx context.Context, ft FeaturedTrack) (FeaturedTrack, error) {
	query := `
		INSERT INTO featured_tracks (id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW(), NOW())
		RETURNING id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at, deleted_at
	`
	var created FeaturedTrack
	err := r.db.QueryRowContext(ctx, r.db.Rebind(query),
		ft.ID, ft.TrackID, ft.Title, ft.Description, ft.Priority, ft.Status, ft.StartAt, ft.EndAt, ft.CreatedBy, ft.UpdatedBy,
	).Scan(
		&created.ID, &created.TrackID, &created.Title, &created.Description, &created.Priority, &created.Status,
		&created.StartAt, &created.EndAt, &created.CreatedBy, &created.UpdatedBy, &created.CreatedAt, &created.UpdatedAt, &created.DeletedAt,
	)
	if err != nil {
		return FeaturedTrack{}, err
	}
	return created, nil
}

// ListFeaturedAdmin returns paginated featured tracks for admin listing.
// statusFilter, liveFilter, expiredFilter are optional filters applied on top
// of the base query (deleted_at IS NULL).
func (r *Repository) ListFeaturedAdmin(ctx context.Context, limit, offset int, statusFilter, liveFilter, expiredFilter string) ([]FeaturedTrack, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	whereParts := []string{"ft.deleted_at IS NULL"}
	args := []any{}
	argIdx := 1

	if statusFilter != "" {
		whereParts = append(whereParts, fmt.Sprintf("ft.status = $%d", argIdx))
		args = append(args, statusFilter)
		argIdx++
	}
	if liveFilter == "true" {
		whereParts = append(whereParts, fmt.Sprintf(
			"ft.status = 'published' AND ft.start_at <= $%d AND ft.end_at > $%d", argIdx, argIdx+1))
		args = append(args, time.Now(), time.Now())
		argIdx += 2
	}
	if expiredFilter == "true" {
		whereParts = append(whereParts, fmt.Sprintf("ft.end_at <= $%d", argIdx))
		args = append(args, time.Now())
		argIdx++
	}

	whereClause := strings.Join(whereParts, " AND ")
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM featured_tracks ft WHERE %s", whereClause)
	var total int
	if err := r.db.QueryRowContext(ctx, r.db.Rebind(countQuery), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := fmt.Sprintf(`
		SELECT ft.id, ft.track_id, ft.title, ft.description, ft.priority, ft.status, ft.start_at, ft.end_at, ft.created_by, ft.updated_by, ft.created_at, ft.updated_at, ft.deleted_at
		FROM featured_tracks ft
		WHERE %s
		ORDER BY ft.created_at DESC, ft.id DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)
	args = append(args, limit, offset)

	rows, err := r.db.QueryxContext(ctx, r.db.Rebind(query), args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	var items []FeaturedTrack
	for rows.Next() {
		var ft FeaturedTrack
		if err := rows.Scan(
			&ft.ID, &ft.TrackID, &ft.Title, &ft.Description, &ft.Priority, &ft.Status,
			&ft.StartAt, &ft.EndAt, &ft.CreatedBy, &ft.UpdatedBy,
			&ft.CreatedAt, &ft.UpdatedAt, &ft.DeletedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, ft)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetFeaturedByID returns a featured track by ID (excluding soft-deleted).
func (r *Repository) GetFeaturedByID(ctx context.Context, id string) (FeaturedTrack, error) {
	query := `
		SELECT id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at, deleted_at
		FROM featured_tracks
		WHERE id = $1 AND deleted_at IS NULL
	`
	var ft FeaturedTrack
	err := r.db.QueryRowContext(ctx, r.db.Rebind(query), id).Scan(
		&ft.ID, &ft.TrackID, &ft.Title, &ft.Description, &ft.Priority, &ft.Status,
		&ft.StartAt, &ft.EndAt, &ft.CreatedBy, &ft.UpdatedBy,
		&ft.CreatedAt, &ft.UpdatedAt, &ft.DeletedAt,
	)
	if err != nil {
		return FeaturedTrack{}, err
	}
	return ft, nil
}

// UpdateFeatured applies partial updates to a featured track.
func (r *Repository) UpdateFeatured(ctx context.Context, id string, updates map[string]any) (FeaturedTrack, error) {
	if len(updates) == 0 {
		return r.GetFeaturedByID(ctx, id)
	}
	updates["updated_at"] = time.Now().UTC()

	setParts := []string{}
	args := []any{}
	argIdx := 1
	for k, v := range updates {
		setParts = append(setParts, fmt.Sprintf("%s = $%d", k, argIdx))
		args = append(args, v)
		argIdx++
	}
	args = append(args, id)

	query := fmt.Sprintf(`
		UPDATE featured_tracks
		SET %s
		WHERE id = $%d AND deleted_at IS NULL
		RETURNING id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at, deleted_at
	`, strings.Join(setParts, ", "), argIdx)

	var updated FeaturedTrack
	err := r.db.QueryRowContext(ctx, r.db.Rebind(query), args...).Scan(
		&updated.ID, &updated.TrackID, &updated.Title, &updated.Description, &updated.Priority, &updated.Status,
		&updated.StartAt, &updated.EndAt, &updated.CreatedBy, &updated.UpdatedBy,
		&updated.CreatedAt, &updated.UpdatedAt, &updated.DeletedAt,
	)
	if err != nil {
		return FeaturedTrack{}, err
	}
	return updated, nil
}

// DeleteFeatured soft-deletes a featured track.
func (r *Repository) DeleteFeatured(ctx context.Context, id string) (bool, error) {
	result, err := r.db.ExecContext(ctx, r.db.Rebind(`
		UPDATE featured_tracks
		SET deleted_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`), id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ListLiveFeaturedForPublic returns live featured campaigns joined with
// discoverable tracks, ordered by priority ASC, start_at DESC, id DESC
// (keyset pagination). Unplayable tracks are skipped without backfilling.
// cursorKey encodes (priority, start_at_micro, id) from the last item of the
// previous page.
func (r *Repository) ListLiveFeaturedForPublic(ctx context.Context, limit int, cursorKey string) ([]FeaturedTrack, bool, string, error) {
	if limit <= 0 {
		limit = FeaturedDefaultLimit
	}
	if limit > FeaturedMaxLimit {
		limit = FeaturedMaxLimit
	}
	fetchLimit := limit + 1

	whereParts := []string{LivePredSQL, DiscoverableSQL}
	args := []any{}
	argIdx := 1

	// Keyset pagination: rows strictly after the cursor in (priority ASC,
	// start_at DESC, id DESC) order.
	if cursorKey != "" {
		parts := strings.Split(cursorKey, "|")
		if len(parts) == 3 {
			priority, err := strconv.Atoi(parts[0])
			if err == nil {
				startAtMicro, err := strconv.ParseInt(parts[1], 10, 64)
				if err == nil {
					whereParts = append(whereParts, fmt.Sprintf(
						"(ft.priority > $%d OR (ft.priority = $%d AND ft.start_at < $%d) OR (ft.priority = $%d AND ft.start_at = $%d AND ft.id < $%d))",
						argIdx, argIdx+1, argIdx+2, argIdx+3, argIdx+4, argIdx+5,
					))
					args = append(args, priority, priority, time.UnixMicro(startAtMicro).UTC(), priority, time.UnixMicro(startAtMicro).UTC(), parts[2])
					argIdx += 6
				}
			}
		}
	}

	whereClause := strings.Join(whereParts, " AND ")
	query := fmt.Sprintf(`
		SELECT ft.id, ft.track_id, ft.title, ft.description, ft.priority, ft.status, ft.start_at, ft.end_at, ft.created_by, ft.updated_by, ft.created_at, ft.updated_at, ft.deleted_at
		FROM featured_tracks ft
		INNER JOIN tracks t ON t.id = ft.track_id
		WHERE %s
		ORDER BY ft.priority ASC, ft.start_at DESC, ft.id DESC
		LIMIT $%d
	`, whereClause, argIdx)
	args = append(args, fetchLimit)

	var items []FeaturedTrack
	err := r.db.SelectContext(ctx, &items, r.db.Rebind(query), args...)
	if err != nil {
		return nil, false, "", err
	}

	hasMore := false
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
	}

	// Dedupe by track_id (should not happen due to exclusion constraint, but
	// be defensive).
	seen := make(map[string]struct{}, len(items))
	deduped := make([]FeaturedTrack, 0, len(items))
	for _, it := range items {
		if _, ok := seen[it.TrackID]; ok {
			continue
		}
		seen[it.TrackID] = struct{}{}
		deduped = append(deduped, it)
	}

	// Build next_cursor from the last item.
	nextCursor := ""
	if hasMore && len(deduped) > 0 {
		last := deduped[len(deduped)-1]
		var startAtMicro int64
		if last.StartAt != nil {
			startAtMicro = last.StartAt.UnixMicro()
		}
		nextCursor = fmt.Sprintf("%d|%d|%s", last.Priority, startAtMicro, last.ID)
	}

	return deduped, hasMore, nextCursor, nil
}

// NextBoundary returns the nearest future start_at or end_at among published
// featured tracks (not soft-deleted), relative to the server's NOW().
func (r *Repository) NextBoundary(ctx context.Context) (time.Time, error) {
	var nearest time.Time
	err := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT MIN(b) FROM (
			SELECT start_at AS b FROM featured_tracks
			WHERE status = 'published' AND deleted_at IS NULL AND start_at > NOW()
			UNION ALL
			SELECT end_at AS b FROM featured_tracks
			WHERE status = 'published' AND deleted_at IS NULL AND end_at > NOW()
		) sub
	`)).Scan(&nearest)
	if err != nil {
		return time.Time{}, err
	}
	return nearest, nil
}

// CountLiveFeatured returns the number of currently live featured campaigns.
func (r *Repository) CountLiveFeatured(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT COUNT(*) FROM featured_tracks
		WHERE status = 'published' AND deleted_at IS NULL
		  AND start_at <= NOW() AND end_at > NOW()
	`)).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// GetStartedEvent returns the playback_started event for a given session.
func (r *Repository) GetStartedEvent(ctx context.Context, playSessionID string) (*ListeningEvent, error) {
	var le ListeningEvent
	err := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT id, play_session_id, user_id, anonymous_id, track_id, event_type, occurred_at, listened_ms, created_at
		FROM listening_events
		WHERE play_session_id = $1 AND event_type = $2
		LIMIT 1
	`), playSessionID, EventTypePlaybackStarted).Scan(
		&le.ID, &le.PlaySessionID, &le.UserID, &le.AnonymousID, &le.TrackID, &le.EventType, &le.OccurredAt, &le.ListenedMs, &le.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &le, nil
}

// InsertListeningEvent inserts a listening event. Returns the event ID and
// whether the event was newly inserted (true) or already existed (false,
// idempotent duplicate).
func (r *Repository) InsertListeningEvent(ctx context.Context, le ListeningEvent) (string, bool, error) {
	result, err := r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO listening_events (id, play_session_id, user_id, anonymous_id, track_id, event_type, occurred_at, listened_ms, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW(), $7, NOW())
		ON CONFLICT (play_session_id, event_type) DO NOTHING
	`), le.ID, le.PlaySessionID, le.UserID, le.AnonymousID, le.TrackID, le.EventType, le.ListenedMs)
	if err != nil {
		return "", false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if n == 0 {
		// Conflict: event already existed (idempotent duplicate).
		return "", false, nil
	}
	return le.ID, true, nil
}

// UpsertUserRecentTrack upserts a user's recent track entry.
func (r *Repository) UpsertUserRecentTrack(ctx context.Context, userID, trackID string) error {
	_, err := r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO user_recent_tracks (user_id, track_id, last_played_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id, track_id) DO UPDATE SET last_played_at = NOW()
	`), userID, trackID)
	return err
}

// GetUserRecentTracks returns paginated recent tracks for a user, joined with
// discoverable tracks. Unplayable tracks are skipped but pagination continues.
// cursorLastPlayedAt/cursorTrackID define the keyset boundary.
func (r *Repository) GetUserRecentTracks(
	ctx context.Context,
	userID string,
	limit int,
	cursorLastPlayedAt *time.Time,
	cursorTrackID string,
) ([]TrackCard, bool, string, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	fetchLimit := limit + 1

	whereParts := []string{DiscoverableSQL, "urt.user_id = $1"}
	args := []any{userID}
	argIdx := 2

	// Keyset pagination: rows strictly before the cursor in (last_played_at DESC, track_id DESC).
	if cursorLastPlayedAt != nil && cursorTrackID != "" {
		ts := cursorLastPlayedAt.Truncate(time.Microsecond)
		whereParts = append(whereParts, fmt.Sprintf(
			"(urt.last_played_at < $%d OR (urt.last_played_at = $%d AND urt.track_id < $%d))",
			argIdx, argIdx+1, argIdx+2,
		))
		args = append(args, ts, ts, cursorTrackID)
		argIdx += 3
	}

	whereClause := strings.Join(whereParts, " AND ")
	query := fmt.Sprintf(`
		SELECT
			t.id,
			t.title,
			t.artist_id,
			a.name AS artist_name,
			t.album_id,
			al.title AS album_title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, ''), m_cover.public_url) AS cover_small,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.duration_seconds * 1000 AS duration_ms,
			t.published_at
		FROM user_recent_tracks urt
		INNER JOIN tracks t ON t.id = urt.track_id
		LEFT JOIN artists a ON a.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN media_assets m_cover ON m_cover.id = t.cover_asset_id
		WHERE %s
		ORDER BY urt.last_played_at DESC, urt.track_id DESC
		LIMIT $%d
	`, whereClause, argIdx)
	args = append(args, fetchLimit)

	var cards []TrackCard
	err := r.db.SelectContext(ctx, &cards, r.db.Rebind(query), args...)
	if err != nil {
		return nil, false, "", err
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

	// Build next_cursor from the last item.
	nextCursor := ""
	if hasMore && len(cards) > 0 && cards[len(cards)-1].PublishedAt != nil {
		nextCursor = EncodeCursor(*cards[len(cards)-1].PublishedAt, cards[len(cards)-1].ID)
	}

	return cards, hasMore, nextCursor, nil
}

// timeNow returns the current time. Extracted for testability.
var timeNow = time.Now
