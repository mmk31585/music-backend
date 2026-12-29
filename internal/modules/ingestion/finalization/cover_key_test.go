package finalization

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

func TestIsNotFoundStorageErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"storage ErrNotFound", platformstorage.ErrNotFound, true},
		{"s3 NoSuchKey", errors.New("operation error S3: CopyObject, NoSuchKey: The specified key does not exist"), true},
		{"s3 404", errors.New("https response error StatusCode: 404, status code: 404"), true},
		{"generic permission error", errors.New("access denied"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNotFoundStorageErr(tc.err); got != tc.want {
				t.Fatalf("isNotFoundStorageErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestUpsertArtistTx_NeverStoresPresignedURL(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = rawDB.Close() }()

	db := sqlx.NewDb(rawDB, "sqlmock")
	svc := NewService(db, &mockStorage{}, zap.NewNop())

	artistID := uuid.New()
	presigned := "https://my-bucket.s3.amazonaws.com/catalog-external-images/draft1-artist_0.jpg?X-Amz-Expires=900&X-Amz-Signature=abc"
	wantKey := "catalog-external-images/draft1-artist_0.jpg"

	mock.ExpectBegin()
	mock.ExpectQuery("INSERT INTO artists").
		WithArgs("Test Artist", "test-artist", nil, nil, &wantKey, nil).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(artistID))

	tx, err := db.Beginx()
	if err != nil {
		t.Fatalf("Beginx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	gotID, err := svc.upsertArtistTx(context.Background(), tx, &ArtistMeta{
		Action:   "create",
		Name:     "Test Artist",
		ImageURL: presigned,
	})
	if err != nil {
		t.Fatalf("upsertArtistTx: %v", err)
	}
	if gotID != artistID {
		t.Fatalf("got id %v, want %v", gotID, artistID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestInsertTrackTx_StoresCoverKeyWithoutPresignedURL(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = rawDB.Close() }()

	db := sqlx.NewDb(rawDB, "sqlmock")
	svc := NewService(db, &mockStorage{}, zap.NewNop())

	artistID := uuid.New()
	trackID := uuid.New()
	coverKey := "catalog-covers/" + uuid.NewString() + "/cover.jpg"

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT slug FROM tracks").
		WithArgs(artistID, "my-song%").
		WillReturnRows(sqlmock.NewRows([]string{"slug"}))

	// Verify cover_url is nil and cover_key holds the raw object key (no X-Amz-Expires).
	mock.ExpectQuery("INSERT INTO tracks").
		WithArgs(
			artistID,
			nil,
			"My Song",
			"my-song",
			180,
			1,
			false,
			"https://cdn.example.com/audio.mp3",
			nil,
			&coverKey,
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(trackID))

	mock.ExpectExec("INSERT INTO track_artists").
		WithArgs(trackID, artistID, "primary", 1).
		WillReturnResult(sqlmock.NewResult(1, 1))

	tx, err := db.Beginx()
	if err != nil {
		t.Fatalf("Beginx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if strings.Contains(coverKey, "X-Amz-Expires") {
		t.Fatalf("coverKey must never contain X-Amz-Expires")
	}

	gotID, err := svc.insertTrackTx(context.Background(), tx, insertTrackParams{
		Title:           "My Song",
		ArtistID:        artistID,
		ArtistIDs:       []uuid.UUID{artistID},
		DurationSeconds: 180,
		TrackNumber:     1,
		AudioURL:        "https://cdn.example.com/audio.mp3",
		CoverURL:        "",
		CoverKey:        coverKey,
	})
	if err != nil {
		t.Fatalf("insertTrackTx: %v", err)
	}
	if gotID != trackID {
		t.Fatalf("got id %v, want %v", gotID, trackID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}
