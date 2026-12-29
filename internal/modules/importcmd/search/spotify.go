package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultSpotifyAuthURL    = "https://accounts.spotify.com/api/token"
	defaultSpotifyAPIBaseURL = "https://api.spotify.com"
	defaultSpotifyTimeout    = 10 * time.Second
)

// ErrSpotifyNotConfigured is returned when SPOTIFY_CLIENT_ID or SPOTIFY_CLIENT_SECRET is missing.
var ErrSpotifyNotConfigured = errors.New("spotify client credentials not configured")

type SpotifyProvider struct {
	clientID     string
	clientSecret string
	authURL      string
	apiBaseURL   string
	httpClient   *http.Client

	mu          sync.RWMutex
	token       string
	tokenExpiry time.Time
}

func NewSpotifyProvider(clientID, clientSecret string) *SpotifyProvider {
	return &SpotifyProvider{
		clientID:     strings.TrimSpace(clientID),
		clientSecret: strings.TrimSpace(clientSecret),
		authURL:      defaultSpotifyAuthURL,
		apiBaseURL:   defaultSpotifyAPIBaseURL,
		httpClient:   &http.Client{Timeout: defaultSpotifyTimeout},
	}
}

func (p *SpotifyProvider) IsConfigured() bool {
	return p != nil && p.clientID != "" && p.clientSecret != ""
}

func (p *SpotifyProvider) resolvedAuthURL() string {
	if p.authURL != "" {
		return p.authURL
	}
	return defaultSpotifyAuthURL
}

func (p *SpotifyProvider) resolvedAPIBaseURL() string {
	if p.apiBaseURL != "" {
		return strings.TrimRight(p.apiBaseURL, "/")
	}
	return defaultSpotifyAPIBaseURL
}

func (p *SpotifyProvider) Name() string { return "spotify" }

type spotifyTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

type spotifyTrack struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URI         string `json:"uri"`
	Explicit    bool   `json:"explicit"`
	DurationMs  int    `json:"duration_ms"`
	TrackNumber int    `json:"track_number"`
	Artists     []struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	} `json:"artists"`
	Album struct {
		Name   string `json:"name"`
		ID     string `json:"id"`
		Images []struct {
			URL string `json:"url"`
		} `json:"images"`
	} `json:"album"`
	ExternalIDs struct {
		ISRC string `json:"isrc"`
	} `json:"external_ids"`
}

type spotifySearchResponse struct {
	Tracks struct {
		Items []spotifyTrack `json:"items"`
	} `json:"tracks"`
}

func (p *SpotifyProvider) getToken(ctx context.Context) (string, error) {
	if !p.IsConfigured() {
		return "", ErrSpotifyNotConfigured
	}

	p.mu.RLock()
	if p.token != "" && time.Now().Before(p.tokenExpiry) {
		t := p.token
		p.mu.RUnlock()
		return t, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.token != "" && time.Now().Before(p.tokenExpiry) {
		return p.token, nil
	}

	form := url.Values{"grant_type": {"client_credentials"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.resolvedAuthURL(), io.NopCloser(strings.NewReader(form)))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(p.clientID, p.clientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("spotify token endpoint returned status %d", resp.StatusCode)
	}

	var tr spotifyTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", err
	}
	if tr.AccessToken == "" {
		return "", fmt.Errorf("spotify token endpoint returned empty access token")
	}

	ttl := 50 * time.Minute
	if tr.ExpiresIn > 60 {
		ttl = time.Duration(tr.ExpiresIn-60) * time.Second
	} else if tr.ExpiresIn > 0 {
		ttl = time.Duration(tr.ExpiresIn) * time.Second
	}

	p.token = tr.AccessToken
	p.tokenExpiry = time.Now().Add(ttl)
	return p.token, nil
}

func (p *SpotifyProvider) Search(ctx context.Context, q SearchQuery) ([]Result, error) {
	query := q.Raw
	if query == "" {
		query = q.Artist + " " + q.Title
	}

	token, err := p.getToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("spotify auth: %w", err)
	}

	u, err := url.Parse(p.resolvedAPIBaseURL() + "/v1/search")
	if err != nil {
		return nil, fmt.Errorf("spotify search url: %w", err)
	}
	u.RawQuery = url.Values{"q": {query}, "type": {"track"}, "limit": {"10"}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("spotify search: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("spotify: status %d", resp.StatusCode)
	}

	var sr spotifySearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, fmt.Errorf("spotify decode: %w", err)
	}

	results := make([]Result, 0, len(sr.Tracks.Items))
	for _, t := range sr.Tracks.Items {
		thumbnail := ""
		if len(t.Album.Images) > 0 {
			thumbnail = t.Album.Images[0].URL
		}
		artistName := ""
		if len(t.Artists) > 0 {
			artistName = t.Artists[0].Name
		}

		results = append(results, Result{
			Title:     t.Name,
			Artist:    artistName,
			Album:     t.Album.Name,
			URL:       "https://open.spotify.com/track/" + t.ID,
			Duration:  t.DurationMs / 1000,
			Thumbnail: thumbnail,
			Source:    "spotify",
			ISRC:      t.ExternalIDs.ISRC,
			ExternalIDs: ExternalIDs{
				SpotifyID: t.ID,
				ISRC:      t.ExternalIDs.ISRC,
			},
		})
	}

	return results, nil
}
