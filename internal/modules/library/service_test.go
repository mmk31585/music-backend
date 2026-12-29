package library

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

type stubStorage struct{}

func (stubStorage) Upload(context.Context, string, io.Reader, int64, string) error { return nil }
func (stubStorage) Get(context.Context, string) ([]byte, error)                     { return nil, nil }
func (stubStorage) GetObject(context.Context, string) (io.ReadCloser, error)        { return nil, nil }
func (stubStorage) GetObjectRange(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return nil, nil
}
func (stubStorage) Delete(context.Context, string) error          { return nil }
func (stubStorage) Exists(context.Context, string) (bool, error)  { return false, nil }
func (stubStorage) Stat(context.Context, string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{}, nil
}
func (stubStorage) GetURL(_ context.Context, key string) (string, error) {
	return "https://fresh.example.com/" + key, nil
}
func (stubStorage) Copy(context.Context, string, string) error { return nil }
func (stubStorage) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}

func TestService_ResolvesCoverAndPresignedAudioURLs(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo)
	svc.SetStorage(stubStorage{})

	userID := uuid.NewString()
	trackID := uuid.NewString()
	albumID := uuid.NewString()
	artistID := uuid.NewString()
	now := time.Now()
	expiredCover := "https://old.s3.example.com/track-covers/t1.jpg?X-Amz-Expires=3600&X-Amz-Signature=dead"
	expiredAudio := "https://old.s3.example.com/catalog-audio/t1.mp3?X-Amz-Expires=3600&X-Amz-Signature=dead"
	trackCols := []string{
		"id", "title", "artist_id", "artist_name", "album_id", "album_title",
		"cover_url", "cover_key", "audio_url", "duration_seconds", "added_at", "last_played_at",
	}

	// Liked tracks
	mock.ExpectQuery(`FROM liked_tracks lt`).
		WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows(trackCols).
			AddRow(trackID, "T1", artistID, "A1", albumID, "Al1", expiredCover, "track-covers/t1.jpg", expiredAudio, 180, now, nil))

	tracks, err := svc.ListLikedTracks(context.Background(), userID, 1, 20)
	require.NoError(t, err)
	require.Len(t, tracks, 1)
	require.NotNil(t, tracks[0].CoverURL)
	assert.Equal(t, "https://fresh.example.com/track-covers/t1.jpg", *tracks[0].CoverURL)
	require.NotNil(t, tracks[0].AudioURL)
	assert.Equal(t, "/api/v1/player/tracks/"+trackID+"/stream", *tracks[0].AudioURL)

	// Liked albums
	mock.ExpectQuery(`FROM liked_albums la`).
		WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "cover_url", "cover_key", "release_date", "created_at",
		}).AddRow(albumID, "Al1", artistID, "A1", expiredCover, "album-covers/al1.jpg", now, now))

	albums, err := svc.ListLikedAlbums(context.Background(), userID, 1, 20)
	require.NoError(t, err)
	require.Len(t, albums, 1)
	require.NotNil(t, albums[0].CoverURL)
	assert.Equal(t, "https://fresh.example.com/album-covers/al1.jpg", *albums[0].CoverURL)

	// Followed artists
	mock.ExpectQuery(`FROM followed_artists .+ UNION ALL .+ FROM artist_follows`).
		WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "cover_url", "image_key", "created_at"}).
			AddRow(artistID, "A1", expiredCover, "artist-images/a1.jpg", now))

	artists, err := svc.ListFollowedArtists(context.Background(), userID, 1, 20)
	require.NoError(t, err)
	require.Len(t, artists, 1)
	require.NotNil(t, artists[0].CoverURL)
	assert.Equal(t, "https://fresh.example.com/artist-images/a1.jpg", *artists[0].CoverURL)

	// Play history
	mock.ExpectQuery(`FROM listening_history ph[\s\S]*ORDER BY ph\.played_at DESC`).
		WithArgs(userID, 10).
		WillReturnRows(sqlmock.NewRows(trackCols).
			AddRow(trackID, "T1", artistID, "A1", albumID, "Al1", expiredCover, "track-covers/t1.jpg", expiredAudio, 180, now, now))

	hist, err := svc.ListPlayHistory(context.Background(), userID, 10)
	require.NoError(t, err)
	require.Len(t, hist, 1)
	require.NotNil(t, hist[0].CoverURL)
	assert.Equal(t, "https://fresh.example.com/track-covers/t1.jpg", *hist[0].CoverURL)
	require.NotNil(t, hist[0].AudioURL)
	assert.Equal(t, "/api/v1/player/tracks/"+trackID+"/stream", *hist[0].AudioURL)

	// Recently played
	mock.ExpectQuery(`FROM listening_history ph[\s\S]*GROUP BY`).
		WithArgs(userID, 10).
		WillReturnRows(sqlmock.NewRows(trackCols).
			AddRow(trackID, "T1", artistID, "A1", albumID, "Al1", expiredCover, "track-covers/t1.jpg", expiredAudio, 180, now, now))

	recent, err := svc.ListRecentlyPlayed(context.Background(), userID, 10)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	require.NotNil(t, recent[0].CoverURL)
	assert.Equal(t, "https://fresh.example.com/track-covers/t1.jpg", *recent[0].CoverURL)
	require.NotNil(t, recent[0].AudioURL)
	assert.Equal(t, "/api/v1/player/tracks/"+trackID+"/stream", *recent[0].AudioURL)

	require.NoError(t, mock.ExpectationsWereMet())
}
