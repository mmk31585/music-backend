package home

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// setupMockRepo creates a sqlmock database and repository.
func setupMockRepoNR(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock, *Repository) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	sqlxDB := sqlx.NewDb(db, "pgx")
	t.Cleanup(func() { _ = db.Close() })
	return sqlxDB, mock, NewRepository(sqlxDB)
}

// newTestTrackNR creates a TrackCard with given published_at and id.
func newTestTrackNR(id string, title string, publishedAt time.Time) TrackCard {
	return TrackCard{
		ID:          id,
		Title:       title,
		PublishedAt: &publishedAt,
		Playable:    true,
		ArtistName:  strPtrNR("Artist"),
		DurationMs:  intPtrNR(240000),
		CoverSmall:  strPtrNR("https://example.com/cover.jpg"),
	}
}

func strPtrNR(s string) *string { return &s }
func intPtrNR(i int) *int       { return &i }

// rowsForTracksNR builds sqlmock rows for the new-releases SELECT column list.
func rowsForTracksNR(tracks ...TrackCard) *sqlmock.Rows {
	cols := []string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	}
	rows := sqlmock.NewRows(cols)
	for _, t := range tracks {
		var artistID, albumID, albumTitle *string
		var coverSmall sql.NullString
		var durationMs sql.NullInt64
		var publishedAt sql.NullTime
		if t.CoverSmall != nil {
			coverSmall = sql.NullString{String: *t.CoverSmall, Valid: true}
		}
		if t.DurationMs != nil {
			durationMs = sql.NullInt64{Int64: int64(*t.DurationMs), Valid: true}
		}
		if t.PublishedAt != nil {
			publishedAt = sql.NullTime{Time: *t.PublishedAt, Valid: true}
		}
		rows.AddRow(
			t.ID, t.Title, artistID, t.ArtistName, albumID, albumTitle,
			coverSmall, durationMs, publishedAt,
		)
	}
	return rows
}

func TestNewReleasesOrdering(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Rows must be added in ORDER BY order: published_at DESC, id DESC
	tracks := []TrackCard{
		newTestTrackNR("id-1", "Track 1", base),
		newTestTrackNR("id-2", "Track 2", base.Add(-30*time.Minute)),
		newTestTrackNR("id-3", "Track 3", base.Add(-time.Hour)),
	}

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rowsForTracksNR(tracks...))

	cards, hasMore, err := repo.NewReleases(context.Background(), 20, nil, "", nil)
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Len(t, cards, 3)

	assert.Equal(t, "id-1", cards[0].ID)
	assert.Equal(t, "id-2", cards[1].ID)
	assert.Equal(t, "id-3", cards[2].ID)
}

func TestNewReleasesLimitClamping(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	rows := rowsForTracksNR()

	// limit=0 → clamped to 20, fetched as 21
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rows)
	cards, _, err := repo.NewReleases(context.Background(), 0, nil, "", nil)
	require.NoError(t, err)
	assert.Empty(t, cards)

	// limit=-1 → clamped to 20, fetched as 21
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rows)
	cards, _, err = repo.NewReleases(context.Background(), -1, nil, "", nil)
	require.NoError(t, err)
	assert.Empty(t, cards)

	// limit=9999 → clamped to 50, fetched as 51
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(51).
		WillReturnRows(rows)
	cards, _, err = repo.NewReleases(context.Background(), 9999, nil, "", nil)
	require.NoError(t, err)
	assert.Empty(t, cards)
}

func TestNewReleasesHasMoreAndCursor(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// 21 tracks: one more than limit (20), so has_more=true.
	tracks := make([]TrackCard, 21)
	for i := 0; i < 21; i++ {
		tracks[i] = newTestTrackNR(
			fmt.Sprintf("id-%02d", i),
			fmt.Sprintf("Track %02d", i),
			base.Add(-time.Duration(i)*time.Minute),
		)
	}

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rowsForTracksNR(tracks...))

	cards, hasMore, err := repo.NewReleases(context.Background(), 20, nil, "", nil)
	require.NoError(t, err)
	assert.True(t, hasMore)
	assert.Len(t, cards, 20)

	last := cards[len(cards)-1]
	nextCursor := EncodeCursor(*last.PublishedAt, last.ID)

	// Page 2: cursor after last item.
	page2Tracks := []TrackCard{
		newTestTrackNR("id-20", "Track 20", base.Add(-20*time.Minute)),
	}
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(*last.PublishedAt, *last.PublishedAt, last.ID, 21).
		WillReturnRows(rowsForTracksNR(page2Tracks...))

	cards2, hasMore2, err := repo.NewReleases(context.Background(), 20, last.PublishedAt, last.ID, nil)
	require.NoError(t, err)
	assert.False(t, hasMore2)
	assert.Len(t, cards2, 1)
	assert.Equal(t, "id-20", cards2[0].ID)
	assert.Equal(t, nextCursor, EncodeCursor(*last.PublishedAt, last.ID))
}

func TestNewReleasesTiesAcrossPageBoundary(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	sameTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	tracks := []TrackCard{
		newTestTrackNR("id-e", "Track E", sameTime),
		newTestTrackNR("id-d", "Track D", sameTime),
		newTestTrackNR("id-c", "Track C", sameTime),
		newTestTrackNR("id-b", "Track B", sameTime),
		newTestTrackNR("id-a", "Track A", sameTime),
	}

	// Page 1: limit 3 → id-e, id-d, id-c (+1 for has_more check = id-b)
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(4).
		WillReturnRows(rowsForTracksNR(tracks[0], tracks[1], tracks[2], tracks[3]))

	cards1, hasMore1, err := repo.NewReleases(context.Background(), 3, nil, "", nil)
	require.NoError(t, err)
	assert.True(t, hasMore1)
	assert.Len(t, cards1, 3)
	assert.Equal(t, "id-e", cards1[0].ID)
	assert.Equal(t, "id-d", cards1[1].ID)
	assert.Equal(t, "id-c", cards1[2].ID)

	// Page 2: cursor after id-c → id-b, id-a (no dup, no skip)
	last := cards1[len(cards1)-1]
	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(sameTime, sameTime, last.ID, 4).
		WillReturnRows(rowsForTracksNR(tracks[4]))

	cards2, hasMore2, err := repo.NewReleases(context.Background(), 3, last.PublishedAt, last.ID, nil)
	require.NoError(t, err)
	assert.False(t, hasMore2)
	assert.Len(t, cards2, 1)
	assert.Equal(t, "id-a", cards2[0].ID)
}

func TestNewReleasesWindowDays(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	windowDays := 7
	inWindow := newTestTrackNR("id-in", "In Window", time.Now().Add(-time.Hour))

	mock.ExpectQuery(regexp.QuoteMeta(`t.published_at > NOW() - interval '7 days'`)).
		WithArgs(21).
		WillReturnRows(rowsForTracksNR(inWindow))

	cards, _, err := repo.NewReleases(context.Background(), 20, nil, "", &windowDays)
	require.NoError(t, err)
	require.Len(t, cards, 1)
	assert.Equal(t, "id-in", cards[0].ID)
}

func TestNewReleasesEmptyCatalog(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	})

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rows)

	cards, hasMore, err := repo.NewReleases(context.Background(), 20, nil, "", nil)
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Empty(t, cards)
}

func TestNewReleasesDBError(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnError(sql.ErrConnDone)

	_, _, err := repo.NewReleases(context.Background(), 20, nil, "", nil)
	assert.Error(t, err)
}

func TestEncodeDecodeCursorRoundTrip(t *testing.T) {
	// Use microsecond precision since EncodeCursor stores unix microseconds.
	t1 := time.Date(2026, 1, 15, 10, 30, 0, 123000, time.UTC)
	id := uuid.New().String()

	cursor := EncodeCursor(t1, id)
	assert.NotEmpty(t, cursor)

	decodedAt, decodedID, err := DecodeCursor(cursor)
	require.NoError(t, err)
	assert.Equal(t, t1, decodedAt)
	assert.Equal(t, id, decodedID)
}

func TestDecodeCursorInvalid(t *testing.T) {
	// Not valid base64
	_, _, err := DecodeCursor("!!!not-base64!!!")
	assert.ErrorIs(t, err, ErrInvalidCursor)

	// Valid base64 but no pipe separator
	noPipe := base64.URLEncoding.EncodeToString([]byte("1234567890"))
	_, _, err = DecodeCursor(noPipe)
	assert.ErrorIs(t, err, ErrInvalidCursor)

	// Invalid UUID in cursor
	badUUID := EncodeCursor(time.Time{}, "not-a-uuid")
	_, _, err = DecodeCursor(badUUID)
	assert.ErrorIs(t, err, ErrInvalidCursor)
}

func TestNewReleasesService(t *testing.T) {
	_, mock, repo := setupMockRepoNR(t)
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tracks := []TrackCard{
		newTestTrackNR("id-1", "Track 1", base),
	}

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY t.published_at DESC, t.id DESC`)).
		WithArgs(21).
		WillReturnRows(rowsForTracksNR(tracks...))

	results, hasMore, nextCursor, err := svc.NewReleases(context.Background(), 20, "", "home")
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Empty(t, nextCursor)
	assert.Len(t, results, 1)
	assert.Equal(t, "id-1", results[0].ID)
	assert.True(t, results[0].Playable)
}

func TestNewReleasesServiceInvalidCursor(t *testing.T) {
	_, _, repo := setupMockRepoNR(t)
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	_, _, _, err := svc.NewReleases(context.Background(), 20, "!!!invalid-cursor!!!", "home")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperrors.CodeInvalidCursor, appErr.Code)
	assert.Equal(t, http.StatusBadRequest, appErr.StatusCode)
}
