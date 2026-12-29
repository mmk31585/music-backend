package player

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/platform/events"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type stubStorage struct {
	statErr   error
	statCalls int
	url       string
	urlErr    error
	objData   []byte
}

func (s *stubStorage) Upload(context.Context, string, io.Reader, int64, string) error { return nil }
func (s *stubStorage) Delete(context.Context, string) error                           { return nil }
func (s *stubStorage) Exists(context.Context, string) (bool, error)                   { return s.statErr == nil, nil }
func (s *stubStorage) Copy(context.Context, string, string) error                     { return nil }
func (s *stubStorage) Get(context.Context, string) ([]byte, error)                    { return nil, nil }
func (s *stubStorage) GetObject(context.Context, string) (io.ReadCloser, error)       { return nil, nil }
func (s *stubStorage) GetObjectRange(_ context.Context, _ string, start, length int64) (io.ReadCloser, error) {
	if s.objData == nil {
		return nil, nil
	}
	if start >= int64(len(s.objData)) {
		return io.NopCloser(&emptyReader{}), nil
	}
	end := start + length
	if length <= 0 || end > int64(len(s.objData)) {
		end = int64(len(s.objData))
	}
	return io.NopCloser(&sliceReader{data: s.objData[start:end]}), nil
}
func (s *stubStorage) Stat(context.Context, string) (platformstorage.ObjectInfo, error) {
	s.statCalls++
	if s.statErr != nil {
		return platformstorage.ObjectInfo{}, s.statErr
	}
	size := int64(123)
	ct := "audio/mpeg"
	if len(s.objData) > 0 {
		size = int64(len(s.objData))
		ct = "image/jpeg"
	}
	return platformstorage.ObjectInfo{Size: size, ContentType: ct}, nil
}

type emptyReader struct{}

func (e *emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

type sliceReader struct {
	data []byte
	pos  int
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}
func (s *stubStorage) GetURL(context.Context, string) (string, error) {
	if s.urlErr != nil {
		return "", s.urlErr
	}
	return s.url, nil
}
func (s *stubStorage) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}

func TestResolveAudioStorageKey(t *testing.T) {
	svc := NewService(nil, nil, nil, zap.NewNop(), "proxy")

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"legacy uploads url", "http://localhost:8080/uploads/track-audio/file.mp3", "track-audio/file.mp3", false},
		{"s3 path style bucket with catalog-audio", "http://minio:9000/music-media/catalog-audio/id/file.mp3", "catalog-audio/id/file.mp3", false},
		{"s3 path style bucket with catalog-covers", "https://s3.example.com/music-media/catalog-covers/id/cover.jpg", "catalog-covers/id/cover.jpg", false},
		{"s3 path style bucket with ingestion-audio", "https://s3.example.com/music-media/ingestion-audio/draft.mp3", "ingestion-audio/draft.mp3", false},
		{"s3 path style bucket with track-covers", "https://s3.example.com/music-media/track-covers/c.jpg", "track-covers/c.jpg", false},
		{"s3 path style bucket with uploads wrapper", "https://s3.example.com/music-media/uploads/custom/a.mp3", "custom/a.mp3", false},
		{"s3 path style bucket with media wrapper", "https://s3.example.com/music-media/media/custom/a.mp3", "custom/a.mp3", false},
		{"s3 path style bucket with unknown prefix", "https://s3.example.com/my-bucket/other/a.mp3", "other/a.mp3", false},
		{"bare key preserved", "catalog-audio/id/file.mp3", "catalog-audio/id/file.mp3", false},
		{"bare custom key preserved", "custom/file.mp3", "custom/file.mp3", false},
		{"reject traversal", "http://localhost:8080/uploads/../../etc/passwd", "", true},
		{"empty", "", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.ResolveAudioStorageKey(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestGetAdminPlaybackTrack_AllowsPrivateTrack(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, &stubStorage{}, nil, zap.NewNop(), "proxy")
	trackID := uuid.NewString()
	now := time.Now()

	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Private Song", "", "", "", nil, "catalog-audio/a.mp3", "", "", nil, false, now))

	track, err := svc.GetAdminPlaybackTrack(context.Background(), trackID)
	require.NoError(t, err)
	assert.False(t, track.IsPublic)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBuildPlaybackResponse_Modes(t *testing.T) {
	ctx := context.Background()
	track := &PlaybackTrack{ID: "t1", AudioURL: "https://s3.example.com/bucket/catalog-audio/a.mp3"}

	redirectOK := NewService(nil, &stubStorage{url: "https://presigned/a.mp3"}, nil, zap.NewNop(), "redirect")
	assert.Equal(t, "https://presigned/a.mp3", redirectOK.BuildPlaybackResponse(ctx, track).StreamURL)

	redirectFail := NewService(nil, &stubStorage{statErr: platformstorage.ErrNotFound}, nil, zap.NewNop(), "redirect")
	assert.Equal(t, "/api/v1/player/tracks/t1/stream", redirectFail.BuildPlaybackResponse(ctx, track).StreamURL)

	proxy := NewService(nil, &stubStorage{}, nil, zap.NewNop(), "proxy")
	assert.Equal(t, "/api/v1/player/tracks/t1/stream", proxy.BuildPlaybackResponse(ctx, track).StreamURL)
	assert.Equal(t, "/api/v1/player/tracks/t1/stream", proxy.BuildPlaybackResponse(ctx, &PlaybackTrack{ID: "t1", AudioURL: "catalog-audio/a.mp3"}).StreamURL)
	assert.Equal(t, "/api/v1/public/media/audio/t1", proxy.BuildPlaybackResponse(ctx, &PlaybackTrack{ID: "t1", AudioURL: "/api/v1/public/media/audio/t1"}).StreamURL)
}

type notifyPublisher struct {
	done chan events.Event
}

func (p *notifyPublisher) Publish(_ context.Context, event events.Event) error {
	p.done <- event
	return nil
}

func TestRecordPlay_SkipsHistoryInsertForInvalidUserUUID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	mock.ExpectExec(`UPDATE tracks SET play_count`).WithArgs("track-1").WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, repo.RecordPlay(context.Background(), "track-1", "not-a-uuid", 30, false))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRecordPlay_ValidUserUsesSingleAtomicCTE(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	trackID := uuid.NewString()
	userID := uuid.NewString()
	mock.ExpectExec(`WITH updated AS`).
		WithArgs(trackID, userID, 42, true).
		WillReturnResult(sqlmock.NewResult(0, 1))

	require.NoError(t, repo.RecordPlay(context.Background(), trackID, userID, 42, true))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStreamTrack_RedirectMode_DispatchesPlayAsync(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	trackID := uuid.NewString()
	userID := uuid.NewString()
	now := time.Now()
	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "", "", nil, true, now))

	mock.ExpectExec(`WITH updated AS`).
		WithArgs(trackID, userID, 0, false).
		WillDelayFor(150 * time.Millisecond).
		WillReturnResult(sqlmock.NewResult(0, 1))

	pub := &notifyPublisher{done: make(chan events.Event, 1)}
	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, &stubStorage{url: "https://presigned.example.com/a.mp3"}, pub, zap.NewNop(), "redirect")
	h := NewHandler(svc, nil)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: trackID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/stream", nil)
	c.Set(auth.UserIDContextKey, userID)

	start := time.Now()
	h.StreamTrack(c)
	elapsed := time.Since(start)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "https://presigned.example.com/a.mp3", w.Header().Get("Location"))
	assert.Less(t, elapsed, 100*time.Millisecond, "302 redirect must not block on play recording")

	select {
	case ev := <-pub.done:
		played, ok := ev.(events.TrackPlayedEvent)
		require.True(t, ok)
		assert.Equal(t, "redirect", played.Source)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async TrackPlayed event")
	}

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStreamTrack_RedirectModeReturns302(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	trackID := uuid.NewString()
	now := time.Now()
	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "", "", nil, true, now))

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, &stubStorage{url: "https://presigned.example.com/a.mp3"}, nil, zap.NewNop(), "redirect")
	h := NewHandler(svc, nil)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: trackID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/stream", nil)

	h.StreamTrack(c)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "https://presigned.example.com/a.mp3", w.Header().Get("Location"))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStreamTrack_StatErrorsMapTo404And503(t *testing.T) {
	cases := []struct {
		name     string
		statErr  error
		wantCode int
	}{
		{"not found returns 404", platformstorage.ErrNotFound, http.StatusNotFound},
		{"upstream outage returns 503", errors.New("s3 503 unavailable"), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()

			trackID := uuid.NewString()
			now := time.Now()
			mock.ExpectQuery(`FROM tracks t`).
				WithArgs(trackID).
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "title", "artist_id", "artist_name", "album_id", "album_title",
					"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
				}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "", "", nil, true, now))

			repo := NewRepository(sqlx.NewDb(db, "pgx"))
			svc := NewService(repo, &stubStorage{statErr: tc.statErr}, nil, zap.NewNop(), "proxy")
			h := NewHandler(svc, nil)

			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Params = gin.Params{{Key: "id", Value: trackID}}
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/stream", nil)

			h.StreamTrack(c)

			assert.Equal(t, tc.wantCode, w.Code)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestBuildPlaybackResponse_RedirectSkipsStat(t *testing.T) {
	st := &stubStorage{url: "https://presigned.example.com/a.mp3"}
	svc := NewService(nil, st, nil, zap.NewNop(), "redirect")
	track := &PlaybackTrack{ID: "t1", AudioURL: "catalog-audio/a.mp3"}

	resp := svc.BuildPlaybackResponse(context.Background(), track)
	assert.Equal(t, "https://presigned.example.com/a.mp3", resp.StreamURL)
	assert.Equal(t, 0, st.statCalls, "redirect presign must not call S3 Stat")
}

func TestStreamTrack_RedirectMode_SkipsStatAndSetsNoStore(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	trackID := uuid.NewString()
	now := time.Now()
	mock.ExpectQuery(`FROM tracks t`).
		WithArgs(trackID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "artist_id", "artist_name", "album_id", "album_title",
			"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
		}).AddRow(trackID, "Public Song", "", "", "", nil, "catalog-audio/a.mp3", "", "", nil, true, now))

	st := &stubStorage{url: "https://presigned.example.com/a.mp3"}
	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo, st, nil, zap.NewNop(), "redirect")
	h := NewHandler(svc, nil)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: trackID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/stream", nil)

	h.StreamTrack(c)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "https://presigned.example.com/a.mp3", w.Header().Get("Location"))
	assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, 0, st.statCalls, "redirect stream must not call S3 Stat")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStreamCoverTrack_RedirectAndCacheControl(t *testing.T) {
	cases := []struct {
		name         string
		mode         string
		isPublic     bool
		authorized   bool
		coverKey     string
		wantCode     int
		wantCC       string
		wantStatCall int
	}{
		{"redirect public", "redirect", true, false, "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg", http.StatusFound, "public, max-age=300", 0},
		{"redirect private authorized", "redirect", false, true, "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg", http.StatusFound, "private, max-age=300", 0},
		{"redirect private unauthorized", "redirect", false, false, "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg", http.StatusForbidden, "", 0},
		{"proxy public ULID immutable", "proxy", true, false, "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg", http.StatusOK, "public, max-age=31536000, immutable", 1},
		{"proxy public plain", "proxy", true, false, "track-covers/cover.jpg", http.StatusOK, "public, max-age=86400", 1},
		{"proxy private authorized", "proxy", false, true, "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg", http.StatusOK, "private, max-age=3600", 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()

			trackID := uuid.NewString()
			userID := uuid.NewString()
			now := time.Now()
			mock.ExpectQuery(`FROM tracks t`).
				WithArgs(trackID).
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "title", "artist_id", "artist_name", "album_id", "album_title",
					"audio_url", "cover_url", "cover_key", "duration_seconds", "is_public", "created_at",
				}).AddRow(trackID, "Song", "", "", "", nil, "catalog-audio/a.mp3", "", tc.coverKey, nil, tc.isPublic, now))

			if !tc.isPublic {
				mock.ExpectQuery(`SELECT EXISTS`).
					WithArgs(userID, trackID).
					WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.authorized))
			}

			st := &stubStorage{
				url:     "https://presigned.example.com/cover.jpg",
				objData: []byte("fake-jpeg"),
			}
			repo := NewRepository(sqlx.NewDb(db, "pgx"))
			svc := NewService(repo, st, nil, zap.NewNop(), tc.mode)
			h := NewHandler(svc, nil)

			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Params = gin.Params{{Key: "id", Value: trackID}}
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/"+trackID+"/cover", nil)
			if !tc.isPublic {
				c.Set(auth.UserIDContextKey, userID)
			}

			h.StreamCoverTrack(c)

			assert.Equal(t, tc.wantCode, w.Code)
			if tc.wantCC != "" {
				assert.Equal(t, tc.wantCC, w.Header().Get("Cache-Control"))
			}
			assert.Equal(t, tc.wantStatCall, st.statCalls)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
