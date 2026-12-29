package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestSpotifyServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/token" {
			tokenCalls.Add(1)
			user, pass, ok := r.BasicAuth()
			if !ok || user != "test-id" || pass != "test-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok_test_123",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok_test_123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &tokenCalls
}

func newTestSpotifyProvider(srv *httptest.Server) *SpotifyProvider {
	p := NewSpotifyProvider("test-id", "test-secret")
	p.authURL = srv.URL + "/api/token"
	p.apiBaseURL = srv.URL
	p.httpClient = srv.Client()
	return p
}

func TestSpotifyProvider_FetchTrack(t *testing.T) {
	srv, tokenCalls := newTestSpotifyServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tracks/4iV5W9uYEdYUVa79Axb7Rh":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "4iV5W9uYEdYUVa79Axb7Rh",
				"name":        "شب سرد",
				"duration_ms": 215400,
				"artists": []map[string]any{
					{"name": "همایون شجریان"},
					{"name": "سهراب پورناظری"},
				},
				"album": map[string]any{
					"name": "رگ خواب",
					"images": []map[string]any{
						{"url": "https://i.scdn.co/image/cover1"},
					},
				},
				"external_ids": map[string]any{
					"isrc": "IRAA12345678",
				},
			})
		case "/v1/tracks/missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := newTestSpotifyProvider(srv)
	track, err := p.FetchTrack(context.Background(), "4iV5W9uYEdYUVa79Axb7Rh")
	require.NoError(t, err)
	assert.Equal(t, "4iV5W9uYEdYUVa79Axb7Rh", track.SpotifyID)
	assert.Equal(t, "شب سرد", track.Title)
	assert.Equal(t, "همایون شجریان", track.Artist)
	assert.Equal(t, []string{"همایون شجریان", "سهراب پورناظری"}, track.Artists)
	assert.Equal(t, "رگ خواب", track.Album)
	assert.Equal(t, 215, track.DurationSeconds)
	assert.Equal(t, "https://i.scdn.co/image/cover1", track.CoverURL)
	assert.Equal(t, "IRAA12345678", track.ISRC)
	assert.Equal(t, "https://open.spotify.com/track/4iV5W9uYEdYUVa79Axb7Rh", track.SpotifyURL)

	// Token should be cached across calls.
	_, err = p.FetchTrack(context.Background(), "missing")
	assert.ErrorIs(t, err, ErrSpotifyNotFound)
	assert.Equal(t, int32(1), tokenCalls.Load())
}

func TestSpotifyProvider_FetchPlaylistTracks_PaginationAndLimit(t *testing.T) {
	srv, _ := newTestSpotifyServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/playlists/pl123":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "pl123",
				"name": "Tehran Nights",
				"tracks": map[string]any{
					"total":  4,
					"offset": 0,
					"limit":  2,
					"next":   "https://api.spotify.com/v1/playlists/pl123/tracks?offset=2&limit=2",
					"items": []map[string]any{
						{
							"is_local": false,
							"track": map[string]any{
								"id":          "t1",
								"name":        "Track One",
								"duration_ms": 180000,
								"artists":     []map[string]any{{"name": "Artist One"}},
								"album":       map[string]any{"name": "Album One"},
							},
						},
						{
							"is_local": true,
							"track": map[string]any{
								"id":   "local1",
								"name": "Local Skip",
							},
						},
						{
							"is_local": false,
							"track":    nil,
						},
					},
				},
			})
		case r.URL.Path == "/v1/playlists/pl123/tracks":
			assert.Equal(t, "3", r.URL.Query().Get("offset"))
			assert.Equal(t, "1", r.URL.Query().Get("limit"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total":  4,
				"offset": 3,
				"limit":  1,
				"next":   "https://api.spotify.com/v1/playlists/pl123/tracks?offset=4&limit=1",
				"items": []map[string]any{
					{
						"is_local": false,
						"track": map[string]any{
							"id":          "t2",
							"name":        "Track Two",
							"duration_ms": 200000,
							"artists":     []map[string]any{{"name": "Artist Two"}},
							"album":       map[string]any{"name": "Album Two"},
							"external_ids": map[string]any{
								"isrc": "USRC17607839",
							},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := newTestSpotifyProvider(srv)
	pl, err := p.FetchPlaylistTracks(context.Background(), "pl123", 2)
	require.NoError(t, err)
	assert.Equal(t, "pl123", pl.SpotifyID)
	assert.Equal(t, "Tehran Nights", pl.Name)
	require.Len(t, pl.Tracks, 2)
	assert.Equal(t, "t1", pl.Tracks[0].SpotifyID)
	assert.Equal(t, "t2", pl.Tracks[1].SpotifyID)
	assert.Equal(t, "USRC17607839", pl.Tracks[1].ISRC)
}

func TestSpotifyProvider_Unconfigured(t *testing.T) {
	p := NewSpotifyProvider("", "")
	assert.False(t, p.IsConfigured())

	_, err := p.FetchTrack(context.Background(), "abc")
	assert.ErrorIs(t, err, ErrSpotifyNotConfigured)

	_, err = p.FetchPlaylistTracks(context.Background(), "abc", 10)
	assert.ErrorIs(t, err, ErrSpotifyNotConfigured)
}
