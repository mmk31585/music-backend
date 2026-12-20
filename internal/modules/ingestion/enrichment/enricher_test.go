package enrichment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestEnricher_AllAPIsReturnData(t *testing.T) {
	mb := &mockMusicBrainz{result: fullMusicBrainzResult()}
	lfm := &mockLastFM{result: fullLastFMResult()}
	spot := &mockSpotify{result: fullSpotifyResult()}
	lrc := &mockLRCLib{result: fullLRCLibResult()}

	enricher := NewEnricher(mb, lfm, spot, lrc, zap.NewNop())
	result, err := enricher.Enrich(context.Background(), "Test Song", "Test Artist", "Test Album", 240)
	if err != nil {
		t.Fatalf("Enrich failed: %v", err)
	}

	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if !result.Attempted {
		t.Error("expected Attempted = true")
	}
	if len(result.Suggestions) == 0 {
		t.Fatal("expected at least one suggestion")
	}

	titleFilled := false
	artistMBIDFilled := false
	spotifyIDFilled := false
	for _, s := range result.Suggestions {
		if s.Field == "title" && s.Value == "Test Song" && s.Source == SourceMusicBrainz {
			titleFilled = true
		}
		if s.Field == "artist_mbid" && s.Value == "artist-mb-id-456" {
			artistMBIDFilled = true
		}
		if s.Field == "spotify_id" && s.Value == "spotify-id-abc" {
			spotifyIDFilled = true
		}
	}

	if !titleFilled {
		t.Error("title suggestion missing or incorrect")
	}
	if !artistMBIDFilled {
		t.Error("artist_mbid suggestion missing")
	}
	if !spotifyIDFilled {
		t.Error("spotify_id suggestion missing")
	}
}

func TestEnricher_PartialAPIFailure(t *testing.T) {
	mb := &mockMusicBrainz{result: fullMusicBrainzResult()}
	lfm := &mockLastFM{err: errors.New("rate limited")}
	spot := &mockSpotify{result: fullSpotifyResult()}
	lrc := &mockLRCLib{result: fullLRCLibResult()}

	enricher := NewEnricher(mb, lfm, spot, lrc, zap.NewNop())
	result, err := enricher.Enrich(context.Background(), "Test Song", "Test Artist", "", 0)
	if err != nil {
		t.Fatalf("Enrich failed: %v", err)
	}

	if !result.Attempted {
		t.Error("expected Attempted = true")
	}

	if result.MusicBrainz == nil {
		t.Error("expected MusicBrainz result despite Last.fm failure")
	}
	if result.Spotify == nil {
		t.Error("expected Spotify result despite Last.fm failure")
	}
	if result.LastFM != nil {
		t.Error("expected no Last.fm result on error")
	}
}

func TestEnricher_AllAPIsFail(t *testing.T) {
	mb := &mockMusicBrainz{err: errors.New("timeout")}
	lfm := &mockLastFM{err: errors.New("not found")}
	spot := &mockSpotify{err: errors.New("unauthorized")}
	lrc := &mockLRCLib{result: nil}

	enricher := NewEnricher(mb, lfm, spot, lrc, zap.NewNop())
	result, err := enricher.Enrich(context.Background(), "Test Song", "Test Artist", "", 0)
	if err != nil {
		t.Fatalf("Enrich failed: %v", err)
	}

	if !result.Attempted {
		t.Error("expected Attempted = true")
	}
	if len(result.Suggestions) != 0 {
		t.Error("expected no suggestions when all APIs fail")
	}
}

func TestEnricher_NoMatch(t *testing.T) {
	mb := &mockMusicBrainz{result: nil}
	lfm := &mockLastFM{result: nil}
	spot := &mockSpotify{result: nil}
	lrc := &mockLRCLib{result: nil}

	enricher := NewEnricher(mb, lfm, spot, lrc, zap.NewNop())
	result, err := enricher.Enrich(context.Background(), "Unknown Song", "Unknown Artist", "", 0)
	if err != nil {
		t.Fatalf("Enrich failed: %v", err)
	}

	if result.Attempted != true {
		t.Error("expected Attempted = true")
	}
	if result.MusicBrainz != nil {
		t.Error("expected nil MusicBrainz result on no match")
	}
	if result.LastFM != nil {
		t.Error("expected nil LastFM result on no match")
	}
	if result.Spotify != nil {
		t.Error("expected nil Spotify result on no match")
	}
}

func TestEnricher_EmptyQuery(t *testing.T) {
	mb := &mockMusicBrainz{result: fullMusicBrainzResult()}
	lfm := &mockLastFM{result: fullLastFMResult()}
	spot := &mockSpotify{result: fullSpotifyResult()}
	lrc := &mockLRCLib{result: nil}

	enricher := NewEnricher(mb, lfm, spot, lrc, zap.NewNop())
	result, err := enricher.Enrich(context.Background(), "", "", "", 0)
	if err != nil {
		t.Fatalf("Enrich failed: %v", err)
	}

	if !result.Attempted {
		t.Error("expected Attempted = true")
	}
}

func TestSerializationRoundTrip(t *testing.T) {
	original := &EnrichmentResult{
		MusicBrainz: fullMusicBrainzResult(),
		LastFM:      fullLastFMResult(),
		Spotify:     fullSpotifyResult(),
		Attempted:   true,
		Suggestions: []EnrichedSuggestion{
			{Field: "title", Value: "Test Song", Source: SourceMusicBrainz, Confidence: ConfidenceExact},
		},
	}

	jsonStr, err := SerializeResult(original)
	if err != nil {
		t.Fatalf("SerializeResult failed: %v", err)
	}

	restored, err := DeserializeResult(jsonStr)
	if err != nil {
		t.Fatalf("DeserializeResult failed: %v", err)
	}

	if restored.Attempted != true {
		t.Error("expected Attempted = true after round-trip")
	}
	if restored.MusicBrainz == nil || restored.MusicBrainz.Title != "Test Song" {
		t.Errorf("MusicBrainz title = %v, want 'Test Song'", restored.MusicBrainz)
	}
	if len(restored.Suggestions) != 1 {
		t.Errorf("expected 1 suggestion, got %d", len(restored.Suggestions))
	}
}

func TestMergeResults_FullData(t *testing.T) {
	result := MergeResults(fullMusicBrainzResult(), fullLastFMResult(), fullSpotifyResult(), nil)

	fields := map[string]bool{}
	for _, s := range result.Suggestions {
		fields[s.Field] = true
	}

	expected := []string{"title", "artist", "artist_mbid", "album", "album_mbid", "year", "duration_seconds", "genre", "play_count", "spotify_id", "popularity", "preview_url", "album_cover_url", "artist_image_url", "artist_bio", "similar_artists"}
	for _, f := range expected {
		if !fields[f] {
			t.Errorf("missing suggestion field: %s", f)
		}
	}
}

func TestMergeResults_PartialData(t *testing.T) {
	result := MergeResults(nil, fullLastFMResult(), nil, nil)

	if result.MusicBrainz != nil {
		t.Error("expected nil MusicBrainz")
	}
	if result.LastFM == nil {
		t.Error("expected non-nil LastFM")
	}
	if result.Spotify != nil {
		t.Error("expected nil Spotify")
	}

	fields := map[string]bool{}
	for _, s := range result.Suggestions {
		fields[s.Field] = true
	}

	if fields["title"] {
		t.Error("title should not be present without MB")
	}
	if !fields["play_count"] {
		t.Error("play_count should be present from LastFM")
	}
}

func TestMergeResult_Empty(t *testing.T) {
	result := MergeResults(nil, nil, nil, nil)
	if len(result.Suggestions) != 0 {
		t.Error("expected no suggestions for empty merge")
	}
}

func TestMergeResults_IncludesLRCLib(t *testing.T) {
	lrc := fullLRCLibResult()
	result := MergeResults(nil, nil, nil, lrc)
	if result.LRCLib == nil {
		t.Fatal("expected LRCLib to be preserved on EnrichmentResult")
	}
	if result.LRCLib.TrackName != lrc.TrackName {
		t.Errorf("got track %q, want %q", result.LRCLib.TrackName, lrc.TrackName)
	}
}

func TestParseScope_CoverExcludesLRCLib(t *testing.T) {
	scope := ParseScope("cover")
	if ScopeContains(scope, SourceLRCLib) {
		t.Error("ParseScope(\"cover\") must not include SourceLRCLib")
	}
	if !ScopeContains(scope, SourceMusicBrainz) || !ScopeContains(scope, SourceLastFM) || !ScopeContains(scope, SourceSpotify) {
		t.Error("ParseScope(\"cover\") should include musicbrainz, lastfm, spotify")
	}
}

func TestCoverArtClient_SearchReleaseEscapesQuery(t *testing.T) {
	var capturedRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedRawQuery = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{
			"releases": []map[string]string{{"id": "rel-123"}},
		})
	}))
	defer srv.Close()

	c := &coverArtClient{
		httpClient: srv.Client(),
		mbBaseURL:  srv.URL,
		userAgent:  "test",
	}
	id, err := c.searchRelease(context.Background(), "My Album", "Shajarian & Co")
	if err != nil {
		t.Fatalf("searchRelease failed: %v", err)
	}
	if id != "rel-123" {
		t.Fatalf("got %q, want rel-123", id)
	}
	parsed, err := url.ParseQuery(capturedRawQuery)
	if err != nil {
		t.Fatalf("invalid query string %q: %v", capturedRawQuery, err)
	}
	wantQuery := `release:"My Album" AND artist:"Shajarian & Co"`
	if parsed.Get("query") != wantQuery {
		t.Errorf("query = %q, want %q", parsed.Get("query"), wantQuery)
	}
}

func TestLRCLibClient_AcceptsSyncedLyricsWithoutSyncedFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/get") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode([]LRCLibResult{
			{ID: 1, PlainLyrics: "plain only"},
			{ID: 2, Synced: false, SyncedLyrics: "[00:01.00]synced line"},
		})
	}))
	defer srv.Close()

	c := &lrclibClient{httpClient: srv.Client(), baseURL: srv.URL}
	res, err := c.SearchLyrics(context.Background(), TrackQuery{Title: "Song", Artist: "Artist"})
	if err != nil {
		t.Fatalf("SearchLyrics failed: %v", err)
	}
	if res == nil || res.ID != 2 {
		t.Fatalf("expected result ID 2 with SyncedLyrics, got %+v", res)
	}
}

func TestBestSpotifyImage_PicksLargest(t *testing.T) {
	desc := []spotifyImage{
		{URL: "https://img/640", Width: 640, Height: 640},
		{URL: "https://img/300", Width: 300, Height: 300},
		{URL: "https://img/64", Width: 64, Height: 64},
	}
	if got := bestSpotifyImage(desc); got != "https://img/640" {
		t.Errorf("descending: got %q, want https://img/640", got)
	}
	asc := []spotifyImage{
		{URL: "https://img/64", Width: 64, Height: 64},
		{URL: "https://img/640", Width: 640, Height: 640},
	}
	if got := bestSpotifyImage(asc); got != "https://img/640" {
		t.Errorf("ascending: got %q, want https://img/640", got)
	}
}

func TestMusicBrainzAndSpotify_PreserveAllArtists(t *testing.T) {
	mbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"recordings": []map[string]any{
				{
					"id":    "mb-1",
					"title": "Duet",
					"artist-credit": []map[string]any{
						{"name": "Artist One", "joinphrase": " feat. ", "artist": map[string]string{"id": "a1", "name": "Artist One"}},
						{"name": "Artist Two", "artist": map[string]string{"id": "a2", "name": "Artist Two"}},
					},
				},
			},
		})
	}))
	defer mbSrv.Close()

	mbClient := NewMusicBrainzClient(MusicBrainzConfig{BaseURL: mbSrv.URL, UserAgent: "test"})
	mbRes, err := mbClient.SearchRecording(context.Background(), TrackQuery{Title: "Duet", Artist: "Artist One"})
	if err != nil {
		t.Fatalf("SearchRecording failed: %v", err)
	}
	if mbRes.ArtistName != "Artist One feat. Artist Two" || len(mbRes.Artists) != 2 {
		t.Errorf("unexpected MB artists: name=%q slice=%v", mbRes.ArtistName, mbRes.Artists)
	}

	spotSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/search") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tracks": map[string]any{
					"items": []map[string]any{
						{
							"id": "sp-1",
							"album": map[string]any{
								"images": []map[string]any{
									{"url": "https://img/640", "width": 640, "height": 640},
									{"url": "https://img/64", "width": 64, "height": 64},
								},
							},
							"artists": []map[string]string{
								{"id": "s1", "name": "First"},
								{"id": "s2", "name": "Second"},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"images": []map[string]any{
				{"url": "https://artist/300", "width": 300, "height": 300},
				{"url": "https://artist/640", "width": 640, "height": 640},
			},
		})
	}))
	defer spotSrv.Close()

	spotClient := &spotifyClient{
		httpClient:  spotSrv.Client(),
		cfg:         SpotifyConfig{BaseURL: spotSrv.URL},
		token:       "tok",
		tokenExpiry: time.Now().Add(time.Hour),
		logger:      zap.NewNop(),
	}
	spotRes, err := spotClient.SearchTrack(context.Background(), TrackQuery{Title: "Duet", Artist: "First"})
	if err != nil {
		t.Fatalf("SearchTrack failed: %v", err)
	}
	if spotRes.ArtistName != "First, Second" || len(spotRes.Artists) != 2 {
		t.Errorf("unexpected Spotify artists: name=%q slice=%v", spotRes.ArtistName, spotRes.Artists)
	}
	if spotRes.AlbumCoverURL != "https://img/640" || spotRes.ArtistImageURL != "https://artist/640" {
		t.Errorf("expected largest images, got album=%q artist=%q", spotRes.AlbumCoverURL, spotRes.ArtistImageURL)
	}
}
