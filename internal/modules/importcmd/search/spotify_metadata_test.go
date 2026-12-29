package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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
	p.embedBaseURL = srv.URL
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

func newTestSpotifyFullServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/token" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok_test_123",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") && r.Header.Get("Authorization") != "Bearer tok_test_123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSpotifyProvider_ErrorBodyParsing(t *testing.T) {
	t.Run("surfaces JSON error.message on 403", func(t *testing.T) {
		srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/playlists/pl403" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"status":403,"message":"Forbidden: Active premium subscription required for the owner of the app"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})

		p := newTestSpotifyProvider(srv)
		_, err := p.FetchPlaylistTracks(context.Background(), "pl403", 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "403")
		assert.Contains(t, err.Error(), "Active premium subscription required for the owner of the app")
		assert.Contains(t, err.Error(), "Development Mode")
	})

	t.Run("caps raw non-JSON error snippet at 256 chars", func(t *testing.T) {
		longBody := strings.Repeat("x", 400)
		srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(longBody))
		})

		p := newTestSpotifyProvider(srv)
		_, err := p.FetchTrack(context.Background(), "rate-limited")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "429")
		assert.Contains(t, err.Error(), strings.Repeat("x", 256))
		assert.NotContains(t, err.Error(), strings.Repeat("x", 257))
	})
}

func TestSpotifyProvider_FetchPlaylistTracks_Tracks403FallsBackToItems(t *testing.T) {
	var tracksCalls, itemsCalls atomic.Int32
	srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/playlists/pl2026":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "pl2026",
				"name": "2026 Playlist",
				"tracks": map[string]any{
					"total":  3,
					"offset": 0,
					"limit":  1,
					"next":   "https://api.spotify.com/v1/playlists/pl2026/tracks?offset=1&limit=1",
					"items": []map[string]any{
						{
							"is_local": false,
							"track": map[string]any{
								"id":          "t1",
								"name":        "First",
								"duration_ms": 180000,
								"artists":     []map[string]any{{"name": "Artist 1"}},
							},
						},
					},
				},
			})
		case "/v1/playlists/pl2026/tracks":
			tracksCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"status":403,"message":"Use /items endpoint"}}`))
		case "/v1/playlists/pl2026/items":
			call := itemsCalls.Add(1)
			if call == 1 {
				assert.Equal(t, "1", r.URL.Query().Get("offset"))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"total":  3,
					"offset": 1,
					"limit":  1,
					"next":   "https://api.spotify.com/v1/playlists/pl2026/items?offset=2&limit=1",
					"items": []map[string]any{
						{
							"is_local": false,
							"item": map[string]any{
								"id":          "t2",
								"name":        "Second Via Item",
								"duration_ms": 190000,
								"artists":     []map[string]any{{"name": "Artist 2"}},
								"external_ids": map[string]any{
									"isrc": "IR20260002",
								},
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total":  3,
				"offset": 2,
				"limit":  1,
				"next":   "",
				"items": []map[string]any{
					{
						"is_local": false,
						"item": map[string]any{
							"id":          "t3",
							"name":        "Third Via Item",
							"duration_ms": 200000,
							"artists":     []map[string]any{{"name": "Artist 3"}},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := newTestSpotifyProvider(srv)
	pl, err := p.FetchPlaylistTracks(context.Background(), "pl2026", 3)
	require.NoError(t, err)
	assert.Equal(t, int32(1), tracksCalls.Load(), "should switch to /items after first /tracks 403")
	assert.Equal(t, int32(2), itemsCalls.Load())
	require.Len(t, pl.Tracks, 3)
	assert.Equal(t, "t1", pl.Tracks[0].SpotifyID)
	assert.Equal(t, "t2", pl.Tracks[1].SpotifyID)
	assert.Equal(t, "Second Via Item", pl.Tracks[1].Title)
	assert.Equal(t, "IR20260002", pl.Tracks[1].ISRC)
	assert.Equal(t, "t3", pl.Tracks[2].SpotifyID)
}

func TestSpotifyProvider_WebAPI403_EmbedFallback(t *testing.T) {
	t.Run("track embed fallback", func(t *testing.T) {
		trackHTML := `<!doctype html><html><body><script id="__NEXT_DATA__" type="application/json">` +
			`{"props":{"pageProps":{"state":{"data":{"entity":{` +
			`"type":"track","id":"4cOdK2wGLETKBW3PvgPWqT","name":"Never Gonna Give You Up","title":"Never Gonna Give You Up",` +
			`"duration":213560,` +
			`"artists":[{"name":"Rick Astley"}],` +
			`"visualIdentity":{"image":[` +
			`{"url":"https://image-cdn.test/300.jpg","maxWidth":300,"maxHeight":300},` +
			`{"url":"https://image-cdn.test/640.jpg","maxWidth":640,"maxHeight":640},` +
			`{"url":"https://image-cdn.test/64.jpg","maxWidth":64,"maxHeight":64}` +
			`]}}}}}}}` +
			`</script></body></html>`

		srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/tracks/4cOdK2wGLETKBW3PvgPWqT":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"status":403,"message":"Dev mode restricted"}}`))
			case "/embed/track/4cOdK2wGLETKBW3PvgPWqT":
				assert.Contains(t, r.Header.Get("User-Agent"), "Mozilla/5.0")
				assert.Contains(t, r.Header.Get("Accept"), "text/html")
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(trackHTML))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		p := newTestSpotifyProvider(srv)
		track, err := p.FetchTrack(context.Background(), "4cOdK2wGLETKBW3PvgPWqT")
		require.NoError(t, err)
		assert.Equal(t, "4cOdK2wGLETKBW3PvgPWqT", track.SpotifyID)
		assert.Equal(t, "Never Gonna Give You Up", track.Title)
		assert.Equal(t, "Rick Astley", track.Artist)
		assert.Equal(t, []string{"Rick Astley"}, track.Artists)
		assert.Equal(t, 213, track.DurationSeconds)
		assert.Equal(t, "https://image-cdn.test/640.jpg", track.CoverURL)
		assert.Equal(t, "https://open.spotify.com/track/4cOdK2wGLETKBW3PvgPWqT", track.SpotifyURL)
	})

	t.Run("playlist embed fallback", func(t *testing.T) {
		playlistHTML := `<!doctype html><html><body><script id="__NEXT_DATA__" type="application/json">` +
			`{"props":{"pageProps":{"state":{"data":{"entity":{` +
			`"type":"playlist","id":"7qEFuuTVdWauzCYGkv71rk","name":"Tehran Vibes","title":"Tehran Vibes",` +
			`"subtitle":"Curator",` +
			`"coverArt":{"sources":[{"url":"https://image-cdn.test/pl.jpg"}]},` +
			`"trackList":[` +
			`{"uri":"spotify:track:5RsJPwDu2UPzahrUqklWwu","title":"Savage Rose","subtitle":"Koorosh,\u00a0Sami Low,\u00a0Tamara","duration":203833,"entityType":"track","audioPreview":{"url":"https://p.scdn.co/ignore"}},` +
			`{"uri":"spotify:episode:ep1","title":"Podcast Episode","subtitle":"Host","duration":600000,"entityType":"episode"},` +
			`{"uri":"spotify:track:2Jdbq171GhKHbKLy4oUlhQ","title":"Night Drive","subtitle":"Isam,\u00a0Koorosh","duration":177945,"entityType":"track"},` +
			`{"uri":"spotify:track:333333","title":"Extra Track","subtitle":"Someone","duration":150000,"entityType":"track"}` +
			`]}}}}}}` +
			`</script></body></html>`

		srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/playlists/7qEFuuTVdWauzCYGkv71rk":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"status":403,"message":"Forbidden"}}`))
			case "/embed/playlist/7qEFuuTVdWauzCYGkv71rk":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(playlistHTML))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})

		p := newTestSpotifyProvider(srv)
		pl, err := p.FetchPlaylistTracks(context.Background(), "7qEFuuTVdWauzCYGkv71rk", 2)
		require.NoError(t, err)
		assert.Equal(t, "7qEFuuTVdWauzCYGkv71rk", pl.SpotifyID)
		assert.Equal(t, "Tehran Vibes", pl.Name)
		assert.Equal(t, 4, pl.Total)
		require.Len(t, pl.Tracks, 2)
		assert.Equal(t, "5RsJPwDu2UPzahrUqklWwu", pl.Tracks[0].SpotifyID)
		assert.Equal(t, "Savage Rose", pl.Tracks[0].Title)
		assert.Equal(t, "Koorosh", pl.Tracks[0].Artist)
		assert.Equal(t, []string{"Koorosh", "Sami Low", "Tamara"}, pl.Tracks[0].Artists)
		assert.Equal(t, 203, pl.Tracks[0].DurationSeconds)
		assert.Equal(t, "https://open.spotify.com/track/5RsJPwDu2UPzahrUqklWwu", pl.Tracks[0].SpotifyURL)
		assert.Equal(t, "2Jdbq171GhKHbKLy4oUlhQ", pl.Tracks[1].SpotifyID)
		assert.Equal(t, []string{"Isam", "Koorosh"}, pl.Tracks[1].Artists)
	})
}

func TestSpotifyProvider_WebAPI403_EmbedFails_OEmbedFallbackForTrack(t *testing.T) {
	srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tracks/4cOdK2wGLETKBW3PvgPWqT":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"status":403,"message":"Forbidden by policy"}}`))
		case "/embed/track/4cOdK2wGLETKBW3PvgPWqT":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html><body>no next data here</body></html>`))
		case "/oembed":
			assert.Equal(t, "https://open.spotify.com/track/4cOdK2wGLETKBW3PvgPWqT", r.URL.Query().Get("url"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":         "Never Gonna Give You Up",
				"thumbnail_url": "https://image-cdn.test/oembed-thumb.jpg",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := newTestSpotifyProvider(srv)
	track, err := p.FetchTrack(context.Background(), "4cOdK2wGLETKBW3PvgPWqT")
	require.NoError(t, err)
	assert.Equal(t, "4cOdK2wGLETKBW3PvgPWqT", track.SpotifyID)
	assert.Equal(t, "Never Gonna Give You Up", track.Title)
	assert.Equal(t, "https://image-cdn.test/oembed-thumb.jpg", track.CoverURL)
	assert.Equal(t, "https://open.spotify.com/track/4cOdK2wGLETKBW3PvgPWqT", track.SpotifyURL)
}

func TestSpotifyProvider_WebAPI403_AllFallbacksFail(t *testing.T) {
	srv := newTestSpotifyFullServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tracks/blocked":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"status":403,"message":"App not approved for extended quota"}}`))
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	})

	p := newTestSpotifyProvider(srv)
	_, err := p.FetchTrack(context.Background(), "blocked")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "App not approved for extended quota")
	assert.Contains(t, err.Error(), "Development Mode")
}
