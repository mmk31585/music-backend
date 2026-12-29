package enrichment

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// ErrSpotifyNotConfigured signals the optional Spotify integration is disabled.
var ErrSpotifyNotConfigured = errors.New("spotify client credentials not configured")

type spotifyClient struct {
	httpClient  *http.Client
	cfg         SpotifyConfig
	mu          sync.Mutex
	token       string
	tokenExpiry time.Time
	logger      *zap.Logger
}

func NewSpotifyClient(cfg SpotifyConfig, logger *zap.Logger) SpotifyClient {
	return &spotifyClient{
		httpClient: &http.Client{Timeout: 10 * time.Second},
		cfg:        cfg,
		logger:     logger,
	}
}

func (c *spotifyClient) SearchTrack(ctx context.Context, query TrackQuery) (*SpotifyResult, error) {
	if err := c.ensureToken(ctx); err != nil {
		return nil, fmt.Errorf("spotify auth: %w", err)
	}

	q := query.Title
	if query.Artist != "" {
		q = fmt.Sprintf("track:%s artist:%s", query.Title, query.Artist)
	}

	params := url.Values{}
	params.Set("q", q)
	params.Set("type", "track")
	params.Set("limit", "5")

	u := fmt.Sprintf("%s/search?%s", c.cfg.BaseURL, params.Encode())

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
		return c.retrySearchTrack(ctx, query, 1)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("spotify returned %d", resp.StatusCode)
	}

	var spotResp struct {
		Tracks struct {
			Items []struct {
				ID         string `json:"id"`
				Popularity int    `json:"popularity"`
				PreviewURL string `json:"preview_url"`
				Album      struct {
					Images []spotifyImage `json:"images"`
				} `json:"album"`
				Artists []struct {
					Name string `json:"name"`
					ID   string `json:"id"`
				} `json:"artists"`
			} `json:"items"`
		} `json:"tracks"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&spotResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	if len(spotResp.Tracks.Items) == 0 {
		return nil, nil
	}

	item := spotResp.Tracks.Items[0]
	result := &SpotifyResult{
		SpotifyID:  item.ID,
		Popularity: item.Popularity,
		PreviewURL: item.PreviewURL,
	}

	if img := bestSpotifyImage(item.Album.Images); img != "" {
		result.AlbumCoverURL = img
	}

	if len(item.Artists) > 0 {
		names := make([]string, 0, len(item.Artists))
		for _, a := range item.Artists {
			if name := strings.TrimSpace(a.Name); name != "" {
				names = append(names, name)
			}
		}
		result.Artists = names
		result.ArtistName = strings.Join(names, ", ")
	}

	if len(item.Artists) > 0 && item.Artists[0].ID != "" {
		imgURL, err := c.fetchArtistImage(ctx, item.Artists[0].ID)
		if err != nil {
			c.logger.Warn("failed to fetch spotify artist image",
				zap.String("artist_id", item.Artists[0].ID),
				zap.Error(err),
			)
		} else {
			result.ArtistImageURL = imgURL
		}
	}

	return result, nil
}

func (c *spotifyClient) retrySearchTrack(ctx context.Context, query TrackQuery, attempt int) (*SpotifyResult, error) {
	if attempt > 1 {
		return nil, fmt.Errorf("spotify auth retry exhausted")
	}
	return c.SearchTrack(ctx, query)
}

func (c *spotifyClient) ensureToken(ctx context.Context) error {
	c.mu.Lock()
	if c.token != "" && time.Now().Before(c.tokenExpiry) {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()

	if c.cfg.ClientID == "" || c.cfg.ClientSecret == "" {
		return ErrSpotifyNotConfigured
	}

	authStr := base64.StdEncoding.EncodeToString([]byte(c.cfg.ClientID + ":" + c.cfg.ClientSecret))

	form := url.Values{}
	form.Set("grant_type", "client_credentials")

	req, err := http.NewRequestWithContext(ctx, "POST", c.cfg.AuthBaseURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("create auth request: %w", err)
	}
	req.Header.Set("Authorization", "Basic "+authStr)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("auth request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("spotify auth returned %d", resp.StatusCode)
	}

	var authResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&authResp); err != nil {
		return fmt.Errorf("decode auth response: %w", err)
	}

	c.mu.Lock()
	c.token = authResp.AccessToken
	c.tokenExpiry = time.Now().Add(time.Duration(authResp.ExpiresIn-60) * time.Second)
	c.mu.Unlock()

	return nil
}

// SearchArtistImage searches for an artist by name on Spotify and returns their image URL.
func (c *spotifyClient) SearchArtistImage(ctx context.Context, name string) (string, error) {
	if err := c.ensureToken(ctx); err != nil {
		return "", fmt.Errorf("spotify auth: %w", err)
	}

	cleaned := NormalizeName(name)

	params := url.Values{}
	params.Set("q", cleaned)
	params.Set("type", "artist")
	params.Set("limit", "3")

	u := fmt.Sprintf("%s/search?%s", c.cfg.BaseURL, params.Encode())

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return "", fmt.Errorf("create spotify artist request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("spotify artist request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
		return c.retrySearchArtistImage(ctx, name, 1)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("spotify artist search returned %d", resp.StatusCode)
	}

	var searchResp struct {
		Artists struct {
			Items []struct {
				ID     string         `json:"id"`
				Name   string         `json:"name"`
				Images []spotifyImage `json:"images"`
			} `json:"items"`
		} `json:"artists"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&searchResp); err != nil {
		return "", fmt.Errorf("decode spotify artist response: %w", err)
	}

	if len(searchResp.Artists.Items) == 0 {
		return "", nil
	}

	// Try to find best name match, then get high-res image
	cleanedLower := strings.ToLower(cleaned)
	for _, artist := range searchResp.Artists.Items {
		an := NormalizeName(artist.Name)
		if strings.EqualFold(an, cleaned) || strings.Contains(strings.ToLower(an), cleanedLower) {
			if img := bestSpotifyImage(artist.Images); img != "" {
				return img, nil
			}
		}
	}

	// Fallback: first result's image
	if img := bestSpotifyImage(searchResp.Artists.Items[0].Images); img != "" {
		return img, nil
	}

	return "", nil
}

func (c *spotifyClient) retrySearchArtistImage(ctx context.Context, name string, attempt int) (string, error) {
	if attempt > 1 {
		return "", fmt.Errorf("spotify artist image auth retry exhausted")
	}
	return c.SearchArtistImage(ctx, name)
}

type spotifyImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func bestSpotifyImage(images []spotifyImage) string {
	// Pick the largest image by pixel area; fall back to the first non-empty URL
	// when dimensions are omitted.
	bestURL := ""
	bestArea := -1
	for _, img := range images {
		if img.URL == "" {
			continue
		}
		area := img.Width * img.Height
		if area > bestArea {
			bestArea = area
			bestURL = img.URL
		}
	}
	return bestURL
}

func (c *spotifyClient) fetchArtistImage(ctx context.Context, artistID string) (string, error) {
	u := fmt.Sprintf("%s/artists/%s", c.cfg.BaseURL, artistID)

	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return "", fmt.Errorf("create artist request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("artist request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("artist request returned %d", resp.StatusCode)
	}

	var artistResp struct {
		Images []spotifyImage `json:"images"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&artistResp); err != nil {
		return "", fmt.Errorf("decode artist response: %w", err)
	}

	return bestSpotifyImage(artistResp.Images), nil
}
