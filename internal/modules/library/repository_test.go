package library

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepository_LikeTrack(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	userID := uuid.New()
	trackID := uuid.New()

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO liked_tracks`)).
		WithArgs(userID.String(), trackID.String()).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.LikeTrack(context.Background(), userID.String(), trackID.String())
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_UnlikeTrack(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	userID := uuid.New()
	trackID := uuid.New()

	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM liked_tracks WHERE user_id = $1::uuid AND track_id = $2::uuid`)).
		WithArgs(userID.String(), trackID.String()).
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = repo.UnlikeTrack(context.Background(), userID.String(), trackID.String())
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_FollowArtist_DualWritesBothTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.NewString()
	artistID := uuid.NewString()

	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO followed_artists`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`INSERT INTO artist_follows`).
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
	userID := uuid.NewString()
	artistID := uuid.NewString()

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM followed_artists`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM artist_follows`).
		WithArgs(userID, artistID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	require.NoError(t, repo.UnfollowArtist(context.Background(), userID, artistID))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListFollowedArtists_UnionsBothTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	userID := uuid.NewString()
	artistID := uuid.NewString()
	now := time.Now()

	mock.ExpectQuery(`FROM followed_artists .+ UNION ALL .+ FROM artist_follows`).
		WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "cover_url", "image_key", "created_at"}).
			AddRow(artistID, "Artist One", nil, nil, now))

	items, err := repo.ListFollowedArtists(context.Background(), userID, 20, 0)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, artistID, items[0].ArtistID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
