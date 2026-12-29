package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	// DefaultSpotifyPlaylistLimit is the default and maximum number of playlist items fetched.
	DefaultSpotifyPlaylistLimit = 100
	spotifyPlaylistPageSize     = 50
)

// ErrSpotifyNotFound is returned when Spotify responds with HTTP 404 for a track or playlist.
var ErrSpotifyNotFound = errors.New("spotify resource not found")

// SpotifyTrackMetadata holds metadata-only track fields retrieved from the Spotify Web API.
type SpotifyTrackMetadata struct {
	SpotifyID       string   `json:"spotify_id"`
	Title           string   `json:"title"`
	Artist          string   `json:"artist"`
	Artists         []string `json:"artists,omitempty"`
	Album           string   `json:"album,omitempty"`
	DurationSeconds int      `json:"duration_seconds"`
	CoverURL        string   `json:"cover_url,omitempty"`
	ISRC            string   `json:"isrc,omitempty"`
	SpotifyURL      string   `json:"spotify_url,omitempty"`
}

// SpotifyPlaylistMetadata holds playlist metadata and its fetched tracks.
type SpotifyPlaylistMetadata struct {
	SpotifyID string                 `json:"spotify_id"`
	Name      string                 `json:"name"`
	Total     int                    `json:"total"`
	Tracks    []SpotifyTrackMetadata `json:"tracks"`
}

type spotifyPlaylistTrackItem struct {
	IsLocal bool          `json:"is_local"`
	Track   *spotifyTrack `json:"track"`
}

type spotifyPlaylistTracksPage struct {
	Items  []spotifyPlaylistTrackItem `json:"items"`
	Total  int                        `json:"total"`
	Next   string                     `json:"next"`
	Offset int                        `json:"offset"`
	Limit  int                        `json:"limit"`
}

type spotifyPlaylistResponse struct {
	ID     string                    `json:"id"`
	Name   string                    `json:"name"`
	Tracks spotifyPlaylistTracksPage `json:"tracks"`
}

func (p *SpotifyProvider) doSpotifyGET(ctx context.Context, pathWithQuery string, out any) error {
	if !p.IsConfigured() {
		return ErrSpotifyNotConfigured
	}

	token, err := p.getToken(ctx)
	if err != nil {
		return fmt.Errorf("spotify auth: %w", err)
	}

	endpoint := p.resolvedAPIBaseURL() + pathWithQuery
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("spotify request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("spotify api request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return ErrSpotifyNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("spotify api returned status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("spotify decode: %w", err)
	}
	return nil
}

// FetchTrack fetches metadata for a single track via GET /v1/tracks/{id}.
func (p *SpotifyProvider) FetchTrack(ctx context.Context, trackID string) (*SpotifyTrackMetadata, error) {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return nil, fmt.Errorf("spotify track ID is required")
	}

	var track spotifyTrack
	if err := p.doSpotifyGET(ctx, "/v1/tracks/"+url.PathEscape(id), &track); err != nil {
		return nil, err
	}

	meta := toSpotifyTrackMetadata(track)
	if meta.SpotifyID == "" {
		meta.SpotifyID = id
	}
	if meta.SpotifyURL == "" {
		meta.SpotifyURL = "https://open.spotify.com/track/" + meta.SpotifyID
	}
	return &meta, nil
}

// FetchPlaylistTracks fetches playlist name and track metadata via GET /v1/playlists/{id}
// and paginated GET /v1/playlists/{id}/tracks requests up to maxItems (default & max 100).
func (p *SpotifyProvider) FetchPlaylistTracks(ctx context.Context, playlistID string, maxItems int) (*SpotifyPlaylistMetadata, error) {
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return nil, fmt.Errorf("spotify playlist ID is required")
	}
	if maxItems <= 0 || maxItems > DefaultSpotifyPlaylistLimit {
		maxItems = DefaultSpotifyPlaylistLimit
	}

	var pl spotifyPlaylistResponse
	if err := p.doSpotifyGET(ctx, "/v1/playlists/"+url.PathEscape(id), &pl); err != nil {
		return nil, err
	}

	out := &SpotifyPlaylistMetadata{
		SpotifyID: pl.ID,
		Name:      pl.Name,
		Total:     pl.Tracks.Total,
		Tracks:    make([]SpotifyTrackMetadata, 0, min(maxItems, len(pl.Tracks.Items))),
	}
	if out.SpotifyID == "" {
		out.SpotifyID = id
	}

	appendItems := func(items []spotifyPlaylistTrackItem) {
		for _, item := range items {
			if len(out.Tracks) >= maxItems {
				return
			}
			if item.IsLocal || item.Track == nil {
				continue
			}
			if strings.TrimSpace(item.Track.Name) == "" {
				continue
			}
			out.Tracks = append(out.Tracks, toSpotifyTrackMetadata(*item.Track))
		}
	}

	appendItems(pl.Tracks.Items)
	offset := pl.Tracks.Offset + len(pl.Tracks.Items)
	next := pl.Tracks.Next

	for len(out.Tracks) < maxItems && next != "" && len(pl.Tracks.Items) > 0 {
		remaining := maxItems - len(out.Tracks)
		pageLimit := min(remaining, spotifyPlaylistPageSize)
		q := url.Values{
			"offset": {strconv.Itoa(offset)},
			"limit":  {strconv.Itoa(pageLimit)},
		}.Encode()

		var page spotifyPlaylistTracksPage
		if err := p.doSpotifyGET(ctx, "/v1/playlists/"+url.PathEscape(id)+"/tracks?"+q, &page); err != nil {
			return nil, err
		}
		if len(page.Items) == 0 {
			break
		}
		if page.Total > out.Total {
			out.Total = page.Total
		}
		appendItems(page.Items)
		offset += len(page.Items)
		next = page.Next
	}

	return out, nil
}

func toSpotifyTrackMetadata(t spotifyTrack) SpotifyTrackMetadata {
	artists := make([]string, 0, len(t.Artists))
	for _, a := range t.Artists {
		name := strings.TrimSpace(a.Name)
		if name != "" {
			artists = append(artists, name)
		}
	}
	primaryArtist := ""
	if len(artists) > 0 {
		primaryArtist = artists[0]
	}

	coverURL := ""
	if len(t.Album.Images) > 0 {
		coverURL = strings.TrimSpace(t.Album.Images[0].URL)
	}

	spotifyURL := ""
	if t.ID != "" {
		spotifyURL = "https://open.spotify.com/track/" + t.ID
	}

	return SpotifyTrackMetadata{
		SpotifyID:       t.ID,
		Title:           strings.TrimSpace(t.Name),
		Artist:          primaryArtist,
		Artists:         artists,
		Album:           strings.TrimSpace(t.Album.Name),
		DurationSeconds: t.DurationMs / 1000,
		CoverURL:        coverURL,
		ISRC:            strings.TrimSpace(t.ExternalIDs.ISRC),
		SpotifyURL:      spotifyURL,
	}
}
