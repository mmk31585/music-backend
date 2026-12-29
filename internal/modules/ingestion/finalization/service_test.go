package finalization

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

func TestSplitGenres_SeparatorsAndNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Rap/Hip Hop", []string{"Rap", "Hip-Hop"}},
		{"(7)Hip-Hop / Rap; R&B", []string{"Hip-Hop", "Rap", "R&B"}},
		{"پاپ، راک / سنتی", []string{"پاپ", "راک", "سنتی"}},
		{"Pop, pop / POP", []string{"Pop"}},
		{"   / , ;  ", nil},
	}
	for _, tc := range cases {
		got := splitGenres(tc.in)
		if len(tc.want) == 0 && len(got) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitGenres(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

type mockStorage struct {
	copyFn   func(ctx context.Context, srcKey, dstKey string) error
	getURLFn func(ctx context.Context, key string) (string, error)
}

func (m *mockStorage) GetURL(ctx context.Context, key string) (string, error) {
	if m.getURLFn != nil {
		return m.getURLFn(ctx, key)
	}
	return "/storage/" + key, nil
}
func (m *mockStorage) Exists(ctx context.Context, key string) (bool, error) { return true, nil }
func (m *mockStorage) Copy(ctx context.Context, srcKey, dstKey string) error {
	if m.copyFn != nil {
		return m.copyFn(ctx, srcKey, dstKey)
	}
	return nil
}
func (m *mockStorage) Upload(ctx context.Context, key string, _ io.Reader, _ int64, _ string) error {
	return nil
}
func (m *mockStorage) Delete(ctx context.Context, _ string) error          { return nil }
func (m *mockStorage) Get(ctx context.Context, key string) ([]byte, error) { return nil, nil }
func (m *mockStorage) PresignPut(ctx context.Context, key string, contentType string, ttl time.Duration) (string, error) {
	return "http://presigned-url.example.com/" + key, nil
}

func (m *mockStorage) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader([]byte("mock audio data"))), nil
}

func (m *mockStorage) GetObjectRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader([]byte("mock audio data"))), nil
}

func (m *mockStorage) Stat(ctx context.Context, key string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{}, nil
}

func TestSplitGenres(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"", 0},
		{"Rock", 1},
		{"Rock, Pop", 2},
		{" Rock , Pop , Jazz ", 3},
		{",Rock,,Pop,", 2},
	}
	for _, tt := range tests {
		got := splitGenres(tt.input)
		if len(got) != tt.want {
			t.Errorf("splitGenres(%q) = %d items, want %d", tt.input, len(got), tt.want)
		}
	}
}

func TestExtractStorageKey(t *testing.T) {
	tests := []struct {
		url     string
		baseURL string
		want    string
	}{
		{"/storage/ingestion-audio/file.mp3", "/storage", "ingestion-audio/file.mp3"},
		{"https://cdn.example.com/ingestion-audio/file.mp3", "https://cdn.example.com", "ingestion-audio/file.mp3"},
		{"/ingestion-audio/file.mp3", "", "ingestion-audio/file.mp3"},
	}
	for _, tt := range tests {
		got := extractStorageKey(tt.url, tt.baseURL)
		if got != tt.want {
			t.Errorf("extractStorageKey(%q, %q) = %q, want %q", tt.url, tt.baseURL, got, tt.want)
		}
	}
}

func TestStrPtr(t *testing.T) {
	if v := strPtr(""); v != nil {
		t.Error("expected nil for empty string")
	}
	if v := strPtr("hello"); v == nil || *v != "hello" {
		t.Error("expected pointer to hello")
	}
}

func TestFinalize_InvalidStatus(t *testing.T) {
	s := &Service{logger: zap.NewNop()}
	_, err := s.Finalize(context.Background(), "draft-1", "pending", "audio/file.mp3", "mp3", `{}`)
	if err == nil {
		t.Fatal("expected error for non-accepted status")
	}
}

func TestFinalize_NoMetadata(t *testing.T) {
	s := &Service{logger: zap.NewNop()}
	_, err := s.Finalize(context.Background(), "draft-1", "accepted", "audio/file.mp3", "mp3", "")
	if err == nil {
		t.Fatal("expected error for missing metadata")
	}
}

func TestFinalize_ArtistLink(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	store := &mockStorage{}
	s := NewService(sqlxDB, store, zap.NewNop())

	meta := `{
		"artist": {"action": "link", "existingId": "550e8400-e29b-41d4-a716-446655440000", "name": "Test Artist"},
		"album": {"action": "skip"},
		"track": {"title": "Test Track", "durationSeconds": 180, "trackNumber": 1, "explicit": false}
	}`

	mock.ExpectQuery(`SELECT asset_type, url FROM ingestion_draft_assets WHERE`).
		WithArgs("draft-1").
		WillReturnRows(sqlmock.NewRows([]string{"asset_type", "url"}))

	mock.ExpectBegin()

	mock.ExpectQuery(`SELECT slug FROM tracks WHERE artist_id = \$1 AND slug LIKE \$2`).
		WithArgs("550e8400-e29b-41d4-a716-446655440000", "test-track%").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}))

	mock.ExpectQuery(`INSERT INTO tracks`).
		WithArgs("550e8400-e29b-41d4-a716-446655440000", nil, "Test Track", "test-track", 180, 1, false, "/storage/catalog-audio/550e8400-e29b-41d4-a716-446655440000/draft-1-file.mp3", nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("660e8400-e29b-41d4-a716-446655440001"))

	mock.ExpectExec(`INSERT INTO track_artists`).
		WithArgs("660e8400-e29b-41d4-a716-446655440001", "550e8400-e29b-41d4-a716-446655440000", "primary", 1).
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectExec(`UPDATE ingestion_drafts`).
		WithArgs("published", "550e8400-e29b-41d4-a716-446655440000", nil, "660e8400-e29b-41d4-a716-446655440001", "draft-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectCommit()

	result, err := s.Finalize(context.Background(), "draft-1", "accepted", "ingestion-audio/draft-1-file.mp3", "mp3", meta)
	if err != nil {
		t.Fatal(err)
	}
	if result.ArtistID != "550e8400-e29b-41d4-a716-446655440000" {
		t.Errorf("expected artist ID 550e8400..., got %s", result.ArtistID)
	}
	if result.AlbumID != "" {
		t.Errorf("expected empty AlbumID when album skipped, got %s", result.AlbumID)
	}
}

func TestFinalize_CreateArtistAndAlbum(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	store := &mockStorage{}
	s := NewService(sqlxDB, store, zap.NewNop())

	meta := `{
		"artist": {"action": "create", "name": "New Artist", "bio": "Great artist", "country": "US"},
		"album": {"action": "create", "title": "New Album", "releaseYear": 2024, "coverUrl": "https://img/cover.jpg"},
		"track": {"title": "New Track", "durationSeconds": 240, "trackNumber": 1, "explicit": true, "genre": "Rock, Pop"}
	}`

	mock.ExpectQuery(`SELECT asset_type, url FROM ingestion_draft_assets WHERE`).
		WithArgs("draft-2").
		WillReturnRows(sqlmock.NewRows([]string{"asset_type", "url"}))

	mock.ExpectBegin()

	mock.ExpectQuery(`INSERT INTO artists`).
		WithArgs("New Artist", "new-artist", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("aa0e8400-e29b-41d4-a716-446655440000"))

	mock.ExpectQuery(`INSERT INTO albums`).
		WithArgs("aa0e8400-e29b-41d4-a716-446655440000", "New Album", "new-album", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "album").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("bb0e8400-e29b-41d4-a716-446655440001"))

	mock.ExpectExec(`INSERT INTO album_artists`).
		WithArgs("bb0e8400-e29b-41d4-a716-446655440001", "aa0e8400-e29b-41d4-a716-446655440000").
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectQuery(`INSERT INTO genres`).
		WithArgs(sqlmock.AnyArg(), "Rock", "rock", sqlmock.AnyArg(), "Pop", "pop").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("cc0e8400-e29b-41d4-a716-446655440002").AddRow("dd0e8400-e29b-41d4-a716-446655440003"))

	mock.ExpectQuery(`SELECT slug FROM tracks WHERE artist_id = \$1 AND slug LIKE \$2`).
		WithArgs("aa0e8400-e29b-41d4-a716-446655440000", "new-track%").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}))

	mock.ExpectQuery(`INSERT INTO tracks`).
		WithArgs("aa0e8400-e29b-41d4-a716-446655440000", sqlmock.AnyArg(), "New Track", "new-track", 240, 1, true, "/storage/catalog-audio/aa0e8400-e29b-41d4-a716-446655440000/draft-2-file.mp3", nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("ee0e8400-e29b-41d4-a716-446655440004"))

	mock.ExpectExec(`INSERT INTO track_artists`).
		WithArgs("ee0e8400-e29b-41d4-a716-446655440004", "aa0e8400-e29b-41d4-a716-446655440000", "primary", 1).
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectExec(`INSERT INTO track_genres`).
		WithArgs("ee0e8400-e29b-41d4-a716-446655440004", "cc0e8400-e29b-41d4-a716-446655440002", "dd0e8400-e29b-41d4-a716-446655440003").
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectExec(`UPDATE ingestion_drafts`).
		WithArgs("published", "aa0e8400-e29b-41d4-a716-446655440000", "bb0e8400-e29b-41d4-a716-446655440001", "ee0e8400-e29b-41d4-a716-446655440004", "draft-2").
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectCommit()

	result, err := s.Finalize(context.Background(), "draft-2", "accepted", "ingestion-audio/draft-2-file.mp3", "mp3", meta)
	if err != nil {
		t.Fatal(err)
	}
	if result.ArtistID != "aa0e8400-e29b-41d4-a716-446655440000" {
		t.Errorf("expected artist ID, got %s", result.ArtistID)
	}
	if result.AlbumID != "bb0e8400-e29b-41d4-a716-446655440001" {
		t.Errorf("expected album ID, got %s", result.AlbumID)
	}
	if result.TrackID != "ee0e8400-e29b-41d4-a716-446655440004" {
		t.Errorf("expected track ID, got %s", result.TrackID)
	}
}

func TestFinalize_StorageCopyFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	store := &mockStorage{
		copyFn: func(ctx context.Context, srcKey, dstKey string) error {
			return errors.New("storage unavailable")
		},
	}
	s := NewService(sqlxDB, store, zap.NewNop())

	meta := `{
		"artist": {"action": "link", "existingId": "550e8400-e29b-41d4-a716-446655440000", "name": "Test"},
		"album": {"action": "skip"},
		"track": {"title": "Test", "durationSeconds": 100, "trackNumber": 1}
	}`

	mock.ExpectQuery(`SELECT asset_type, url FROM ingestion_draft_assets WHERE`).
		WithArgs("draft-3").
		WillReturnRows(sqlmock.NewRows([]string{"asset_type", "url"}))

	mock.ExpectBegin()
	mock.ExpectRollback()

	_, err = s.Finalize(context.Background(), "draft-3", "accepted", "ingestion-audio/file.mp3", "mp3", meta)
	if err == nil || !errorContains(err, "storage unavailable") {
		t.Fatalf("expected storage error, got: %v", err)
	}
}

func TestFinalize_DBInsertFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	store := &mockStorage{}
	s := NewService(sqlxDB, store, zap.NewNop())

	meta := `{
		"artist": {"action": "create", "name": "Fail Artist"},
		"album": {"action": "skip"},
		"track": {"title": "Fail Track", "durationSeconds": 100}
	}`

	mock.ExpectQuery(`SELECT asset_type, url FROM ingestion_draft_assets WHERE`).
		WithArgs("draft-4").
		WillReturnRows(sqlmock.NewRows([]string{"asset_type", "url"}))

	mock.ExpectBegin()

	mock.ExpectQuery(`INSERT INTO artists`).
		WillReturnError(errors.New("duplicate slug"))

	mock.ExpectRollback()

	_, err = s.Finalize(context.Background(), "draft-4", "accepted", "ingestion-audio/file.mp3", "mp3", meta)
	if err == nil {
		t.Fatal("expected error on insert failure")
	}
}

func errorContains(err error, s string) bool {
	if err == nil {
		return false
	}
	return len(err.Error()) >= len(s) && containsStr(err.Error(), s)
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestIsExternalURL(t *testing.T) {
	db, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	sqlxDB := sqlx.NewDb(db, "pgx")

	store := &mockStorage{getURLFn: func(ctx context.Context, key string) (string, error) {
		return "https://api.example.com/storage", nil
	}}
	s := NewService(sqlxDB, store, zap.NewNop())

	base := "https://api.example.com/storage"

	tests := []struct {
		name string
		url  string
		want bool
	}{
		{name: "https same base is internal", url: base + "/covers/foo.jpg", want: false},
		{name: "http same base is internal (was buggy)", url: "http://api.example.com/storage/covers/foo.jpg", want: false},
		{name: "https external is external", url: "https://other.com/covers/foo.jpg", want: true},
		{name: "http external is external", url: "http://other.com/covers/foo.jpg", want: true},
		{name: "relative path is internal", url: "/storage/covers/foo.jpg", want: false},
		{name: "empty url is internal", url: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s.isExternalURL(tt.url); got != tt.want {
				t.Fatalf("isExternalURL(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestGetBaseURLPrefix_StripsQuery(t *testing.T) {
	store := &mockStorage{getURLFn: func(ctx context.Context, key string) (string, error) {
		return "https://bucket.s3.amazonaws.com/?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=abc", nil
	}}
	s := &Service{storage: store, logger: zap.NewNop()}
	got := s.getBaseURLPrefix(context.Background())
	want := "https://bucket.s3.amazonaws.com"
	if got != want {
		t.Errorf("getBaseURLPrefix() = %q, want %q", got, want)
	}
}

func TestDetectLyricsLanguage(t *testing.T) {
	tests := []struct {
		provided string
		content  string
		want     string
	}{
		{"", "سلام دنیا\nمن اینجا هستم", "fa"},
		{"", "[00:01.00]در شب تاریک", "fa"},
		{"", "Hello world", "en"},
		{"tr", "سلام دنیا", "tr"},
	}
	for _, tt := range tests {
		if got := detectLyricsLanguage(tt.provided, tt.content); got != tt.want {
			t.Errorf("detectLyricsLanguage(%q, %q) = %q, want %q", tt.provided, tt.content, got, tt.want)
		}
	}
}

func TestFinalize_SlugCollisionAndPersianLyricsAndCoverNoSelfCopy(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	var copyCalls [][2]string
	store := &mockStorage{
		getURLFn: func(ctx context.Context, key string) (string, error) {
			return "https://cdn.example.com/" + key + "?X-Amz-Signature=sig", nil
		},
		copyFn: func(ctx context.Context, srcKey, dstKey string) error {
			copyCalls = append(copyCalls, [2]string{srcKey, dstKey})
			return nil
		},
	}
	s := NewService(sqlx.NewDb(db, "pgx"), store, zap.NewNop())

	meta := `{
		"artist": {"action": "link", "existingId": "550e8400-e29b-41d4-a716-446655440000", "name": "Test Artist"},
		"album": {"action": "skip"},
		"track": {"title": "Test Track", "durationSeconds": 180, "trackNumber": 1, "explicit": false, "lyrics": "سلام دنیا"}
	}`

	mock.ExpectQuery(`SELECT asset_type, url FROM ingestion_draft_assets WHERE`).
		WithArgs("draft-9").
		WillReturnRows(sqlmock.NewRows([]string{"asset_type", "url"}).
			AddRow("cover", "https://cdn.example.com/track-covers/noextcover?X-Amz-Signature=sig"))

	mock.ExpectBegin()

	mock.ExpectQuery(`SELECT slug FROM tracks WHERE artist_id = \$1 AND slug LIKE \$2`).
		WithArgs("550e8400-e29b-41d4-a716-446655440000", "test-track%").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}).AddRow("test-track"))

	mock.ExpectQuery(`INSERT INTO tracks \(.*status, published_at.*\) VALUES \(.*, TRUE, 'published', NOW\(\)\)`).
		WithArgs("550e8400-e29b-41d4-a716-446655440000", nil, "Test Track", "test-track-2", 180, 1, false, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("660e8400-e29b-41d4-a716-446655440001"))

	mock.ExpectExec(`INSERT INTO track_artists`).
		WithArgs("660e8400-e29b-41d4-a716-446655440001", "550e8400-e29b-41d4-a716-446655440000", "primary", 1).
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectExec(`INSERT INTO lyrics`).
		WithArgs("660e8400-e29b-41d4-a716-446655440001", "fa", "plain", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectExec(`UPDATE ingestion_drafts`).
		WithArgs("published", "550e8400-e29b-41d4-a716-446655440000", nil, "660e8400-e29b-41d4-a716-446655440001", "draft-9").
		WillReturnResult(sqlmock.NewResult(0, 1))

	mock.ExpectCommit()

	if _, err := s.Finalize(context.Background(), "draft-9", "accepted", "ingestion-audio/draft-9-file.mp3", "mp3", meta); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if len(copyCalls) != 2 {
		t.Fatalf("expected 2 copy calls (audio + cover), got %v", copyCalls)
	}
	if copyCalls[1][0] == copyCalls[1][1] {
		t.Fatalf("cover self-copy detected: %v", copyCalls[1])
	}
	if copyCalls[1][0] != "track-covers/noextcover" {
		t.Errorf("unexpected cover src key: %q, want %q", copyCalls[1][0], "track-covers/noextcover")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
