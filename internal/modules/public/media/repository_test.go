package media

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeAudioKey(t *testing.T) {
	assert.Equal(t, "catalog-audio/1/song.mp3", normalizeAudioKey("http://minio:9000/music-media/catalog-audio/1/song.mp3"))
	assert.Equal(t, "track-covers/1.jpg", normalizeAudioKey("https://s3.example.com/music-media/track-covers/1.jpg"))
	assert.Equal(t, "other/file.mp3", normalizeAudioKey("https://s3.example.com/my-bucket/other/file.mp3"))
	assert.Equal(t, "track-audio/file.mp3", normalizeAudioKey("/uploads/track-audio/file.mp3"))
	assert.Equal(t, "track-audio/file.mp3", normalizeAudioKey("track-audio/file.mp3"))
	assert.Equal(t, "", normalizeAudioKey("http://localhost:8080/uploads/../../etc/passwd"))
}

func TestRepository_GetAudioByTrackID_FallbackLeavesMimeEmpty(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"), nil)
	trackID := uuid.New()

	mock.ExpectQuery(`FROM media_assets m`).
		WithArgs(trackID).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(`SELECT t.audio_url`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"audio_url", "mime_type", "file_size"}).
			AddRow("http://minio:9000/bucket/catalog-audio/x.flac", nil, nil))

	asset, err := repo.GetAudioByTrackID(context.Background(), trackID)
	require.NoError(t, err)
	assert.Equal(t, "catalog-audio/x.flac", asset.ObjectKey)
	assert.Equal(t, "", asset.MimeType)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_GetCoverByTrackID_FallbackToCoverURL(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"), nil)
	trackID := uuid.New()

	mock.ExpectQuery(`FROM media_assets m`).
		WithArgs(trackID).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(`SELECT t.cover_url`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"cover_url", "mime_type", "file_size"}).
			AddRow("http://minio:9000/bucket/catalog-covers/c.webp", nil, nil))

	asset, err := repo.GetCoverByTrackID(context.Background(), trackID)
	require.NoError(t, err)
	assert.Equal(t, "catalog-covers/c.webp", asset.ObjectKey)
	assert.Equal(t, "", asset.MimeType)
	require.NoError(t, mock.ExpectationsWereMet())
}
