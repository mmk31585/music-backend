package home

import (
	"context"
	"database/sql"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// setupMockDB creates a sqlmock database and repository.
func setupMockDB(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock, *Repository) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	sqlxDB := sqlx.NewDb(db, "pgx")
	t.Cleanup(func() { _ = db.Close() })
	return sqlxDB, mock, NewRepository(sqlxDB)
}

func TestDiscoverableSQL(t *testing.T) {
	assert.Contains(t, DiscoverableSQL, "status = 'published'")
	assert.Contains(t, DiscoverableSQL, "is_public = TRUE")
	assert.Contains(t, DiscoverableSQL, "published_at <= NOW()")
	assert.Contains(t, DiscoverableSQL, "deleted_at IS NULL")
}

func TestPlayableBySQL(t *testing.T) {
	assert.Contains(t, PlayableBySQL, "status = 'published'")
	assert.Contains(t, PlayableBySQL, "artist_id = ?")
	assert.Contains(t, PlayableBySQL, "deleted_at IS NULL")
}

func TestRepository_Discoverable(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	}).AddRow(
		uuid.New(), "Track A", artistID, "Artist A", &albumID, "Album A",
		"https://example.com/cover.jpg", 240000, now,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.status = 'published'`)).WithArgs(20, 0).
		WillReturnRows(rows)

	cards, err := repo.Discoverable(context.Background(), 20, 0)
	require.NoError(t, err)
	require.Len(t, cards, 1)
	assert.Equal(t, "Track A", cards[0].Title)
	assert.Equal(t, "Artist A", *cards[0].ArtistName)
	assert.True(t, cards[0].Playable)
}

func TestRepository_DiscoverableEmpty(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	})

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.status = 'published'`)).WithArgs(20, 0).
		WillReturnRows(rows)

	cards, err := repo.Discoverable(context.Background(), 20, 0)
	require.NoError(t, err)
	assert.Empty(t, cards)
}

func TestRepository_DiscoverableLimitClamping(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	})

	// limit 200 should be clamped to 100
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.status = 'published'`)).WithArgs(100, 0).
		WillReturnRows(rows)

	_, err := repo.Discoverable(context.Background(), 200, 0)
	require.NoError(t, err)
}

func TestRepository_DiscoverableDBError(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.status = 'published'`)).WithArgs(20, 0).
		WillReturnError(sql.ErrConnDone)

	_, err := repo.Discoverable(context.Background(), 20, 0)
	assert.Error(t, err)
}

func TestRepository_PlayableBy(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	userID := uuid.New()
	artistID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at",
	}).AddRow(
		uuid.New(), "Owned Track", artistID, "Artist A", nil, nil,
		nil, 180000, now,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`t.artist_id = $1`)).WithArgs(userID, 20, 0).
		WillReturnRows(rows)

	cards, err := repo.PlayableBy(context.Background(), userID.String(), 20, 0)
	require.NoError(t, err)
	require.Len(t, cards, 1)
	assert.Equal(t, "Owned Track", cards[0].Title)
}

func TestRepository_PlayableByInvalidUserID(t *testing.T) {
	_, _, repo := setupMockDB(t)

	_, err := repo.PlayableBy(context.Background(), "not-a-uuid", 20, 0)
	assert.ErrorIs(t, err, ErrInvalidID)
}

func TestRepository_BatchLookup(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	id1 := uuid.New()
	id2 := uuid.New()
	artistID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at", "status", "is_public", "deleted_at",
	}).AddRow(
		id1, "Track 1", artistID, "Artist A", nil, nil,
		"https://example.com/c1.jpg", 240000, now,
		"published", true, nil,
	).AddRow(
		id2, "Track 2", artistID, "Artist A", nil, nil,
		"https://example.com/c2.jpg", 180000, now,
		"draft", true, nil, // draft → unavailable
	)

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.id IN ($1, $2)`)).WithArgs(id1, id2).
		WillReturnRows(rows)

	results, err := repo.BatchLookup(context.Background(), []string{id1.String(), id2.String()})
	require.NoError(t, err)
	require.Len(t, results, 2)

	assert.Equal(t, "ok", results[0].Status)
	assert.NotNil(t, results[0].Card)
	assert.Equal(t, id1.String(), results[0].Card.ID)
	assert.True(t, results[0].Card.Playable)

	assert.Equal(t, "unavailable", results[1].Status)
	assert.NotNil(t, results[1].Card)
	assert.Equal(t, id2.String(), results[1].Card.ID)
	assert.False(t, results[1].Card.Playable)
}

func TestRepository_BatchLookupEmpty(t *testing.T) {
	_, _, repo := setupMockDB(t)

	results, err := repo.BatchLookup(context.Background(), []string{})
	require.NoError(t, err)
	assert.Empty(t, results)
}

func TestRepository_BatchLookupTooMany(t *testing.T) {
	_, _, repo := setupMockDB(t)

	ids := make([]string, MaxIDs+1)
	for i := range ids {
		ids[i] = uuid.New().String()
	}

	_, err := repo.BatchLookup(context.Background(), ids)
	assert.ErrorIs(t, err, ErrTooManyIDs)
}

func TestRepository_BatchLookupMalformedIDs(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	id1 := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at", "status", "is_public", "deleted_at",
	}).AddRow(
		id1, "Track 1", nil, nil, nil, nil,
		nil, nil, now,
		"published", true, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.id IN`)).WithArgs(id1).
		WillReturnRows(rows)

	results, err := repo.BatchLookup(context.Background(), []string{
		id1.String(),
		"not-a-uuid",
		"",
		id1.String(), // duplicate
	})
	require.NoError(t, err)
	require.Len(t, results, 4)

	assert.Equal(t, "ok", results[0].Status)
	assert.Equal(t, "not_found", results[1].Status) // malformed
	assert.Equal(t, "not_found", results[2].Status) // empty
	assert.Equal(t, "ok", results[3].Status)        // duplicate of id1
}

func TestRepository_BatchLookupNotFound(t *testing.T) {
	_, mock, repo := setupMockDB(t)

	id1 := uuid.New()
	id2 := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_small", "duration_ms", "published_at", "status", "is_public", "deleted_at",
	}).AddRow(
		id1, "Track 1", nil, nil, nil, nil,
		nil, nil, now,
		"published", true, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`WHERE t.id IN`)).WithArgs(id1, id2).
		WillReturnRows(rows)

	results, err := repo.BatchLookup(context.Background(), []string{id1.String(), id2.String()})
	require.NoError(t, err)
	require.Len(t, results, 2)

	assert.Equal(t, "ok", results[0].Status)
	assert.Equal(t, "not_found", results[1].Status)
}

func TestService_BatchLookupTooMany(t *testing.T) {
	_, _, repo := setupMockDB(t)
	svc := NewService(repo, 0, 20, nil, zap.NewNop())

	ids := make([]string, MaxIDs+1)
	for i := range ids {
		ids[i] = uuid.New().String()
	}

	_, err := svc.BatchLookup(context.Background(), ids)
	assert.Error(t, err)
}

func TestService_BatchLookupEmpty(t *testing.T) {
	_, _, repo := setupMockDB(t)
	svc := NewService(repo, 0, 20, nil, zap.NewNop())

	results, err := svc.BatchLookup(context.Background(), []string{})
	require.NoError(t, err)
	assert.Empty(t, results)
}

func TestLookupRequestValidation(t *testing.T) {
	req2 := LookupRequest{IDs: make([]string, MaxIDs+1)}
	for i := range req2.IDs {
		req2.IDs[i] = uuid.New().String()
	}
	assert.Len(t, req2.IDs, MaxIDs+1)
}
