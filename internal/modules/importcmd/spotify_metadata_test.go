package importcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/mmk31585/music-backend/internal/modules/importcmd/search"
)

func TestParseSpotifyRef(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    SpotifyRef
		wantErr bool
	}{
		{
			name:  "track https url",
			input: "https://open.spotify.com/track/4iV5W9uYEdYUVa79Axb7Rh",
			want:  SpotifyRef{Kind: SpotifyKindTrack, ID: "4iV5W9uYEdYUVa79Axb7Rh"},
		},
		{
			name:  "track https url with query string",
			input: "https://open.spotify.com/track/4iV5W9uYEdYUVa79Axb7Rh?si=abc123&pt=456",
			want:  SpotifyRef{Kind: SpotifyKindTrack, ID: "4iV5W9uYEdYUVa79Axb7Rh"},
		},
		{
			name:  "playlist https url with intl prefix and trailing slash",
			input: "https://open.spotify.com/intl-en/playlist/37i9dQZF1DXcBWIGoYBM5M/?si=xyz",
			want:  SpotifyRef{Kind: SpotifyKindPlaylist, ID: "37i9dQZF1DXcBWIGoYBM5M"},
		},
		{
			name:  "track uri",
			input: "spotify:track:4iV5W9uYEdYUVa79Axb7Rh",
			want:  SpotifyRef{Kind: SpotifyKindTrack, ID: "4iV5W9uYEdYUVa79Axb7Rh"},
		},
		{
			name:  "playlist uri",
			input: "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M",
			want:  SpotifyRef{Kind: SpotifyKindPlaylist, ID: "37i9dQZF1DXcBWIGoYBM5M"},
		},
		{name: "empty", input: "   ", wantErr: true},
		{name: "wrong host", input: "https://evil.com/track/4iV5W9uYEdYUVa79Axb7Rh", wantErr: true},
		{name: "unsupported album url", input: "https://open.spotify.com/album/4iV5W9uYEdYUVa79Axb7Rh", wantErr: true},
		{name: "unsupported artist uri", input: "spotify:artist:4iV5W9uYEdYUVa79Axb7Rh", wantErr: true},
		{name: "missing id", input: "https://open.spotify.com/track/", wantErr: true},
		{name: "invalid id chars", input: "https://open.spotify.com/track/bad_id-!", wantErr: true},
		{name: "malformed uri", input: "spotify:track:a:b", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSpotifyRef(tc.input)
			if tc.wantErr {
				assert.ErrorIs(t, err, ErrInvalidSpotifyURL)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

type stubSpotifyFetcher struct {
	configured bool
	track      *search.SpotifyTrackMetadata
	playlist   *search.SpotifyPlaylistMetadata
	err        error
	gotLimit   int
}

func (f *stubSpotifyFetcher) IsConfigured() bool { return f.configured }

func (f *stubSpotifyFetcher) FetchTrack(_ context.Context, _ string) (*search.SpotifyTrackMetadata, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.track, nil
}

func (f *stubSpotifyFetcher) FetchPlaylistTracks(_ context.Context, _ string, maxItems int) (*search.SpotifyPlaylistMetadata, error) {
	f.gotLimit = maxItems
	if f.err != nil {
		return nil, f.err
	}
	return f.playlist, nil
}

type fakeSpotifyDraftStore struct {
	dupCheck func(isrc, normTitle, normArtist string) (bool, error)
	createFn func(userID string, track search.SpotifyTrackMetadata) (string, error)
	created  []search.SpotifyTrackMetadata
}

func (s *fakeSpotifyDraftStore) FindDuplicate(_ context.Context, isrc, normTitle, normArtist string) (bool, error) {
	if s.dupCheck != nil {
		return s.dupCheck(isrc, normTitle, normArtist)
	}
	return false, nil
}

func (s *fakeSpotifyDraftStore) CreateReviewDraft(_ context.Context, userID string, track search.SpotifyTrackMetadata) (string, error) {
	if s.createFn != nil {
		id, err := s.createFn(userID, track)
		if err != nil {
			return "", err
		}
		s.created = append(s.created, track)
		return id, nil
	}
	s.created = append(s.created, track)
	return "draft_" + track.SpotifyID, nil
}

func setupImportTestRouter(h *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authMW := func(c *gin.Context) {
		c.Set("auth_user_id", "11111111-1111-1111-1111-111111111111")
		c.Next()
	}
	adminMW := func(c *gin.Context) { c.Next() }
	RegisterAdminRoutes(r.Group("/api/v1"), h, authMW, adminMW)
	return r
}

func TestHandler_ImportSpotifyMetadata_PlaylistSummaryAndDuplicates(t *testing.T) {
	fetcher := &stubSpotifyFetcher{
		configured: true,
		playlist: &search.SpotifyPlaylistMetadata{
			SpotifyID: "pl1",
			Name:      "Persian Classics",
			Total:     4,
			Tracks: []search.SpotifyTrackMetadata{
				{SpotifyID: "t1", Title: "آهنگ اول", Artist: "هنرمند الف", ISRC: "IR001"},
				{SpotifyID: "t2", Title: "اهنگ تکراری", Artist: "هنرمند ب", ISRC: "IR002"},
				// In-batch duplicate of t1 (same normalized Persian/Arabic title & artist, no ISRC)
				{SpotifyID: "t3", Title: "آهنگ اول", Artist: "هنرمند الف"},
				// Store error case
				{SpotifyID: "t4", Title: "Broken Track", Artist: "Err Artist", ISRC: "IR004"},
			},
		},
	}
	store := &fakeSpotifyDraftStore{
		dupCheck: func(isrc, normTitle, normArtist string) (bool, error) {
			return isrc == "ir002", nil
		},
		createFn: func(_ string, track search.SpotifyTrackMetadata) (string, error) {
			if track.SpotifyID == "t4" {
				return "", errors.New("db write failed")
			}
			return "draft_" + track.SpotifyID, nil
		},
	}

	h := NewHandler(nil, nil)
	h.SetSpotifyMetadataImporter(NewSpotifyMetadataImporter(zap.NewNop(), fetcher, store))
	r := setupImportTestRouter(h)

	body, _ := json.Marshal(map[string]any{
		"url":   "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=test",
		"limit": 250, // should clamp to 100
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/import/spotify-metadata", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 100, fetcher.gotLimit)

	var envelope struct {
		Success bool                          `json:"success"`
		Data    SpotifyMetadataImportResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	assert.True(t, envelope.Success)
	assert.Equal(t, "playlist", envelope.Data.Kind)
	assert.Equal(t, "Persian Classics", envelope.Data.Name)
	assert.Equal(t, 4, envelope.Data.Total)
	assert.Equal(t, 1, envelope.Data.Created)
	assert.Equal(t, 2, envelope.Data.SkippedDuplicates)
	assert.Equal(t, 1, envelope.Data.Failed)
	require.Len(t, envelope.Data.Drafts, 4)

	assert.Equal(t, "draft_t1", envelope.Data.Drafts[0].ID)
	assert.Equal(t, "review", envelope.Data.Drafts[0].Status)
	assert.False(t, envelope.Data.Drafts[0].Duplicate)

	assert.True(t, envelope.Data.Drafts[1].Duplicate)
	assert.Equal(t, "skipped", envelope.Data.Drafts[1].Status)

	assert.True(t, envelope.Data.Drafts[2].Duplicate)
	assert.Equal(t, "skipped", envelope.Data.Drafts[2].Status)

	assert.Equal(t, "failed", envelope.Data.Drafts[3].Status)
	assert.Contains(t, envelope.Data.Drafts[3].Error, "db write failed")
}

func TestHandler_ImportSpotifyMetadata_Errors(t *testing.T) {
	t.Run("unconfigured returns 503", func(t *testing.T) {
		h := NewHandler(nil, nil)
		h.SetSpotifyMetadataImporter(NewSpotifyMetadataImporter(zap.NewNop(), &stubSpotifyFetcher{configured: false}, &fakeSpotifyDraftStore{}))
		r := setupImportTestRouter(h)

		body := []byte(`{"url":"https://open.spotify.com/track/4iV5W9uYEdYUVa79Axb7Rh"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/import/spotify-metadata", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), "SPOTIFY_NOT_CONFIGURED")
	})

	t.Run("invalid url returns 400", func(t *testing.T) {
		h := NewHandler(nil, nil)
		h.SetSpotifyMetadataImporter(NewSpotifyMetadataImporter(zap.NewNop(), &stubSpotifyFetcher{configured: true}, &fakeSpotifyDraftStore{}))
		r := setupImportTestRouter(h)

		body := []byte(`{"url":"https://example.com/not-spotify"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/import/spotify-metadata", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

func TestSQLSpotifyDraftStore_FindDuplicateAndCreate(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = rawDB.Close() }()

	db := sqlx.NewDb(rawDB, "postgres")
	store := NewSQLSpotifyDraftStore(db)

	// Duplicate by ISRC found in ingestion_drafts.
	mock.ExpectQuery("SELECT EXISTS").
		WithArgs("ir001").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	dup, err := store.FindDuplicate(context.Background(), "ir001", "song", "artist")
	require.NoError(t, err)
	assert.True(t, dup)

	// CreateReviewDraft writes status='review', format='spotify_metadata', cover asset.
	mock.ExpectExec("INSERT INTO ingestion_drafts").
		WithArgs(
			sqlmock.AnyArg(),
			"user-1",
			"Googoosh - Pol.spotify",
			sqlmock.AnyArg(),
			SpotifyMetadataSource,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO ingestion_draft_assets").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), "https://i.scdn.co/cover.jpg").
		WillReturnResult(sqlmock.NewResult(1, 1))

	id, err := store.CreateReviewDraft(context.Background(), "user-1", search.SpotifyTrackMetadata{
		SpotifyID:       "sp123",
		Title:           "Pol",
		Artist:          "Googoosh",
		Album:           "Pol Album",
		DurationSeconds: 240,
		CoverURL:        "https://i.scdn.co/cover.jpg",
		ISRC:            "IR009",
	})
	require.NoError(t, err)
	assert.Contains(t, id, "draft_")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestVercelServerless_AudioImportReturns501WithoutYtDlp(t *testing.T) {
	t.Setenv("VERCEL", "1")

	svc := NewImportService(zap.NewNop(), nil, nil, nil, nil, nil, t.TempDir(), nil)

	_, err := svc.Import(context.Background(), "https://youtube.com/watch?v=abc", "youtube", "", "", "", nil, "user-1")
	require.ErrorIs(t, err, ErrServerlessAudioImportUnsupported)

	_, err = svc.importSync(context.Background(), "https://youtube.com/watch?v=abc", "user-1")
	require.ErrorIs(t, err, ErrServerlessAudioImportUnsupported)

	_, err = svc.BatchImport(context.Background(), []BatchImportItem{{Title: "Song", Artist: "Artist"}}, "user-1")
	require.ErrorIs(t, err, ErrServerlessAudioImportUnsupported)

	h := NewHandler(svc, nil)
	r := setupImportTestRouter(h)
	body := []byte(`{"url":"https://youtube.com/watch?v=abc","source":"youtube"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/import/import", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotImplemented, rec.Code)
	assert.Contains(t, rec.Body.String(), "AUDIO_IMPORT_UNSUPPORTED_ON_SERVERLESS")
	assert.Contains(t, rec.Body.String(), "/admin/import/spotify-metadata")
}
