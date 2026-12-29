package creator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepository_RefreshStats_SQLContract(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		normalized := strings.Join(strings.Fields(actualSQL), " ")
		assert.Contains(t, normalized, "user_follows WHERE followee_id = $1")
		assert.NotContains(t, normalized, "followed_id")
		assert.NotContains(t, normalized, "listening_history WHERE user_id = $1")
		assert.Contains(t, normalized, "FROM listening_history WHERE track_id IN")
		assert.Contains(t, normalized, "SELECT track_id FROM track_artists WHERE artist_id = $1")
		return nil
	})))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.New()

	mock.ExpectExec("INSERT INTO creator_stats").
		WithArgs(userID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, repo.RefreshStats(context.Background(), userID))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_GetTrackStats_ScopesListeningHistoryToCreatorTracks(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		normalized := strings.Join(strings.Fields(actualSQL), " ")
		assert.Contains(t, normalized, "WITH creator_tracks AS")
		assert.Contains(t, normalized, "FROM listening_history WHERE track_id IN (SELECT id FROM creator_tracks) GROUP BY track_id")
		return nil
	})))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.New()
	trackID := uuid.New()

	mock.ExpectQuery("WITH creator_tracks AS").
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{
			"track_id", "title", "total_plays", "total_likes", "duration", "created_at",
		}).AddRow(trackID, "Track One", 42, 7, 180, time.Now()))

	items, err := repo.GetTrackStats(context.Background(), userID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, int64(42), items[0].TotalPlays)
	require.NoError(t, mock.ExpectationsWereMet())
}
