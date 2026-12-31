package track

import (
	"context"
	"database/sql/driver"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stringSliceConverter struct{}

func (stringSliceConverter) ConvertValue(v any) (driver.Value, error) {
	if slice, ok := v.([]string); ok {
		return strings.Join(slice, ","), nil
	}
	return driver.DefaultParameterConverter.ConvertValue(v)
}

func TestRepository_GetByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()
	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "artist_id", "album_id", "title", "slug", "duration_seconds", "track_number",
		"explicit", "audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
		"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
	}).AddRow(
		trackID, artistID, &albumID, "Test Track", "test-track", 240, 1,
		false, nil, nil, nil, nil, nil,
		int64(0), true, StatusPublished, &now, now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM tracks WHERE id = $1`)).WithArgs(trackID).
		WillReturnRows(rows)

	// hydrate: listArtistsByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`FROM track_artists ta`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}))

	// hydrate: listGenresByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`FROM genres g`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "created_at"}))

	track, err := repo.GetByID(context.Background(), trackID)
	require.NoError(t, err)
	assert.Equal(t, trackID, track.ID)
	assert.Equal(t, "Test Track", track.Title)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListPublic(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	track1ID := uuid.New()
	track2ID := uuid.New()
	artistID := uuid.New()
	genreID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "artist_id", "album_id", "title", "slug", "duration_seconds", "track_number",
		"explicit", "audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
		"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
	}).AddRow(
		track1ID, artistID, nil, "Track 1", "track-1", 200, 1,
		false, nil, nil, nil, nil, nil,
		int64(100), true, StatusPublished, &now, now, nil,
	).AddRow(
		track2ID, artistID, nil, "Track 2", "track-2", 180, 1,
		true, nil, nil, nil, nil, nil,
		int64(50), true, StatusPublished, &now, now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM tracks t WHERE t.is_public = TRUE AND t.deleted_at IS NULL ORDER BY created_at DESC LIMIT $1 OFFSET $2`)).WithArgs(20, 0).
		WillReturnRows(rows)

	wantIDs := strings.Join([]string{track1ID.String(), track2ID.String()}, ",")

	// Batched hydrateMany: exactly 2 queries for all tracks (no N+1).
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE ta.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
		WillReturnRows(sqlmock.NewRows([]string{"track_id", "artist_id", "name", "slug", "role", "position"}).
			AddRow(track1ID, artistID, "Artist A", "artist-a", "primary", 1).
			AddRow(track2ID, artistID, "Artist A", "artist-a", "primary", 1))
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE tg.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
		WillReturnRows(sqlmock.NewRows([]string{"track_id", "id", "name", "slug", "created_at"}).
			AddRow(track2ID, genreID, "Pop", "pop", now))

	tracks, err := repo.List(context.Background(), 20, 0, true, ListOptions{})
	require.NoError(t, err)
	require.Len(t, tracks, 2)
	assert.Equal(t, "Track 1", tracks[0].Title)
	require.Len(t, tracks[0].Artists, 1)
	assert.Equal(t, "Artist A", tracks[0].Artists[0].Name)
	assert.Empty(t, tracks[0].Genres)
	require.Len(t, tracks[1].Artists, 1)
	require.Len(t, tracks[1].Genres, 1)
	assert.Equal(t, "Pop", tracks[1].Genres[0].Name)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Random_BatchedHydration(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	track1ID := uuid.New()
	track2ID := uuid.New()
	artist1ID := uuid.New()
	artist2ID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "artist_id", "album_id", "title", "slug", "duration_seconds", "track_number",
		"explicit", "audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
		"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
	}).AddRow(
		track1ID, artist1ID, nil, "Rand 1", "rand-1", 200, 1,
		false, nil, nil, nil, nil, nil,
		int64(10), true, StatusPublished, &now, now, nil,
	).AddRow(
		track2ID, artist2ID, nil, "Rand 2", "rand-2", 180, 1,
		false, nil, nil, nil, nil, nil,
		int64(20), true, StatusPublished, &now, now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`ORDER BY RANDOM()`)).WithArgs(20).
		WillReturnRows(rows)

	wantIDs := strings.Join([]string{track1ID.String(), track2ID.String()}, ",")
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE ta.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
		WillReturnRows(sqlmock.NewRows([]string{"track_id", "artist_id", "name", "slug", "role", "position"}).
			AddRow(track1ID, artist1ID, "Artist 1", "artist-1", "primary", 1).
			AddRow(track2ID, artist2ID, "Artist 2", "artist-2", "primary", 1))
	mock.ExpectQuery(regexp.QuoteMeta(`WHERE tg.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
		WillReturnRows(sqlmock.NewRows([]string{"track_id", "id", "name", "slug", "created_at"}))

	tracks, err := repo.Random(context.Background(), 20)
	require.NoError(t, err)
	require.Len(t, tracks, 2)
	assert.Equal(t, "Artist 1", tracks[0].Artists[0].Name)
	assert.Equal(t, "Artist 2", tracks[1].Artists[0].Name)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_HydrateMany(t *testing.T) {
	t.Run("empty slice executes zero queries", func(t *testing.T) {
		db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewRepository(sqlx.NewDb(db, "pgx"))
		require.NoError(t, repo.hydrateMany(context.Background(), nil))
		require.NoError(t, repo.hydrateMany(context.Background(), []Track{}))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("maps multiple artists and genres in order using two queries", func(t *testing.T) {
		db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		repo := NewRepository(sqlx.NewDb(db, "pgx"))
		t1 := uuid.New()
		t2 := uuid.New()
		a1 := uuid.New()
		a2 := uuid.New()
		g1 := uuid.New()
		g2 := uuid.New()
		now := time.Now()

		items := []Track{
			{ID: t1, Title: "One"},
			{ID: t2, Title: "Two"},
		}
		wantIDs := strings.Join([]string{t1.String(), t2.String()}, ",")

		mock.ExpectQuery(regexp.QuoteMeta(`WHERE ta.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
			WillReturnRows(sqlmock.NewRows([]string{"track_id", "artist_id", "name", "slug", "role", "position"}).
				AddRow(t1, a1, "Primary", "primary", "primary", 1).
				AddRow(t1, a2, "Featured", "featured", "featured", 2).
				AddRow(t2, a2, "Solo", "solo", "primary", 1).
				AddRow(uuid.New(), a1, "Ignored", "ignored", "primary", 1))
		mock.ExpectQuery(regexp.QuoteMeta(`WHERE tg.track_id = ANY($1::uuid[])`)).WithArgs(wantIDs).
			WillReturnRows(sqlmock.NewRows([]string{"track_id", "id", "name", "slug", "created_at"}).
				AddRow(t1, g1, "Folk", "folk", now).
				AddRow(t1, g2, "Traditional", "traditional", now))

		require.NoError(t, repo.hydrateMany(context.Background(), items))
		require.Len(t, items[0].Artists, 2)
		assert.Equal(t, "Primary", items[0].Artists[0].Name)
		assert.Equal(t, "Featured", items[0].Artists[1].Name)
		require.Len(t, items[0].Genres, 2)
		assert.Equal(t, "Folk", items[0].Genres[0].Name)
		assert.Equal(t, "Traditional", items[0].Genres[1].Name)
		require.Len(t, items[1].Artists, 1)
		assert.Equal(t, "Solo", items[1].Artists[0].Name)
		assert.Empty(t, items[1].Genres)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestRepository_Create(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()
	artistID := uuid.New()
	now := time.Now()

	explicit := false
	trackNum := 1
	albumID := uuid.Nil

	// Begin transaction
	mock.ExpectBegin()

	// generateUniqueSlug
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT slug FROM tracks WHERE artist_id = $1 AND slug LIKE $2`)).
		WithArgs(artistID, "new-track%").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}))

	// INSERT INTO tracks
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO tracks`)).
		WithArgs(
			artistID, &albumID, "New Track", "new-track", 240, &trackNum,
			false, nil, nil, nil, nil, nil, true, StatusPublished,
		).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug", "duration_seconds", "track_number",
			"explicit", "audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(
			trackID, artistID, &albumID, "New Track", "new-track", 240, 1,
			false, nil, nil, nil, nil, nil,
			int64(0), true, StatusPublished, &now, now, nil,
		))

	// replaceArtistsTx: DELETE old artists
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM track_artists WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(0, 0))

	// replaceArtistsTx: INSERT new artist
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO track_artists`)).
		WithArgs(trackID, artistID, "primary", 1).
		WillReturnResult(sqlmock.NewResult(1, 1))

	// replaceGenresTx: DELETE old genres (no genres, but DELETE always runs)
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM track_genres WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(0, 0))

	// Commit
	mock.ExpectCommit()

	// GetByID reload: SELECT from tracks
	mock.ExpectQuery(regexp.QuoteMeta(`FROM tracks WHERE id = $1`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug", "duration_seconds", "track_number",
			"explicit", "audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(
			trackID, artistID, &albumID, "New Track", "new-track", 240, 1,
			false, nil, nil, nil, nil, nil,
			int64(0), true, StatusPublished, &now, now, nil,
		))

	// hydrate: listArtistsByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`FROM track_artists ta`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}).
			AddRow(artistID, "Test Artist", "test-artist", "primary", 1))

	// hydrate: listGenresByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`FROM genres g`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "created_at"}))

	track, err := repo.Create(context.Background(), CreateRequest{
		Title:           "New Track",
		DurationSeconds: 240,
		Explicit:        &explicit,
		AlbumID:         &albumID,
		TrackNumber:     &trackNum,
		Artists: []TrackArtistRequest{
			{ArtistID: artistID, Role: "primary", Position: 1},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "New Track", track.Title)
	assert.Equal(t, trackID, track.ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Update(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()
	now := time.Now()

	// GetByID: SELECT from tracks
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug",
			"duration_seconds", "track_number", "explicit",
			"audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(trackID, nil, nil, "Original Title", "original-title",
			240, 1, false, nil, nil, nil, nil, nil,
			0, true, StatusPublished, &now, now, now))

	// hydrate: listArtistsByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}))

	// hydrate: listGenresByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "created_at"}))

	// Begin transaction
	mock.ExpectBegin()

	// generateUniqueSlug: check for existing slugs
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT slug FROM tracks WHERE artist_id = $1 AND slug LIKE $2 AND id != $3`)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"slug"}))

	// UPDATE with title and explicit fields
	title := "Updated Title"
	explicit := true
	mock.ExpectQuery(`UPDATE tracks`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug",
			"duration_seconds", "track_number", "explicit",
			"audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(trackID, nil, nil, title, "updated-title",
			240, 1, explicit, nil, nil, nil, nil, nil,
			0, true, StatusPublished, &now, now, now))

	// Commit
	mock.ExpectCommit()

	// GetByID reload after update
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug",
			"duration_seconds", "track_number", "explicit",
			"audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(trackID, nil, nil, title, "updated-title",
			240, 1, explicit, nil, nil, nil, nil, nil,
			0, true, StatusPublished, &now, now, now))

	// hydrate: listArtistsByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}))

	// hydrate: listGenresByTrack
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT`)).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "created_at"}))

	_, err = repo.Update(context.Background(), trackID, UpdateRequest{
		Title:    &title,
		Explicit: &explicit,
	})
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Delete(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM playlist_tracks WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM liked_tracks WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM listening_history WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM track_artists WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM track_genres WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM track_credits WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE import_jobs SET draft_id = NULL WHERE draft_id IN (SELECT id FROM ingestion_drafts WHERE track_id = $1)`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM ingestion_drafts WHERE track_id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM tracks WHERE id = $1`)).
		WithArgs(trackID).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err = repo.Delete(context.Background(), trackID)
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Publish(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()
	artistID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`UPDATE tracks`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "artist_id", "album_id", "title", "slug",
			"duration_seconds", "track_number", "explicit",
			"audio_url", "cover_url", "cover_key", "audio_media_id", "cover_media_id",
			"play_count", "is_public", "status", "published_at", "created_at", "updated_at",
		}).AddRow(trackID, artistID, nil, "Draft Track", "draft-track",
			180, 1, false, nil, nil, nil, nil, nil,
			int64(0), true, StatusPublished, &now, now, &now))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM track_artists ta`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"artist_id", "name", "slug", "role", "position"}))
	mock.ExpectQuery(regexp.QuoteMeta(`FROM genres g`)).WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "created_at"}))

	track, err := repo.Publish(context.Background(), trackID)
	require.NoError(t, err)
	assert.Equal(t, StatusPublished, track.Status)
	assert.True(t, track.IsPublic)
	require.NotNil(t, track.PublishedAt)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Publish_InvalidTransition(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	trackID := uuid.New()
	mock.ExpectQuery(`UPDATE tracks`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	_, err = repo.Publish(context.Background(), trackID)
	assert.ErrorIs(t, err, ErrInvalidStatusTransition)
	assert.NoError(t, mock.ExpectationsWereMet())
}
