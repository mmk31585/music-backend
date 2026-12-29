package browse

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func genreColumns() []string {
	return []string{"id", "name", "slug", "track_count", "album_count", "created_at"}
}

func yearColumns() []string {
	return []string{"year", "decade", "album_count"}
}

func albumColumns() []string {
	return []string{
		"id", "artist_id", "artist_name", "artist_slug", "title", "slug",
		"cover_url", "release_date", "album_type", "track_count", "play_count", "created_at",
	}
}

func artistColumns() []string {
	return []string{
		"id", "name", "slug", "image_url", "country", "is_verified",
		"monthly_listeners", "album_count", "track_count", "created_at",
	}
}

func setupBrowseRouter(t *testing.T) (*gin.Engine, sqlmock.Sqlmock, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)
	svc := NewService(repo)
	handler := NewHandler(svc)

	r := gin.New()
	api := r.Group("/api/v1")
	RegisterRoutes(api, handler)

	return r, mock, func() { _ = db.Close() }
}

func TestRepository_ListGenres(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	id := uuid.New()
	now := time.Now().UTC()

	mock.ExpectQuery(`FROM genres g[\s\S]*LEFT JOIN track_genres tg[\s\S]*t\.is_public = TRUE[\s\S]*t\.status = 'published'[\s\S]*t\.deleted_at IS NULL[\s\S]*ORDER BY album_count DESC, track_count DESC, g\.name ASC, g\.id ASC`).
		WillReturnRows(sqlmock.NewRows(genreColumns()).
			AddRow(id, "Traditional", "traditional", int64(25), int64(4), now))

	items, err := repo.ListGenres(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, id, items[0].ID)
	assert.Equal(t, int64(25), items[0].TrackCount)
	assert.Equal(t, int64(4), items[0].AlbumCount)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListGenres_WithParentIDReturnsEmptySlice(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	parentID := uuid.New()

	items, err := repo.ListGenres(context.Background(), &parentID)
	require.NoError(t, err)
	assert.NotNil(t, items)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListYears(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))

	mock.ExpectQuery(`FROM albums a[\s\S]*WHERE a\.release_date IS NOT NULL[\s\S]*ORDER BY year DESC`).
		WillReturnRows(sqlmock.NewRows(yearColumns()).
			AddRow(2025, 2020, int64(3)).
			AddRow(2021, 2020, int64(2)).
			AddRow(1998, 1990, int64(1)))

	years, err := repo.ListYears(context.Background())
	require.NoError(t, err)
	require.Len(t, years, 3)

	decades := buildDecades(years)
	require.Len(t, decades, 2)
	assert.Equal(t, 2020, decades[0].Decade)
	assert.Equal(t, "2020s", decades[0].Label)
	assert.Equal(t, int64(5), decades[0].AlbumCount)
	assert.Equal(t, []int{2025, 2021}, decades[0].Years)
	assert.Equal(t, 1990, decades[1].Decade)
	assert.Equal(t, int64(1), decades[1].AlbumCount)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListAlbums_CombinedFiltersAndUUIDGenre(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	genreID := uuid.New()
	artistID := uuid.New()
	albumID := uuid.New()
	yearFrom := 2010
	yearTo := 2024
	releaseDate := time.Date(2022, 5, 10, 0, 0, 0, 0, time.UTC)
	now := time.Now().UTC()
	artistName := "Artist One"
	artistSlug := "artist-one"

	mock.ExpectQuery(`SELECT COUNT\(DISTINCT a\.id\) FROM albums a WHERE EXISTS[\s\S]*tg\.genre_id = \$1[\s\S]*>= \$2[\s\S]*<= \$3[\s\S]*a\.artist_id = \$4[\s\S]*aa\.artist_id = \$4[\s\S]*LOWER\(a\.album_type\) = \$5`).
		WithArgs(genreID, yearFrom, yearTo, artistID, "album").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(2)))

	mock.ExpectQuery(`FROM albums a[\s\S]*ORDER BY play_count DESC, a\.release_date DESC NULLS LAST, a\.id DESC[\s\S]*LIMIT \$6 OFFSET \$7`).
		WithArgs(genreID, yearFrom, yearTo, artistID, "album", 1, 0).
		WillReturnRows(sqlmock.NewRows(albumColumns()).
			AddRow(albumID, artistID, &artistName, &artistSlug, "My Album", "my-album", nil, &releaseDate, "album", int64(10), int64(5000), now))

	items, total, err := repo.ListAlbums(context.Background(), AlbumFilter{
		Genre:       genreID.String(),
		YearFrom:    &yearFrom,
		YearTo:      &yearTo,
		ArtistID:    &artistID,
		ReleaseType: "Album",
		Sort:        AlbumSortPopular,
		Limit:       1,
		Offset:      0,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, items, 1)
	assert.Equal(t, albumID, items[0].ID)
	assert.Equal(t, int64(5000), items[0].PlayCount)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListAlbums_SlugGenreAndZeroCount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))

	mock.ExpectQuery(`SELECT COUNT\(DISTINCT a\.id\) FROM albums a WHERE EXISTS[\s\S]*LOWER\(g\.slug\) = \$1`).
		WithArgs("pop-rock").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))

	items, total, err := repo.ListAlbums(context.Background(), AlbumFilter{
		Genre: "Pop-Rock",
		Sort:  AlbumSortTitle,
		Limit: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.NotNil(t, items)
	assert.Empty(t, items)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListArtists_CombinedFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	artistID := uuid.New()
	country := "IR"
	now := time.Now().UTC()

	mock.ExpectQuery(`SELECT COUNT\(DISTINCT ar\.id\) FROM artists ar WHERE EXISTS[\s\S]*LOWER\(g\.slug\) = \$1[\s\S]*UPPER\(ar\.country\) = \$2`).
		WithArgs("traditional", "IR").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))

	mock.ExpectQuery(`FROM artists ar[\s\S]*ORDER BY LOWER\(ar\.name\) ASC, ar\.name ASC, ar\.id ASC[\s\S]*LIMIT \$3 OFFSET \$4`).
		WithArgs("traditional", "IR", 20, 0).
		WillReturnRows(sqlmock.NewRows(artistColumns()).
			AddRow(artistID, "Homayoun", "homayoun", nil, &country, true, int64(120000), int64(6), int64(48), now))

	items, total, err := repo.ListArtists(context.Background(), ArtistFilter{
		Genre:   "traditional",
		Country: "ir",
		Sort:    ArtistSortName,
		Limit:   20,
		Offset:  0,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, artistID, items[0].ID)
	assert.Equal(t, int64(48), items[0].TrackCount)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Overview(t *testing.T) {
	r, mock, cleanup := setupBrowseRouter(t)
	defer cleanup()

	now := time.Now().UTC()
	genreID := uuid.New()
	albumID := uuid.New()
	artistID := uuid.New()

	mock.ExpectQuery(`FROM genres g`).
		WillReturnRows(sqlmock.NewRows(genreColumns()).AddRow(genreID, "Pop", "pop", int64(10), int64(2), now))
	mock.ExpectQuery(`FROM albums a[\s\S]*WHERE a\.release_date IS NOT NULL`).
		WillReturnRows(sqlmock.NewRows(yearColumns()).AddRow(2024, 2020, int64(2)))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(DISTINCT a.id) FROM albums a`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`ORDER BY play_count DESC, a\.release_date DESC NULLS LAST, a\.id DESC`).
		WithArgs(OverviewSectionLimit, 0).
		WillReturnRows(sqlmock.NewRows(albumColumns()).AddRow(albumID, artistID, nil, nil, "Popular", "popular", nil, nil, "album", int64(8), int64(900), now))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(DISTINCT a.id) FROM albums a`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`ORDER BY a\.release_date DESC NULLS LAST, a\.created_at DESC, a\.id DESC`).
		WithArgs(OverviewSectionLimit, 0).
		WillReturnRows(sqlmock.NewRows(albumColumns()).AddRow(albumID, artistID, nil, nil, "New", "new", nil, nil, "single", int64(1), int64(100), now))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(DISTINCT ar.id) FROM artists ar`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`ORDER BY ar\.monthly_listeners DESC, ar\.name ASC, ar\.id ASC`).
		WithArgs(OverviewSectionLimit, 0).
		WillReturnRows(sqlmock.NewRows(artistColumns()).AddRow(artistID, "Artist", "artist", nil, nil, true, int64(1000), int64(2), int64(9), now))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	var body struct {
		Success bool             `json:"success"`
		Data    OverviewResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.Len(t, body.Data.Genres, 1)
	assert.Len(t, body.Data.Decades, 1)
	assert.Len(t, body.Data.Years, 1)
	assert.Len(t, body.Data.PopularAlbums, 1)
	assert.Len(t, body.Data.NewReleases, 1)
	assert.Len(t, body.Data.PopularArtists, 1)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Genres(t *testing.T) {
	r, mock, cleanup := setupBrowseRouter(t)
	defer cleanup()

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/genres?parent_id=not-a-uuid", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/browse/genres?parent_id="+uuid.NewString(), nil)
	r.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code)
	var body struct {
		Success bool           `json:"success"`
		Data    []GenreSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.NotNil(t, body.Data)
	assert.Empty(t, body.Data)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Years(t *testing.T) {
	r, mock, cleanup := setupBrowseRouter(t)
	defer cleanup()

	mock.ExpectQuery(`FROM albums a`).
		WillReturnRows(sqlmock.NewRows(yearColumns()).
			AddRow(2023, 2020, int64(4)).
			AddRow(2019, 2010, int64(2)))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/years", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success bool          `json:"success"`
		Data    YearsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	require.Len(t, body.Data.Decades, 2)
	assert.Equal(t, "2020s", body.Data.Decades[0].Label)
	assert.Len(t, body.Data.Years, 2)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Albums_ValidationAndPagination(t *testing.T) {
	r, mock, cleanup := setupBrowseRouter(t)
	defer cleanup()

	cases := []string{
		"/api/v1/browse/albums?year_from=abc",
		"/api/v1/browse/albums?year_to=99",
		"/api/v1/browse/albums?year_from=2025&year_to=2020",
		"/api/v1/browse/albums?artist_id=invalid",
		"/api/v1/browse/albums?sort=unknown",
	}
	for _, url := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		assert.Equal(t, http.StatusBadRequest, w.Code, "url: %s", url)
	}

	albumID := uuid.New()
	artistID := uuid.New()
	now := time.Now().UTC()

	mock.ExpectQuery(`SELECT COUNT\(DISTINCT a\.id\) FROM albums a WHERE`).
		WithArgs("rock", 2020, 2025, "ep").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(3)))
	mock.ExpectQuery(`ORDER BY a\.release_date ASC NULLS LAST, a\.created_at ASC, a\.id ASC[\s\S]*LIMIT \$5 OFFSET \$6`).
		WithArgs("rock", 2020, 2025, "ep", 1, 1).
		WillReturnRows(sqlmock.NewRows(albumColumns()).
			AddRow(albumID, artistID, nil, nil, "EP One", "ep-one", nil, nil, "ep", int64(4), int64(250), now))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/albums?genre=rock&year_from=2020&year_to=2025&release_type=ep&sort=release_date_asc&limit=1&offset=1", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success bool                    `json:"success"`
		Data    PageResponse[AlbumItem] `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.Equal(t, int64(3), body.Data.Total)
	assert.Equal(t, 1, body.Data.Limit)
	assert.Equal(t, 1, body.Data.Offset)
	assert.True(t, body.Data.HasMore)
	require.Len(t, body.Data.Items, 1)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_Artists_ValidationAndSuccess(t *testing.T) {
	r, mock, cleanup := setupBrowseRouter(t)
	defer cleanup()

	for _, url := range []string{
		"/api/v1/browse/artists?country=IRN",
		"/api/v1/browse/artists?sort=bad",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		assert.Equal(t, http.StatusBadRequest, w.Code, "url: %s", url)
	}

	artistID := uuid.New()
	country := "IR"
	now := time.Now().UTC()

	mock.ExpectQuery(`SELECT COUNT\(DISTINCT ar\.id\) FROM artists ar WHERE`).
		WithArgs("pop", "IR").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))
	mock.ExpectQuery(`ORDER BY ar\.created_at DESC, ar\.id DESC[\s\S]*LIMIT \$3 OFFSET \$4`).
		WithArgs("pop", "IR", 10, 0).
		WillReturnRows(sqlmock.NewRows(artistColumns()).
			AddRow(artistID, "Artist Two", "artist-two", nil, &country, false, int64(500), int64(1), int64(3), now))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/artists?genre=pop&country=ir&sort=newest&limit=10&offset=0", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success bool                     `json:"success"`
		Data    PageResponse[ArtistItem] `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.Equal(t, int64(1), body.Data.Total)
	assert.False(t, body.Data.HasMore)
	require.Len(t, body.Data.Items, 1)
	assert.Equal(t, artistID, body.Data.Items[0].ID)
	assert.NoError(t, mock.ExpectationsWereMet())
}
