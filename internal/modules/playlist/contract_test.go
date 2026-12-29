package playlist

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type stubPlaylistStorage struct {
	urls map[string]string
}

func (s *stubPlaylistStorage) Upload(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (s *stubPlaylistStorage) Get(context.Context, string) ([]byte, error)          { return nil, nil }
func (s *stubPlaylistStorage) GetObject(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}
func (s *stubPlaylistStorage) GetObjectRange(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return nil, nil
}
func (s *stubPlaylistStorage) Delete(context.Context, string) error        { return nil }
func (s *stubPlaylistStorage) Exists(context.Context, string) (bool, error) { return true, nil }
func (s *stubPlaylistStorage) Stat(context.Context, string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{}, nil
}
func (s *stubPlaylistStorage) GetURL(_ context.Context, key string) (string, error) {
	if u, ok := s.urls[key]; ok {
		return u, nil
	}
	return "https://cdn.example.com/" + key + "?signed=1", nil
}
func (s *stubPlaylistStorage) Copy(context.Context, string, string) error { return nil }
func (s *stubPlaylistStorage) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}

func TestPlaylistResponse_TracksSerializeIDAndFullMetadata(t *testing.T) {
	playlistID := uuid.New()
	ownerID := uuid.New()
	ptID := uuid.New()
	trackID := uuid.New()
	artistID := uuid.New()
	albumID := uuid.New()
	artistName := "Shajarian"
	albumTitle := "Nava"
	coverURL := "https://cdn.example.com/cover.jpg"
	audioURL := "/api/v1/player/tracks/" + trackID.String() + "/stream"
	genre := "Traditional"
	dur := 245

	p := Playlist{
		ID:       playlistID,
		UserID:   ownerID,
		Name:     "Classics",
		IsPublic: true,
		Version:  2,
	}
	resp := ToPlaylistResponse(p, []PlaylistTrackItem{
		{
			PlaylistTrackID: ptID,
			TrackID:         trackID,
			Position:        1,
			Title:           "Morgh-e Sahar",
			ArtistID:        &artistID,
			ArtistName:      &artistName,
			AlbumID:         &albumID,
			AlbumTitle:      &albumTitle,
			CoverURL:        &coverURL,
			AudioURL:        &audioURL,
			DurationSeconds: &dur,
			Genre:           &genre,
			IsLiked:         true,
		},
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))

	tracks, ok := decoded["tracks"].([]any)
	require.True(t, ok)
	require.Len(t, tracks, 1)

	item := tracks[0].(map[string]any)
	assert.Equal(t, trackID.String(), item["id"])
	assert.Equal(t, trackID.String(), item["track_id"])
	assert.Equal(t, "Morgh-e Sahar", item["title"])
	assert.Equal(t, artistID.String(), item["artist_id"])
	assert.Equal(t, artistName, item["artist_name"])
	assert.Equal(t, albumID.String(), item["album_id"])
	assert.Equal(t, albumTitle, item["album_title"])
	assert.Equal(t, coverURL, item["cover_url"])
	assert.Equal(t, float64(245), item["duration_sec"])
	assert.Equal(t, float64(245), item["duration_seconds"])
	assert.Equal(t, genre, item["genre"])
	assert.Equal(t, true, item["is_liked"])
}

func TestPlaylistResponse_EmptyTracksSerializesEmptyArray(t *testing.T) {
	resp := ToPlaylistResponse(Playlist{ID: uuid.New(), UserID: uuid.New(), Name: "Empty"}, nil)
	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	tracks, exists := decoded["tracks"]
	require.True(t, exists, "tracks field should always be present")
	assert.Empty(t, tracks)
}

func TestAddTrackRequest_AcceptsAllIDAliases(t *testing.T) {
	tid := uuid.New()
	ver := 3

	tests := []struct {
		name    string
		body    string
		wantID  uuid.UUID
		wantVer *int
		wantErr bool
	}{
		{name: "track_id", body: `{"track_id":"` + tid.String() + `","expected_version":3}`, wantID: tid, wantVer: &ver},
		{name: "trackId", body: `{"trackId":"` + tid.String() + `"}`, wantID: tid},
		{name: "id", body: `{"id":"` + tid.String() + `"}`, wantID: tid},
		{name: "empty object", body: `{}`, wantID: uuid.Nil},
		{name: "invalid uuid", body: `{"track_id":"not-a-uuid"}`, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var req AddTrackRequest
			err := json.Unmarshal([]byte(tc.body), &req)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, req.TrackID)
			if tc.wantVer != nil {
				require.NotNil(t, req.ExpectedVersion)
				assert.Equal(t, *tc.wantVer, *req.ExpectedVersion)
			}
		})
	}
}

func TestHandler_AddTrack_AcceptsAliasesAndRejectsMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ownerID := uuid.New()
	playlistID := uuid.New()
	trackID := uuid.New()

	for _, payload := range []string{
		`{"track_id":"` + trackID.String() + `"}`,
		`{"trackId":"` + trackID.String() + `"}`,
		`{"id":"` + trackID.String() + `"}`,
	} {
		t.Run(payload, func(t *testing.T) {
			m := new(mockRepo)
			svc := NewService(m)
			h := NewHandler(svc)

			m.On("GetPlaylistByID", mock.Anything, playlistID).Return(Playlist{ID: playlistID, UserID: ownerID}, nil)
			m.On("AddTrack", mock.Anything, playlistID, trackID, ownerID).Return(nil)

			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("auth_user_id", ownerID.String())
				c.Next()
			})
			r.POST("/playlists/:id/tracks", h.AddTrack)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/playlists/"+playlistID.String()+"/tracks", bytes.NewBufferString(payload))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusCreated, w.Code)
			m.AssertExpectations(t)
		})
	}

	// Missing track id -> 400
	m := new(mockRepo)
	h := NewHandler(NewService(m))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("auth_user_id", ownerID.String())
		c.Next()
	})
	r.POST("/playlists/:id/tracks", h.AddTrack)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/playlists/"+playlistID.String()+"/tracks", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHandler_GetPlaylist_EnrichesTracksAndResolvesMedia(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewRepository(sqlx.NewDb(db, "pgx"))
	svc := NewService(repo)
	svc.SetStorage(&stubPlaylistStorage{
		urls: map[string]string{
			"catalog-covers/t1.jpg": "https://cdn.example.com/fresh/t1.jpg",
		},
	})
	h := NewHandler(svc)

	playlistID := uuid.New()
	ownerID := uuid.New()
	viewerID := uuid.New()
	ptID := uuid.New()
	trackID := uuid.New()
	artistID := uuid.New()
	albumID := uuid.New()
	now := time.Now()
	presignedAudio := "https://s3.example.com/bucket/catalog-audio/t1.mp3?X-Amz-Expires=900&X-Amz-Signature=dead"

	mock.ExpectQuery(`FROM playlists WHERE id = \$1`).
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "user_id", "owner_id", "name", "description", "cover_url", "is_public", "is_collaborative", "created_at", "updated_at",
		}).AddRow(playlistID, ownerID, ownerID, "Night Mix", nil, nil, true, false, now, now))

	mock.ExpectQuery(`FROM playlist_tracks pt`).
		WithArgs(playlistID, viewerID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "track_id", "position", "title", "artist_id", "artist_name", "album_id", "album_title",
			"cover_url", "cover_key", "audio_url", "duration_seconds", "genre", "is_liked", "added_by", "added_by_username",
		}).AddRow(
			ptID, trackID, 1, "Shab", artistID, "Mohsen", albumID, "Album One",
			"https://expired.example.com/catalog-covers/t1.jpg?X-Amz-Signature=old", "catalog-covers/t1.jpg",
			presignedAudio, 210, "Pop", true, ownerID, "owner_user",
		))

	mock.ExpectQuery(`SELECT COALESCE\(version, 1\) FROM playlists WHERE id = \$1`).
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(4))

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("auth_user_id", viewerID.String())
		c.Next()
	})
	r.GET("/playlists/:id", h.GetPlaylist)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/playlists/"+playlistID.String(), nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, mock.ExpectationsWereMet())

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Version int              `json:"version"`
			Tracks  []map[string]any `json:"tracks"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
	assert.True(t, payload.Success)
	assert.Equal(t, 4, payload.Data.Version)
	require.Len(t, payload.Data.Tracks, 1)

	tr := payload.Data.Tracks[0]
	assert.Equal(t, trackID.String(), tr["id"])
	assert.Equal(t, trackID.String(), tr["track_id"])
	assert.Equal(t, "Shab", tr["title"])
	assert.Equal(t, artistID.String(), tr["artist_id"])
	assert.Equal(t, "Mohsen", tr["artist_name"])
	assert.Equal(t, albumID.String(), tr["album_id"])
	assert.Equal(t, "Album One", tr["album_title"])
	assert.Equal(t, "https://cdn.example.com/fresh/t1.jpg", tr["cover_url"])
	assert.Equal(t, "/api/v1/player/tracks/"+trackID.String()+"/stream", tr["audio_url"])
	assert.Equal(t, float64(210), tr["duration_sec"])
	assert.Equal(t, float64(210), tr["duration_seconds"])
	assert.Equal(t, "Pop", tr["genre"])
	assert.Equal(t, true, tr["is_liked"])
}
