package ingestion

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestSearchByFileHash(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	rows := sqlmock.NewRows([]string{
		"id", "uploaded_by", "original_filename", "file_path", "file_size",
		"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
		"extracted_metadata", "enriched_metadata", "final_metadata",
		"created_at", "updated_at",
	}).AddRow(
		"draft-1", "user-1", "test.mp3", "/path/file.mp3", int64(1000),
		nil, nil, "mp3", "abc123", false, "published",
		`{}`, nil, nil,
		time.Now(), time.Now(),
	)

	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts d WHERE d\.file_hash = \$1`).
		WithArgs("abc123").
		WillReturnRows(rows)

	result, err := repo.SearchByFileHash(context.Background(), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 result, got %d", len(result))
	}
	if result[0].ID != "draft-1" || result[0].Status != DraftStatusPublished {
		t.Errorf("unexpected first result: %+v", result[0])
	}
}

func TestSearchByFileHash_NoResults(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts d WHERE d\.file_hash = \$1`).
		WithArgs("nonexistent").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"created_at", "updated_at",
		}))

	result, err := repo.SearchByFileHash(context.Background(), "nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 0 {
		t.Fatalf("expected 0 results, got %d", len(result))
	}
}

func TestListStaleDrafts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	now := time.Now()
	rows := sqlmock.NewRows([]string{
		"id", "uploaded_by", "original_filename", "file_path", "file_size",
		"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
		"extracted_metadata", "enriched_metadata", "final_metadata",
		"created_at", "updated_at",
	}).AddRow(
		"draft-1", "user-1", "test.mp3", "/path/file.mp3", int64(1000),
		nil, nil, "mp3", "", true, "pending",
		`{}`, nil, nil,
		now.Add(-48*time.Hour), now.Add(-48*time.Hour),
	)

	mock.ExpectQuery(`SELECT .+ FROM ingestion_drafts WHERE status IN .+ AND updated_at < \$1 AND stale = FALSE ORDER BY updated_at ASC`).
		WithArgs(sqlmock.AnyArg()).
		WillReturnRows(rows)

	cutoff := now.Add(-24 * time.Hour)
	result, err := repo.ListStaleDrafts(context.Background(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 result, got %d", len(result))
	}
}

func TestMarkDraftStale(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	mock.ExpectExec(`UPDATE ingestion_drafts SET stale = TRUE, updated_at = NOW\(\) WHERE id = \$1`).
		WithArgs("draft-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = repo.MarkDraftStale(context.Background(), "draft-1")
	if err != nil {
		t.Fatal(err)
	}
}

func TestCountDraftsByStatus(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	rows := sqlmock.NewRows([]string{"status", "cnt"}).
		AddRow("pending", 5).
		AddRow("review", 3).
		AddRow("published", 10)

	mock.ExpectQuery(`SELECT status, COUNT\(\*\) AS cnt FROM ingestion_drafts GROUP BY status`).
		WillReturnRows(rows)

	result, err := repo.CountDraftsByStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 3 {
		t.Fatalf("expected 3 statuses, got %d", len(result))
	}
	if result[DraftStatusPending] != 5 {
		t.Errorf("expected pending=5, got %d", result[DraftStatusPending])
	}
	if result[DraftStatusReview] != 3 {
		t.Errorf("expected review=3, got %d", result[DraftStatusReview])
	}
}

func TestCountPublishedThisMonth(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ingestion_drafts WHERE status = 'published' AND updated_at >= date_trunc\('month', NOW\(\)\)`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(7))

	result, err := repo.CountPublishedThisMonth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result != 7 {
		t.Errorf("expected 7, got %d", result)
	}
}

func TestUpdateDraftCoverURL_MarshalsJSONSafely(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	coverURL := `https://cdn.example.com/track-covers/id.jpg?X-Amz-Signature="abc"&foo=bar`
	wantJSON := `{"coverUrl":"https://cdn.example.com/track-covers/id.jpg?X-Amz-Signature=\"abc\"\u0026foo=bar"}`

	mock.ExpectExec(`UPDATE ingestion_drafts SET extracted_metadata = COALESCE\(extracted_metadata, '\{\}'::jsonb\) \|\| \$1::jsonb, updated_at = NOW\(\) WHERE id = \$2`).
		WithArgs(wantJSON, "draft-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := repo.UpdateDraftCoverURL(context.Background(), "draft-1", coverURL); err != nil {
		t.Fatalf("UpdateDraftCoverURL failed: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestListDrafts_SortReview_WithSpotifyMetadataNulls(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	now := time.Now()
	coverURL := "https://i.scdn.co/image/ab67616d0000b273example"
	extracted := `{"source":"spotify_metadata","title":"Persian Track","artist":"Test Artist","format":"spotify_metadata","hasCoverArt":true,"coverUrl":"https://i.scdn.co/image/ab67616d0000b273example"}`

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ingestion_drafts`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`COALESCE\(d\.file_hash, ''\) AS file_hash.+ORDER BY CASE d\.status\s+WHEN 'review' THEN 0.+LIMIT \$1\s+OFFSET \$2`).
		WithArgs(50, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "original_filename", "file_size", "format",
			"duration_seconds", "status", "file_hash", "stale",
			"extracted_metadata", "created_at", "cover_art_url",
		}).
			AddRow("draft_spotify-1", "Test Artist - Persian Track.spotify", int64(0), "spotify_metadata", nil, DraftStatusReview, nil, false, extracted, now, coverURL).
			AddRow("draft_audio-1", "track.mp3", int64(12345), "mp3", float64(180), DraftStatusPending, "deadbeef", false, `{"title":"Audio Track"}`, now, nil))

	rows, total, err := repo.ListDrafts(context.Background(), ListDraftsParams{
		Sort:   "review",
		Limit:  50,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("ListDrafts failed: %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("expected total=2 len=2, got total=%d len=%d", total, len(rows))
	}
	if rows[0].FileHash != nil {
		t.Fatalf("expected nil file_hash for spotify metadata draft, got %q", *rows[0].FileHash)
	}
	if rows[0].Format != "spotify_metadata" || rows[0].CoverArtURL == nil || *rows[0].CoverArtURL != coverURL {
		t.Fatalf("unexpected spotify draft row: %+v", rows[0])
	}
	if rows[1].FileHash == nil || *rows[1].FileHash != "deadbeef" {
		t.Fatalf("expected non-empty file_hash for audio draft, got %v", rows[1].FileHash)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestGetDraftByID_CoalescesNullableFileHash(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sqlxDB := sqlx.NewDb(db, "pgx")
	repo := NewRepository(sqlxDB)

	now := time.Now()
	mock.ExpectQuery(`COALESCE\(file_hash, ''\) AS file_hash.+FROM ingestion_drafts\s+WHERE id = \$1`).
		WithArgs("draft_spotify-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uploaded_by", "original_filename", "file_path", "file_size",
			"duration_seconds", "bitrate", "format", "file_hash", "stale", "status",
			"extracted_metadata", "enriched_metadata", "final_metadata",
			"artist_id", "album_id", "track_id", "created_at", "updated_at",
		}).AddRow(
			"draft_spotify-1", "user-1", "Test Artist - Track.spotify", "", int64(0),
			nil, nil, "spotify_metadata", "", false, DraftStatusReview,
			`{"source":"spotify_metadata","title":"Track","artist":"Test Artist"}`, nil, nil,
			nil, nil, nil, now, now,
		))

	draft, err := repo.GetDraftByID(context.Background(), "draft_spotify-1")
	if err != nil {
		t.Fatalf("GetDraftByID failed: %v", err)
	}
	if draft == nil || draft.ID != "draft_spotify-1" || draft.FileHash != "" || draft.Format != "spotify_metadata" {
		t.Fatalf("unexpected draft: %+v", draft)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
