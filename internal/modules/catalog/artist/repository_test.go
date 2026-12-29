package artist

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

func TestRepository_GetByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	now := time.Now()

	rows := sqlmock.NewRows([]string{
		"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
		"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
	}).AddRow(
		artistID, "Test Artist", "test-artist", nil, nil, nil, nil,
		nil, true, int64(10000), now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists WHERE id = $1`)).WithArgs(artistID).
		WillReturnRows(rows)

	artist, err := repo.GetByID(context.Background(), artistID)
	require.NoError(t, err)
	assert.Equal(t, artistID, artist.ID)
	assert.Equal(t, "Test Artist", artist.Name)
	assert.Equal(t, int64(10000), artist.MonthlyListeners)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_GetByID_NotFound(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists WHERE id = $1`)).WithArgs(artistID).
		WillReturnError(sqlmock.ErrCancelled)

	_, err = repo.GetByID(context.Background(), artistID)
	assert.Error(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_List(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	now := time.Now()
	rows := sqlmock.NewRows([]string{
		"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
		"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
	}).AddRow(
		uuid.New(), "Artist A", "artist-a", nil, nil, nil, nil,
		nil, true, int64(5000), now, nil,
	).AddRow(
		uuid.New(), "Artist B", "artist-b", nil, nil, nil, nil,
		nil, true, int64(3000), now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists ORDER BY created_at DESC LIMIT $1 OFFSET $2`)).WithArgs(20, 0).
		WillReturnRows(rows)

	artists, err := repo.List(context.Background(), 20, 0)
	require.NoError(t, err)
	assert.Len(t, artists, 2)
	assert.Equal(t, "Artist A", artists[0].Name)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Create(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	now := time.Now()

	bio := "New bio"

	rows := sqlmock.NewRows([]string{
		"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
		"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
	}).AddRow(
		artistID, "New Artist", "new-artist", &bio, nil, nil, nil,
		nil, false, int64(0), now, nil,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO artists`)).
		WithArgs("New Artist", "new-artist", &bio, nil, nil, nil, nil, nil, nil).
		WillReturnRows(rows)

	artist, err := repo.Create(context.Background(), CreateRequest{Name: "New Artist", Bio: &bio})
	require.NoError(t, err)
	assert.Equal(t, "New Artist", artist.Name)
	assert.Equal(t, artistID, artist.ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_Update(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	now := time.Now()

	name := "Updated Name"
	bio := "Updated bio"

	// GetByID: SELECT before UPDATE
	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists WHERE id = $1`)).WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
			"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
		}).AddRow(
			artistID, "Original", "original", nil, nil, nil, nil,
			nil, false, int64(0), now, nil,
		))

	mock.ExpectQuery(regexp.QuoteMeta(`UPDATE artists SET`)).
		WithArgs(artistID, &name, "updated-name", &bio, nil, nil, nil, nil, nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id", "country", "is_verified", "monthly_listeners", "created_at", "updated_at"}).
			AddRow(artistID, "Updated Name", "updated-name", &bio, nil, nil, nil, nil, false, int64(0), now, nil))

	_, err = repo.Update(context.Background(), artistID, UpdateRequest{
		Name: &name,
		Bio:  &bio,
	})
	require.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func relatedArtistColumns() []string {
	return []string{
		"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
		"is_verified", "monthly_listeners", "related_score", "related_source", "related_at",
	}
}

func artistTrackColumns() []string {
	return []string{
		"id", "title", "slug", "album_id", "duration_seconds", "track_number",
		"explicit", "audio_url", "cover_url", "play_count", "artist_role", "artist_position", "created_at",
	}
}

func artistAlbumColumns() []string {
	return []string{
		"id", "title", "slug", "cover_url", "release_date", "album_type", "artist_role", "created_at",
	}
}

func TestRepository_ListRelated_CuratedFillsLimit(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	relatedID1 := uuid.New()
	relatedID2 := uuid.New()
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM related_artists ra`)).
		WithArgs(artistID, 2, 0).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()).
			AddRow(relatedID1, "Curated One", "curated-one", nil, nil, nil, nil, true, int64(9000), float64(95), "manual", now).
			AddRow(relatedID2, "Curated Two", "curated-two", nil, nil, nil, nil, false, int64(5000), float64(80), "editorial", now))

	items, err := repo.ListRelated(context.Background(), artistID, 2, 0)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, relatedID1, items[0].ID)
	assert.Equal(t, "manual", items[0].RelatedSource)
	assert.Equal(t, relatedID2, items[1].ID)
	assert.Equal(t, "editorial", items[1].RelatedSource)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListRelated_CuratedPlusFallbackWithDedup(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	curatedID := uuid.New()
	collabID := uuid.New()
	genreID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM related_artists ra`)).
		WithArgs(artistID, 4, 0).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()).
			AddRow(curatedID, "Curated", "curated", nil, nil, nil, nil, true, int64(9000), float64(100), "manual", now))

	mock.ExpectQuery(`WITH artist_tracks AS`).
		WithArgs(artistID, 3, 0).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()).
			AddRow(artistID, "Self", "self", nil, nil, nil, nil, true, int64(12000), float64(10), "collaboration", now).
			AddRow(curatedID, "Curated Dup", "curated-dup", nil, nil, nil, nil, true, int64(9000), float64(5), "collaboration", now).
			AddRow(collabID, "Collaborator", "collaborator", nil, nil, nil, nil, true, int64(4000), float64(2), "collaboration", now).
			AddRow(genreID, "Genre Peer", "genre-peer", nil, nil, nil, nil, false, int64(3000), float64(3), "genre", now))

	items, err := repo.ListRelated(context.Background(), artistID, 4, 0)
	require.NoError(t, err)
	require.Len(t, items, 3)
	assert.Equal(t, curatedID, items[0].ID)
	assert.Equal(t, "manual", items[0].RelatedSource)
	assert.Equal(t, collabID, items[1].ID)
	assert.Equal(t, "collaboration", items[1].RelatedSource)
	assert.Equal(t, genreID, items[2].ID)
	assert.Equal(t, "genre", items[2].RelatedSource)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListRelated_EmptyCatalogReturnsEmptySlice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM related_artists ra`)).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()))

	mock.ExpectQuery(`WITH artist_tracks AS[\s\S]*track_artists[\s\S]*track_credits[\s\S]*album_artists[\s\S]*track_genres[\s\S]*'collaboration'[\s\S]*'genre'[\s\S]*a\.monthly_listeners DESC,[\s\S]*a\.name ASC`).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()))

	items, err := repo.ListRelated(context.Background(), artistID, 10, 0)
	require.NoError(t, err)
	assert.NotNil(t, items)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListRelated_OffsetPastCurated(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	fallbackID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM related_artists ra`)).
		WithArgs(artistID, 5, 4).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(*) FROM related_artists WHERE artist_id = $1`)).
		WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	mock.ExpectQuery(`WITH artist_tracks AS`).
		WithArgs(artistID, 5, 2).
		WillReturnRows(sqlmock.NewRows(relatedArtistColumns()).
			AddRow(fallbackID, "Fallback Artist", "fallback-artist", nil, nil, nil, nil, false, int64(2500), float64(1), "genre", now))

	items, err := repo.ListRelated(context.Background(), artistID, 5, 4)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, fallbackID, items[0].ID)
	assert.Equal(t, "genre", items[0].RelatedSource)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListRelated_ZeroLimitReturnsEmptySlice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	items, err := repo.ListRelated(context.Background(), uuid.New(), 0, 0)
	require.NoError(t, err)
	assert.NotNil(t, items)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListAppearsOn_ExcludesPrimaryAndReturnsEmptySlice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()

	mock.ExpectQuery(`FROM track_artists ta[\s\S]*LOWER\(ta\.role\) <> 'primary'[\s\S]*NOT EXISTS[\s\S]*LOWER\(tap\.role\) = 'primary'[\s\S]*t\.is_public = TRUE`).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()))

	items, err := repo.ListAppearsOn(context.Background(), artistID, 10, 0)
	require.NoError(t, err)
	assert.NotNil(t, items)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

type stringSliceConverter struct{}

func (stringSliceConverter) ConvertValue(v any) (driver.Value, error) {
	if slice, ok := v.([]string); ok {
		return strings.Join(slice, ","), nil
	}
	return driver.DefaultParameterConverter.ConvertValue(v)
}

func TestRepository_GetOverview_EmptyCatalog(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists WHERE id = $1`)).
		WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
			"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
		}).AddRow(
			artistID, "New Artist", "new-artist", nil, nil, nil, nil,
			nil, false, int64(0), now, nil,
		))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artist_top_tracks att`)).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM tracks t`)).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM album_artists aa`)).
		WithArgs(artistID, "album,ep,compilation,live", 10, 0).
		WillReturnRows(sqlmock.NewRows(artistAlbumColumns()))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM album_artists aa`)).
		WithArgs(artistID, "single", 10, 0).
		WillReturnRows(sqlmock.NewRows(artistAlbumColumns()))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM track_artists ta`)).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()))

	overview, err := repo.GetOverview(context.Background(), artistID)
	require.NoError(t, err)
	require.NotNil(t, overview)
	require.NotNil(t, overview.Artist)
	assert.Equal(t, artistID, overview.Artist.ID)
	assert.NotNil(t, overview.TopTracks)
	assert.Empty(t, overview.TopTracks)
	assert.NotNil(t, overview.Albums)
	assert.Empty(t, overview.Albums)
	assert.NotNil(t, overview.Singles)
	assert.Empty(t, overview.Singles)
	assert.NotNil(t, overview.AppearsOn)
	assert.Empty(t, overview.AppearsOn)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_GetOverview_SeparatesAlbumsSinglesAndAppearsOn(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.ValueConverterOption(stringSliceConverter{}))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	artistID := uuid.New()
	topTrackID := uuid.New()
	albumID := uuid.New()
	epID := uuid.New()
	singleID := uuid.New()
	appearsOnID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artists WHERE id = $1`)).
		WithArgs(artistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "bio", "image_url", "avatar_media_id", "banner_media_id",
			"country", "is_verified", "monthly_listeners", "created_at", "updated_at",
		}).AddRow(
			artistID, "Main Artist", "main-artist", nil, nil, nil, nil,
			nil, true, int64(50000), now, nil,
		))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM artist_top_tracks att`)).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()).
			AddRow(topTrackID, "Top Song", "top-song", &albumID, 200, 1, false, nil, nil, int64(999), "primary", 1, now))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM album_artists aa`)).
		WithArgs(artistID, "album,ep,compilation,live", 10, 0).
		WillReturnRows(sqlmock.NewRows(artistAlbumColumns()).
			AddRow(albumID, "LP", "lp", nil, nil, "album", "primary", now).
			AddRow(epID, "Mini", "mini", nil, nil, "ep", "primary", now))

	mock.ExpectQuery(regexp.QuoteMeta(`FROM album_artists aa`)).
		WithArgs(artistID, "single", 10, 0).
		WillReturnRows(sqlmock.NewRows(artistAlbumColumns()).
			AddRow(singleID, "One Off", "one-off", nil, nil, "single", "primary", now))

	mock.ExpectQuery(`FROM track_artists ta[\s\S]*LOWER\(ta\.role\) <> 'primary'[\s\S]*NOT EXISTS`).
		WithArgs(artistID, 10, 0).
		WillReturnRows(sqlmock.NewRows(artistTrackColumns()).
			AddRow(appearsOnID, "Collab Song", "collab-song", nil, 180, 2, false, nil, nil, int64(300), "featured", 2, now))

	overview, err := repo.GetOverview(context.Background(), artistID)
	require.NoError(t, err)
	require.Len(t, overview.TopTracks, 1)
	assert.Equal(t, "primary", overview.TopTracks[0].ArtistRole)
	require.Len(t, overview.Albums, 2)
	assert.Equal(t, "album", overview.Albums[0].AlbumType)
	assert.Equal(t, "ep", overview.Albums[1].AlbumType)
	require.Len(t, overview.Singles, 1)
	assert.Equal(t, "single", overview.Singles[0].AlbumType)
	require.Len(t, overview.AppearsOn, 1)
	assert.Equal(t, "featured", overview.AppearsOn[0].ArtistRole)
	assert.NoError(t, mock.ExpectationsWereMet())
}
