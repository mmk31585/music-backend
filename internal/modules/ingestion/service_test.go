package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"go.uber.org/zap"
)

func TestExtractMetadata_WithFullTags(t *testing.T) {
	data := buildMP3WithTagsAndCover()

	result, err := extractMetadata("test.mp3", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("extractMetadata failed: %v", err)
	}
	if result == nil || result.Tags == nil {
		t.Fatal("expected non-nil result and tags")
	}

	tags := result.Tags

	if tags.Title != testTitle {
		t.Errorf("Title = %q, want %q", tags.Title, testTitle)
	}
	if tags.Artist != testArtist {
		t.Errorf("Artist = %q, want %q", tags.Artist, testArtist)
	}
	if tags.Album != testAlbum {
		t.Errorf("Album = %q, want %q", tags.Album, testAlbum)
	}
	if tags.AlbumArtist != testAlbumArtist {
		t.Errorf("AlbumArtist = %q, want %q", tags.AlbumArtist, testAlbumArtist)
	}
	if tags.Genre != testGenre {
		t.Errorf("Genre = %q, want %q", tags.Genre, testGenre)
	}
	if tags.Composer != testComposer {
		t.Errorf("Composer = %q, want %q", tags.Composer, testComposer)
	}
	if tags.Comment != testComment {
		t.Errorf("Comment = %q, want %q", tags.Comment, testComment)
	}
	if tags.Year != testYear {
		t.Errorf("Year = %d, want %d", tags.Year, testYear)
	}
	if tags.TrackNumber != testTrackNum {
		t.Errorf("TrackNumber = %d, want %d", tags.TrackNumber, testTrackNum)
	}
	if tags.TrackTotal != testTrackTotal {
		t.Errorf("TrackTotal = %d, want %d", tags.TrackTotal, testTrackTotal)
	}
	if tags.DiscNumber != testDiscNum {
		t.Errorf("DiscNumber = %d, want %d", tags.DiscNumber, testDiscNum)
	}
	if tags.DiscTotal != testDiscTotal {
		t.Errorf("DiscTotal = %d, want %d", tags.DiscTotal, testDiscTotal)
	}

	if !strings.Contains(tags.Lyrics, "Test lyrics") {
		t.Errorf("Lyrics should contain 'Test lyrics', got %q", tags.Lyrics)
	}
}

func TestExtractMetadata_WithEmbeddedCover(t *testing.T) {
	data := buildMP3WithTagsAndCover()

	result, err := extractMetadata("test.mp3", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("extractMetadata failed: %v", err)
	}

	if !result.Tags.HasCoverArt {
		t.Error("expected HasCoverArt to be true")
	}
	if len(result.CoverArt) == 0 {
		t.Error("expected non-empty CoverArt bytes")
	}
	if result.CoverExt == "" {
		t.Error("expected non-empty CoverExt")
	}
}

func TestExtractMetadata_NoTags(t *testing.T) {
	data := buildNoTagMP3()

	result, err := extractMetadata("test.mp3", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("extractMetadata failed: %v", err)
	}
	if result == nil || result.Tags == nil {
		t.Fatal("expected non-nil result")
	}

	tags := result.Tags

	if tags.Title != "" {
		t.Errorf("Title should be empty for no-tag file, got %q", tags.Title)
	}
	if tags.Artist != "" {
		t.Errorf("Artist should be empty for no-tag file, got %q", tags.Artist)
	}
	if tags.Album != "" {
		t.Errorf("Album should be empty for no-tag file, got %q", tags.Album)
	}
	if tags.Year != 0 {
		t.Errorf("Year should be 0 for no-tag file, got %d", tags.Year)
	}
	if tags.HasCoverArt {
		t.Error("HasCoverArt should be false for no-tag file")
	}
	if len(result.CoverArt) != 0 {
		t.Error("CoverArt should be empty for no-tag file")
	}

	if tags.Format != "mp3" {
		t.Errorf("Format should be mp3, got %q", tags.Format)
	}
}

func TestExtractMetadata_InvalidFormat(t *testing.T) {
	data := []byte("this is not an audio file")

	_, err := extractMetadata("test.txt", bytes.NewReader(data))
	if err == nil {
		t.Fatal("expected error for invalid format")
	}
}

func TestExtractMetadata_EmptyData(t *testing.T) {
	data := []byte{}

	result, err := extractMetadata("test.mp3", bytes.NewReader(data))
	if err != nil && result == nil {
		return
	}
	if result != nil && result.Tags != nil {
		if result.Tags.Title != "" {
			t.Error("expected empty title for empty file")
		}
		return
	}
}

func TestFormatFromExt(t *testing.T) {
	tests := []struct {
		ext      string
		expected string
	}{
		{".mp3", "mp3"},
		{".flac", "flac"},
		{".ogg", "ogg"},
		{".m4a", "aac"},
		{".aac", "aac"},
		{".wav", "wav"},
		{".txt", ""},
		{"", ""},
	}

	for _, tt := range tests {
		result := formatFromExt(tt.ext)
		if result != tt.expected {
			t.Errorf("formatFromExt(%q) = %q, want %q", tt.ext, result, tt.expected)
		}
	}
}

func TestExtractFirstLines(t *testing.T) {
	tests := []struct {
		input    string
		maxLines int
		expected string
	}{
		{"", 3, ""},
		{"single line", 3, "single line"},
		{"line1\nline2\nline3\nline4", 3, "line1\nline2\nline3"},
		{"line1\nline2", 5, "line1\nline2"},
	}

	for _, tt := range tests {
		result := extractFirstLines(tt.input, tt.maxLines)
		if result != tt.expected {
			t.Errorf("extractFirstLines(%q, %d) = %q, want %q", tt.input, tt.maxLines, result, tt.expected)
		}
	}
}

func TestExtractedTagsToJSON(t *testing.T) {
	tags := &ExtractedTags{
		Title:  "Test",
		Artist: "Artist",
		Year:   2024,
	}

	json, err := extractedTagsToJSON(tags)
	if err != nil {
		t.Fatalf("extractedTagsToJSON failed: %v", err)
	}

	if !strings.Contains(json, "Test") {
		t.Errorf("JSON should contain 'Test', got %s", json)
	}
	if !strings.Contains(json, "Artist") {
		t.Errorf("JSON should contain 'Artist', got %s", json)
	}
}

func TestParseExtractedTags(t *testing.T) {
	json := `{"title":"Parsed Title","artist":"Parsed Artist","year":2022}`

	tags := parseExtractedTags(json)
	if tags == nil {
		t.Fatal("expected non-nil tags")
	}
	if tags.Title != "Parsed Title" {
		t.Errorf("Title = %q, want %q", tags.Title, "Parsed Title")
	}
	if tags.Artist != "Parsed Artist" {
		t.Errorf("Artist = %q, want %q", tags.Artist, "Parsed Artist")
	}
	if tags.Year != 2022 {
		t.Errorf("Year = %d, want %d", tags.Year, 2022)
	}
}

func TestSplitArtistNames(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "empty", raw: "   ", want: nil},
		{name: "single english", raw: "Mohsen Chavoshi", want: []string{"Mohsen Chavoshi"}},
		{name: "comma", raw: "Artist A, Artist B, Artist C", want: []string{"Artist A", "Artist B", "Artist C"}},
		{name: "persian comma", raw: "علی یاسینی، رضا بهرام", want: []string{"علی یاسینی", "رضا بهرام"}},
		{name: "feat dot", raw: "Artist A feat. Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "feat colon", raw: "Artist A feat: Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "feat no dot", raw: "Artist A feat Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "ft dot", raw: "Artist A ft. Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "featuring", raw: "Artist A featuring Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "parens feat", raw: "Artist A (feat. Artist B & Artist C)", want: []string{"Artist A", "Artist B", "Artist C"}},
		{name: "brackets feat", raw: "Artist A [ft. Artist B, Artist C]", want: []string{"Artist A", "Artist B", "Artist C"}},
		{name: "comma then feat", raw: "Artist A, feat. Artist B", want: []string{"Artist A", "Artist B"}},
		{name: "symbols", raw: "A & B; C / D + E", want: []string{"A", "B", "C", "D", "E"}},
		{name: "and and x", raw: "Artist A and Artist B x Artist C", want: []string{"Artist A", "Artist B", "Artist C"}},
		{name: "no false split on and/x inside word", raw: "Alexander & Phoenix", want: []string{"Alexander", "Phoenix"}},
		{name: "persian va", raw: "مهراد هیدن و سهراب ام جی", want: []string{"مهراد هیدن", "سهراب ام جی"}},
		{name: "no false split on vav inside persian name", raw: "محسن چاوشی و داریوش", want: []string{"محسن چاوشی", "داریوش"}},
		{name: "persian ba hamrahi", raw: "رضا صادقی با همراهی حامد همایون", want: []string{"رضا صادقی", "حامد همایون"}},
		{name: "persian hamrah ba", raw: "رضا صادقی همراه با حامد همایون", want: []string{"رضا صادقی", "حامد همایون"}},
		{name: "persian ba hozoor", raw: "شادمهر عقیلی با حضور سامی بیگی", want: []string{"شادمهر عقیلی", "سامی بیگی"}},
		{name: "persian feat", raw: "شایع فیت حصین", want: []string{"شایع", "حصین"}},
		{name: "persian parens", raw: "شایع (با همراهی حصین)", want: []string{"شایع", "حصین"}},
		{name: "deduplicate case insensitive", raw: "Artist A feat. artist a & Artist B", want: []string{"Artist A", "Artist B"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitArtistNames(tt.raw)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("SplitArtistNames(%q) = %#v, want %#v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestExtractOriginalFilename(t *testing.T) {
	tests := []struct {
		key     string
		draftID string
		want    string
	}{
		{"ingestion-audio/01JABC-a1b2c3d4e5f60708-my-song.mp3", "01JABC", "my-song.mp3"},
		{"ingestion-audio/01JABC-my-song.mp3", "01JABC", "my-song.mp3"},
		{"ingestion-audio/other-song.mp3", "01JABC", "song.mp3"},
		{"song.mp3", "01JABC", "song.mp3"},
	}
	for _, tt := range tests {
		got := extractOriginalFilename(tt.key, tt.draftID)
		if got != tt.want {
			t.Errorf("extractOriginalFilename(%q, %q) = %q, want %q", tt.key, tt.draftID, got, tt.want)
		}
	}
}

func TestMergeEnrichmentResults(t *testing.T) {
	existing := &enrichment.EnrichmentResult{
		MusicBrainz: &enrichment.MusicBrainzResult{Title: "Old MB Title"},
		Spotify:     &enrichment.SpotifyResult{SpotifyID: "spot-1", AlbumCoverURL: "/local/cover.jpg"},
		Attempted:   true,
		Suggestions: []enrichment.EnrichedSuggestion{
			{Field: "title", Value: "Old MB Title", Source: enrichment.SourceMusicBrainz},
			{Field: "spotify_id", Value: "spot-1", Source: enrichment.SourceSpotify},
			{Field: "lyrics", Value: "old lyrics", Source: enrichment.SourceLRCLib},
		},
		SourceResults: []enrichment.SourceResult{
			{Source: enrichment.SourceMusicBrainz, Status: enrichment.SourceStatusSuccess},
			{Source: enrichment.SourceSpotify, Status: enrichment.SourceStatusSuccess},
			{Source: enrichment.SourceLRCLib, Status: enrichment.SourceStatusFailed},
		},
	}

	incoming := &enrichment.EnrichmentResult{
		LRCLib:    &enrichment.LRCLibResult{PlainLyrics: "new lyrics"},
		Attempted: true,
		Suggestions: []enrichment.EnrichedSuggestion{
			{Field: "lyrics", Value: "new lyrics", Source: enrichment.SourceLRCLib},
		},
		SourceResults: []enrichment.SourceResult{
			{Source: enrichment.SourceLRCLib, Status: enrichment.SourceStatusSuccess},
			{Source: enrichment.SourceMusicBrainz, Status: enrichment.SourceStatusSkipped},
			{Source: enrichment.SourceSpotify, Status: enrichment.SourceStatusSkipped},
			{Source: enrichment.SourceLastFM, Status: enrichment.SourceStatusSkipped},
		},
	}

	merged := mergeEnrichmentResults(existing, incoming, enrichment.EnrichScope{enrichment.SourceLRCLib})
	if merged.Spotify == nil || merged.Spotify.SpotifyID != "spot-1" {
		t.Fatalf("expected existing Spotify result to be preserved, got %+v", merged.Spotify)
	}
	if merged.MusicBrainz == nil || merged.MusicBrainz.Title != "Old MB Title" {
		t.Fatalf("expected existing MusicBrainz result to be preserved, got %+v", merged.MusicBrainz)
	}
	if merged.LRCLib == nil || merged.LRCLib.PlainLyrics != "new lyrics" {
		t.Fatalf("expected new LRCLib result, got %+v", merged.LRCLib)
	}
	if len(merged.Suggestions) != 3 {
		t.Fatalf("expected 3 merged suggestions, got %d: %+v", len(merged.Suggestions), merged.Suggestions)
	}
	for _, s := range merged.Suggestions {
		if s.Field == "lyrics" && s.Value != "new lyrics" {
			t.Errorf("expected updated lyrics suggestion, got %v", s.Value)
		}
	}
	for _, sr := range merged.SourceResults {
		if sr.Source == enrichment.SourceLRCLib && sr.Status != enrichment.SourceStatusSuccess {
			t.Errorf("expected lrclib source status success, got %v", sr.Status)
		}
		if sr.Source == enrichment.SourceSpotify && sr.Status != enrichment.SourceStatusSuccess {
			t.Errorf("expected spotify source status preserved as success, got %v", sr.Status)
		}
	}
}

type fakeStorage struct {
	uploaded map[string][]byte
	deleted  []string
}

func (f *fakeStorage) Upload(_ context.Context, key string, r io.Reader, _ int64, _ string) error {
	if f.uploaded == nil {
		f.uploaded = map[string][]byte{}
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.uploaded[key] = b
	return nil
}
func (f *fakeStorage) Get(_ context.Context, key string) ([]byte, error) { return f.uploaded[key], nil }
func (f *fakeStorage) GetObject(_ context.Context, key string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.uploaded[key])), nil
}
func (f *fakeStorage) GetObjectRange(_ context.Context, key string, _, _ int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.uploaded[key])), nil
}
func (f *fakeStorage) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	delete(f.uploaded, key)
	return nil
}
func (f *fakeStorage) Copy(_ context.Context, _, _ string) error { return nil }
func (f *fakeStorage) Exists(_ context.Context, key string) (bool, error) {
	_, ok := f.uploaded[key]
	return ok, nil
}
func (f *fakeStorage) GetURL(_ context.Context, key string) (string, error) {
	return "https://cdn.example.com/" + key, nil
}
func (f *fakeStorage) PresignPut(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	return "https://cdn.example.com/" + key, nil
}
func (f *fakeStorage) Stat(_ context.Context, _ string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{}, nil
}

type fakeMultipartFile struct {
	*bytes.Reader
}

func (f fakeMultipartFile) Close() error { return nil }

func TestSaveFinalMetadata_AllowedStatuses(t *testing.T) {
	allowed := []DraftStatus{DraftStatusPending, DraftStatusReview, DraftStatusEnrichmentFailed, DraftStatusAccepted}
	for _, st := range allowed {
		t.Run(string(st), func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()

			repo := NewRepository(sqlx.NewDb(db, "pgx"))
			svc := NewService(&fakeStorage{}, repo, nil, nil, zap.NewNop())

			now := time.Now()
			mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
				WithArgs("draft-1").
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "uploaded_by", "original_filename", "file_path", "file_size",
					"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
					"extracted_metadata", "enriched_metadata", "final_metadata",
					"artist_id", "album_id", "track_id", "created_at", "updated_at",
				}).AddRow("draft-1", "u1", "a.mp3", "p", int64(10), nil, nil, "mp3", "", false, st, `{}`, nil, nil, nil, nil, nil, now, now))

			mock.ExpectExec(`UPDATE ingestion_drafts SET final_metadata = \$1::jsonb, status = \$2`).
				WithArgs(sqlmock.AnyArg(), string(DraftStatusAccepted), "draft-1").
				WillReturnResult(sqlmock.NewResult(0, 1))

			err = svc.SaveFinalMetadata(context.Background(), "draft-1", SaveFinalMetadataRequest{})
			if err != nil {
				t.Fatalf("expected status %s to be allowed, got error: %v", st, err)
			}
		})
	}
}

func TestDeleteDraft_AllowsDifferentAdmin(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	store := &fakeStorage{uploaded: map[string][]byte{"ingestion-audio/a.mp3": []byte("audio")}}
	svc := NewService(store, repo, nil, nil, zap.NewNop())

	now := time.Now()
	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
		WithArgs("draft-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"artist_id", "album_id", "track_id", "created_at", "updated_at",
		}).AddRow("draft-1", "uploader-user", "a.mp3", "ingestion-audio/a.mp3", int64(5), nil, nil, "mp3", "", false, DraftStatusReview, `{}`, nil, nil, nil, nil, nil, now, now))

	mock.ExpectQuery(`SELECT .+ FROM ingestion_draft_assets WHERE draft_id = \$1`).
		WithArgs("draft-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "draft_id", "asset_type", "url", "source", "created_at"}))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE import_jobs SET draft_id = NULL WHERE draft_id = \$1`).WithArgs("draft-1").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_draft_assets`).WithArgs("draft-1").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_drafts`).WithArgs("draft-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := svc.DeleteDraft(context.Background(), "draft-1", "other-admin-user"); err != nil {
		t.Fatalf("expected different admin to delete draft, got: %v", err)
	}
}

type failingDeleteStorage struct {
	fakeStorage
	err error
}

func (f *failingDeleteStorage) Delete(_ context.Context, _ string) error {
	return f.err
}

type stubTrackDeleter struct {
	deleted []string
	err     error
}

func (s *stubTrackDeleter) Delete(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return s.err
}

func TestDeleteDraft_MissingStorageObjectIsNonFatal(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	store := &failingDeleteStorage{err: errors.New("NoSuchKey: missing")}
	svc := NewService(store, repo, nil, nil, zap.NewNop())

	now := time.Now()
	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
		WithArgs("draft-missing-obj").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"artist_id", "album_id", "track_id", "created_at", "updated_at",
		}).AddRow("draft-missing-obj", "u1", "a.mp3", "ingestion-audio/missing.mp3", int64(5), nil, nil, "mp3", "", false, DraftStatusReview, `{}`, nil, nil, nil, nil, nil, now, now))

	mock.ExpectQuery(`SELECT .+ FROM ingestion_draft_assets WHERE draft_id = \$1`).
		WithArgs("draft-missing-obj").
		WillReturnRows(sqlmock.NewRows([]string{"id", "draft_id", "asset_type", "url", "source", "created_at"}).
			AddRow("a1", "draft-missing-obj", "cover", "https://cdn.example.com/track-covers/missing.jpg", "embedded", now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE import_jobs SET draft_id = NULL WHERE draft_id = \$1`).WithArgs("draft-missing-obj").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_draft_assets`).WithArgs("draft-missing-obj").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM ingestion_drafts`).WithArgs("draft-missing-obj").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := svc.DeleteDraft(context.Background(), "draft-missing-obj", "admin-1"); err != nil {
		t.Fatalf("expected missing S3 object to be non-fatal, got: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestDeleteDraft_PublishedTrackAlreadyRemovedDraftSucceeds(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	store := &fakeStorage{}
	tracks := &stubTrackDeleter{}
	svc := NewService(store, repo, nil, tracks, zap.NewNop())

	now := time.Now()
	trackID := "track-123"
	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
		WithArgs("draft-pub").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"artist_id", "album_id", "track_id", "created_at", "updated_at",
		}).AddRow("draft-pub", "u1", "a.mp3", "ingestion-audio/a.mp3", int64(5), nil, nil, "mp3", "", false, DraftStatusPublished, `{}`, nil, nil, nil, nil, &trackID, now, now))

	mock.ExpectQuery(`SELECT .+ FROM ingestion_draft_assets WHERE draft_id = \$1`).
		WithArgs("draft-pub").
		WillReturnRows(sqlmock.NewRows([]string{"id", "draft_id", "asset_type", "url", "source", "created_at"}))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE import_jobs SET draft_id = NULL WHERE draft_id = \$1`).WithArgs("draft-pub").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_draft_assets`).WithArgs("draft-pub").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_drafts`).WithArgs("draft-pub").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	if err := svc.DeleteDraft(context.Background(), "draft-pub", "admin-1"); err != nil {
		t.Fatalf("expected published draft delete to succeed when track delete already removed draft, got: %v", err)
	}
	if len(tracks.deleted) != 1 || tracks.deleted[0] != trackID {
		t.Fatalf("expected track %q to be deleted, got: %v", trackID, tracks.deleted)
	}
}

func TestDeleteDraft_NotFoundMapsToErrDraftNotFound(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(&fakeStorage{}, repo, nil, nil, zap.NewNop())

	now := time.Now()
	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
		WithArgs("draft-race").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"artist_id", "album_id", "track_id", "created_at", "updated_at",
		}).AddRow("draft-race", "u1", "a.mp3", "", int64(0), nil, nil, "mp3", "", false, DraftStatusReview, `{}`, nil, nil, nil, nil, nil, now, now))

	mock.ExpectQuery(`SELECT .+ FROM ingestion_draft_assets WHERE draft_id = \$1`).
		WithArgs("draft-race").
		WillReturnRows(sqlmock.NewRows([]string{"id", "draft_id", "asset_type", "url", "source", "created_at"}))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE import_jobs SET draft_id = NULL WHERE draft_id = \$1`).WithArgs("draft-race").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_draft_assets`).WithArgs("draft-race").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM ingestion_drafts`).WithArgs("draft-race").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	err = svc.DeleteDraft(context.Background(), "draft-race", "admin-1")
	if !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("expected ErrDraftNotFound, got: %v", err)
	}
}

func TestListDrafts_SortReviewQueue(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(&fakeStorage{}, repo, nil, nil, zap.NewNop())

	now := time.Now()
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ingestion_drafts`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`ORDER BY CASE d\.status`).
		WithArgs(20, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "original_filename", "file_size", "format",
			"duration_seconds", "status", "file_hash", "stale",
			"extracted_metadata", "created_at", "cover_art_url",
		}).
			AddRow("d-review", "r.mp3", int64(100), "mp3", nil, DraftStatusReview, nil, false, `{}`, now, nil).
			AddRow("d-pending", "p.mp3", int64(100), "mp3", nil, DraftStatusPending, "abc123", false, `{}`, now, nil))

	res, err := svc.ListDrafts(context.Background(), "", 1, 20, "review")
	if err != nil {
		t.Fatalf("ListDrafts failed: %v", err)
	}
	if res.Total != 2 || len(res.Items) != 2 {
		t.Fatalf("unexpected result counts: total=%d len=%d", res.Total, len(res.Items))
	}
	if res.Items[0].ID != "d-review" {
		t.Fatalf("expected review draft first, got %s", res.Items[0].ID)
	}
	if res.Items[0].FileHash != "" {
		t.Fatalf("expected empty file hash for NULL row, got %q", res.Items[0].FileHash)
	}
	if res.Items[1].FileHash != "abc123" {
		t.Fatalf("expected file hash abc123, got %q", res.Items[1].FileHash)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestUploadDraftImage_UsesEntityTypeAndOnlyUpdatesTrackCover(t *testing.T) {
	t.Run("artist image does not overwrite track cover", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		repo := NewRepository(sqlx.NewDb(db, "pgx"))
		store := &fakeStorage{}
		svc := NewService(store, repo, nil, nil, zap.NewNop())

		now := time.Now()
		mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
			WithArgs("draft-1").
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "uploaded_by", "original_filename", "file_path", "file_size",
				"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
				"extracted_metadata", "enriched_metadata", "final_metadata",
				"artist_id", "album_id", "track_id", "created_at", "updated_at",
			}).AddRow("draft-1", "u1", "a.mp3", "p", int64(10), nil, nil, "mp3", "", false, DraftStatusReview, `{}`, nil, nil, nil, nil, nil, now, now))

		url, err := svc.UploadDraftImage(context.Background(), "draft-1", "artist", fakeMultipartFile{bytes.NewReader([]byte("img"))}, ".png")
		if err != nil {
			t.Fatalf("UploadDraftImage failed: %v", err)
		}
		wantKey := "enrichment-images/draft-1-artist.png"
		if _, ok := store.uploaded[wantKey]; !ok {
			t.Fatalf("expected key %q to be uploaded, got keys: %v", wantKey, store.uploaded)
		}
		if len(store.deleted) != 0 {
			t.Fatalf("expected no keys deleted, got: %v", store.deleted)
		}
		if url != "https://cdn.example.com/"+wantKey {
			t.Errorf("url = %q, want %q", url, "https://cdn.example.com/"+wantKey)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet SQL expectations: %v", err)
		}
	})

	t.Run("track image updates draft coverUrl", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		repo := NewRepository(sqlx.NewDb(db, "pgx"))
		store := &fakeStorage{}
		svc := NewService(store, repo, nil, nil, zap.NewNop())

		now := time.Now()
		mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE id = \$1`).
			WithArgs("draft-1").
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "uploaded_by", "original_filename", "file_path", "file_size",
				"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
				"extracted_metadata", "enriched_metadata", "final_metadata",
				"artist_id", "album_id", "track_id", "created_at", "updated_at",
			}).AddRow("draft-1", "u1", "a.mp3", "p", int64(10), nil, nil, "mp3", "", false, DraftStatusReview, `{}`, nil, nil, nil, nil, nil, now, now))

		wantKey := "track-covers/draft-1-track.jpg"
		wantPayload, _ := json.Marshal(map[string]string{"coverUrl": "https://cdn.example.com/" + wantKey})
		mock.ExpectExec(`UPDATE ingestion_drafts SET extracted_metadata = COALESCE\(extracted_metadata, '\{\}'::jsonb\) \|\| \$1::jsonb`).
			WithArgs(string(wantPayload), "draft-1").
			WillReturnResult(sqlmock.NewResult(0, 1))

		url, err := svc.UploadDraftImage(context.Background(), "draft-1", "track", fakeMultipartFile{bytes.NewReader([]byte("img"))}, ".jpg")
		if err != nil {
			t.Fatalf("UploadDraftImage failed: %v", err)
		}
		if _, ok := store.uploaded[wantKey]; !ok {
			t.Fatalf("expected key %q to be uploaded", wantKey)
		}
		if url != "https://cdn.example.com/"+wantKey {
			t.Errorf("url = %q, want %q", url, "https://cdn.example.com/"+wantKey)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet SQL expectations: %v", err)
		}
	})
}
