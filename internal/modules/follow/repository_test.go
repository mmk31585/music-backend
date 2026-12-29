package follow

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepository_FollowArtist_DualWritesBothTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.New()
	artistID := uuid.New()

	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO artist_follows`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO followed_artists`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	require.NoError(t, repo.FollowArtist(context.Background(), userID, artistID))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_UnfollowArtist_DualDeletesBothTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.New()
	artistID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM artist_follows`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM followed_artists`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	require.NoError(t, repo.UnfollowArtist(context.Background(), userID, artistID))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_IsFollowingArtist_ChecksBothTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.New()
	artistID := uuid.New()

	mock.ExpectQuery(`FROM artist_follows .+ UNION ALL .+ FROM followed_artists`).
		WithArgs(userID, artistID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	following, err := repo.IsFollowingArtist(context.Background(), userID, artistID)
	require.NoError(t, err)
	assert.True(t, following)
	assert.NoError(t, mock.ExpectationsWereMet())
}
