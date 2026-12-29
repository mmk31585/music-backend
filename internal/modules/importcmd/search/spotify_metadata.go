package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	// DefaultSpotifyPlaylistLimit is the default and maximum number of playlist items fetched.
	DefaultSpotifyPlaylistLimit = 100
	spotifyPlaylistPageSize     = 50
	spotifyEmbedMaxBodyBytes    = 4 << 20
	spotifyEmbedUserAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	spotifyEmbedAcceptHeader    = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
)

var spotifyNextDataRE = regexp.MustCompile(`(?s)<script\b[^>]*\bid=["']__NEXT_DATA__["'][^>]*>(.*?)</script>`)

// ErrSpotifyNotFound is returned when Spotify responds with HTTP 404 for a track or playlist.
var ErrSpotifyNotFound = errors.New("spotify resource not found")

// SpotifyTrackMetadata holds metadata-only track fields retrieved from the Spotify Web API
// or public Spotify embed/oEmbed metadata fallbacks.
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
	Item    *spotifyTrack `json:"item"`
}

func (i spotifyPlaylistTrackItem) resolvedTrack() *spotifyTrack {
	if i.Track != nil {
		return i.Track
	}
	return i.Item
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
	Items  spotifyPlaylistTracksPage `json:"items"`
}

func (r spotifyPlaylistResponse) initialPage() (page spotifyPlaylistTracksPage, usedItems bool) {
	if len(r.Tracks.Items) > 0 || r.Tracks.Total > 0 || r.Tracks.Next != "" {
		return r.Tracks, false
	}
	if len(r.Items.Items) > 0 || r.Items.Total > 0 || r.Items.Next != "" {
		return r.Items, true
	}
	return r.Tracks, false
}

func isSpotifyStatus(err error, codes ...int) bool {
	var apiErr *spotifyAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, code := range codes {
		if apiErr.StatusCode == code {
			return true
		}
	}
	return false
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

	if resp.StatusCode != http.StatusOK {
		return parseSpotifyAPIError(resp)
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("spotify decode: %w", err)
	}
	return nil
}

// FetchTrack fetches metadata for a single track via GET /v1/tracks/{id}.
// If the Web API returns HTTP 403, it falls back to public Spotify embed metadata
// and then oEmbed basic metadata (never audio scraping).
func (p *SpotifyProvider) FetchTrack(ctx context.Context, trackID string) (*SpotifyTrackMetadata, error) {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return nil, fmt.Errorf("spotify track ID is required")
	}

	var track spotifyTrack
	if err := p.doSpotifyGET(ctx, "/v1/tracks/"+url.PathEscape(id), &track); err != nil {
		if !isSpotifyStatus(err, http.StatusForbidden) {
			return nil, err
		}

		meta, embedErr := p.fetchTrackFromEmbed(ctx, id)
		if embedErr == nil {
			return meta, nil
		}

		oembedMeta, oembedErr := p.fetchTrackFromOEmbed(ctx, id)
		if oembedErr == nil {
			return oembedMeta, nil
		}

		return nil, fmt.Errorf(
			"%w (public fallback failed: embed: %v; oembed: %v; check Spotify Development Mode, item privacy, or Premium requirement)",
			err, embedErr, oembedErr,
		)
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
// and paginated GET /v1/playlists/{id}/tracks (retrying /items on 403/404) up to maxItems
// (default & max 100). If the Web API returns HTTP 403, it falls back to public Spotify
// embed metadata (never audio scraping).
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
		if !isSpotifyStatus(err, http.StatusForbidden) {
			return nil, err
		}

		embedPL, embedErr := p.fetchPlaylistFromEmbed(ctx, id, maxItems)
		if embedErr == nil {
			return embedPL, nil
		}

		return nil, fmt.Errorf(
			"%w (public embed fallback failed: %v; check Spotify Development Mode, playlist privacy, or Premium requirement)",
			err, embedErr,
		)
	}

	initial, useItemsEndpoint := pl.initialPage()
	out := &SpotifyPlaylistMetadata{
		SpotifyID: pl.ID,
		Name:      pl.Name,
		Total:     initial.Total,
		Tracks:    make([]SpotifyTrackMetadata, 0, min(maxItems, len(initial.Items))),
	}
	if out.SpotifyID == "" {
		out.SpotifyID = id
	}

	appendItems := func(items []spotifyPlaylistTrackItem) {
		for _, item := range items {
			if len(out.Tracks) >= maxItems {
				return
			}
			if item.IsLocal {
				continue
			}
			track := item.resolvedTrack()
			if track == nil || strings.TrimSpace(track.Name) == "" {
				continue
			}
			out.Tracks = append(out.Tracks, toSpotifyTrackMetadata(*track))
		}
	}

	appendItems(initial.Items)
	offset := initial.Offset + len(initial.Items)
	next := initial.Next

	for len(out.Tracks) < maxItems && next != "" && len(initial.Items) > 0 {
		remaining := maxItems - len(out.Tracks)
		pageLimit := min(remaining, spotifyPlaylistPageSize)
		q := url.Values{
			"offset": {strconv.Itoa(offset)},
			"limit":  {strconv.Itoa(pageLimit)},
		}.Encode()

		page, usedItems, err := p.fetchPlaylistPage(ctx, id, q, useItemsEndpoint)
		if err != nil {
			if isSpotifyStatus(err, http.StatusForbidden) && len(out.Tracks) == 0 {
				embedPL, embedErr := p.fetchPlaylistFromEmbed(ctx, id, maxItems)
				if embedErr == nil {
					return embedPL, nil
				}
				return nil, fmt.Errorf(
					"%w (public embed fallback failed: %v; check Spotify Development Mode, playlist privacy, or Premium requirement)",
					err, embedErr,
				)
			}
			return nil, err
		}
		useItemsEndpoint = usedItems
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

func (p *SpotifyProvider) fetchPlaylistPage(ctx context.Context, id, query string, preferItems bool) (spotifyPlaylistTracksPage, bool, error) {
	escapedID := url.PathEscape(id)
	var page spotifyPlaylistTracksPage

	if preferItems {
		err := p.doSpotifyGET(ctx, "/v1/playlists/"+escapedID+"/items?"+query, &page)
		return page, true, err
	}

	err := p.doSpotifyGET(ctx, "/v1/playlists/"+escapedID+"/tracks?"+query, &page)
	if err == nil {
		return page, false, nil
	}
	if !isSpotifyStatus(err, http.StatusForbidden, http.StatusNotFound) {
		return page, false, err
	}

	var itemsPage spotifyPlaylistTracksPage
	itemsErr := p.doSpotifyGET(ctx, "/v1/playlists/"+escapedID+"/items?"+query, &itemsPage)
	if itemsErr == nil {
		return itemsPage, true, nil
	}
	return itemsPage, true, itemsErr
}

type spotifyEmbedNextData struct {
	Props struct {
		PageProps struct {
			State struct {
				Data struct {
					Entity *spotifyEmbedEntity `json:"entity"`
				} `json:"data"`
			} `json:"state"`
		} `json:"pageProps"`
	} `json:"props"`
}

type spotifyEmbedEntity struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Duration int    `json:"duration"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	CoverArt *struct {
		Sources []struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"sources"`
	} `json:"coverArt"`
	VisualIdentity *struct {
		Image []struct {
			URL       string `json:"url"`
			MaxWidth  int    `json:"maxWidth"`
			MaxHeight int    `json:"maxHeight"`
		} `json:"image"`
	} `json:"visualIdentity"`
	TrackList []spotifyEmbedTrack `json:"trackList"`
}

type spotifyEmbedTrack struct {
	URI        string `json:"uri"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	Duration   int    `json:"duration"`
	EntityType string `json:"entityType"`
}

type spotifyOEmbedResponse struct {
	Title        string `json:"title"`
	ThumbnailURL string `json:"thumbnail_url"`
}

func (p *SpotifyProvider) fetchEmbedEntity(ctx context.Context, kind, id string) (*spotifyEmbedEntity, error) {
	endpoint := fmt.Sprintf("%s/embed/%s/%s", p.resolvedEmbedBaseURL(), kind, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build embed request: %w", err)
	}
	req.Header.Set("User-Agent", spotifyEmbedUserAgent)
	req.Header.Set("Accept", spotifyEmbedAcceptHeader)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed returned status %d", resp.StatusCode)
	}

	htmlBytes, err := io.ReadAll(io.LimitReader(resp.Body, spotifyEmbedMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read embed body: %w", err)
	}

	match := spotifyNextDataRE.FindSubmatch(htmlBytes)
	if len(match) < 2 {
		return nil, fmt.Errorf("embed __NEXT_DATA__ script not found")
	}

	var nextData spotifyEmbedNextData
	if err := json.Unmarshal(match[1], &nextData); err != nil {
		return nil, fmt.Errorf("decode embed __NEXT_DATA__: %w", err)
	}
	entity := nextData.Props.PageProps.State.Data.Entity
	if entity == nil {
		return nil, fmt.Errorf("embed entity missing")
	}
	return entity, nil
}

func (p *SpotifyProvider) fetchTrackFromEmbed(ctx context.Context, id string) (*SpotifyTrackMetadata, error) {
	entity, err := p.fetchEmbedEntity(ctx, "track", id)
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(entity.Name)
	if title == "" {
		title = strings.TrimSpace(entity.Title)
	}
	if title == "" {
		return nil, fmt.Errorf("embed track title missing")
	}

	artists := make([]string, 0, len(entity.Artists))
	for _, a := range entity.Artists {
		if name := strings.TrimSpace(a.Name); name != "" {
			artists = append(artists, name)
		}
	}
	if len(artists) == 0 {
		artists = splitEmbedArtists(entity.Subtitle)
	}

	primaryArtist := ""
	if len(artists) > 0 {
		primaryArtist = artists[0]
	}

	spotifyID := strings.TrimSpace(entity.ID)
	if spotifyID == "" {
		spotifyID = id
	}

	return &SpotifyTrackMetadata{
		SpotifyID:       spotifyID,
		Title:           title,
		Artist:          primaryArtist,
		Artists:         artists,
		DurationSeconds: entity.Duration / 1000,
		CoverURL:        pickBestEmbedCoverURL(entity),
		SpotifyURL:      "https://open.spotify.com/track/" + spotifyID,
	}, nil
}

func (p *SpotifyProvider) fetchPlaylistFromEmbed(ctx context.Context, id string, maxItems int) (*SpotifyPlaylistMetadata, error) {
	entity, err := p.fetchEmbedEntity(ctx, "playlist", id)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(entity.Name)
	if name == "" {
		name = strings.TrimSpace(entity.Title)
	}

	tracks := make([]SpotifyTrackMetadata, 0, min(maxItems, len(entity.TrackList)))
	for _, item := range entity.TrackList {
		if len(tracks) >= maxItems {
			break
		}
		if item.EntityType != "" && !strings.EqualFold(item.EntityType, "track") {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}

		artists := splitEmbedArtists(item.Subtitle)
		primaryArtist := ""
		if len(artists) > 0 {
			primaryArtist = artists[0]
		}

		trackID := extractSpotifyTrackIDFromURI(item.URI)
		spotifyURL := ""
		if trackID != "" {
			spotifyURL = "https://open.spotify.com/track/" + trackID
		}

		tracks = append(tracks, SpotifyTrackMetadata{
			SpotifyID:       trackID,
			Title:           title,
			Artist:          primaryArtist,
			Artists:         artists,
			DurationSeconds: item.Duration / 1000,
			SpotifyURL:      spotifyURL,
		})
	}

	if name == "" && len(tracks) == 0 {
		return nil, fmt.Errorf("embed playlist metadata empty")
	}

	spotifyID := strings.TrimSpace(entity.ID)
	if spotifyID == "" {
		spotifyID = id
	}

	total := len(entity.TrackList)
	if total < len(tracks) {
		total = len(tracks)
	}

	return &SpotifyPlaylistMetadata{
		SpotifyID: spotifyID,
		Name:      name,
		Total:     total,
		Tracks:    tracks,
	}, nil
}

func (p *SpotifyProvider) fetchTrackFromOEmbed(ctx context.Context, id string) (*SpotifyTrackMetadata, error) {
	trackURL := "https://open.spotify.com/track/" + url.PathEscape(id)
	endpoint := p.resolvedEmbedBaseURL() + "/oembed?url=" + url.QueryEscape(trackURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build oembed request: %w", err)
	}
	req.Header.Set("User-Agent", spotifyEmbedUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oembed request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oembed returned status %d", resp.StatusCode)
	}

	var oe spotifyOEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&oe); err != nil {
		return nil, fmt.Errorf("decode oembed: %w", err)
	}
	title := strings.TrimSpace(oe.Title)
	if title == "" {
		return nil, fmt.Errorf("oembed title missing")
	}

	return &SpotifyTrackMetadata{
		SpotifyID:  id,
		Title:      title,
		CoverURL:   strings.TrimSpace(oe.ThumbnailURL),
		SpotifyURL: "https://open.spotify.com/track/" + id,
	}, nil
}

func pickBestEmbedCoverURL(entity *spotifyEmbedEntity) string {
	if entity == nil {
		return ""
	}
	bestURL := ""
	bestWidth := -1
	if entity.VisualIdentity != nil {
		for _, img := range entity.VisualIdentity.Image {
			u := strings.TrimSpace(img.URL)
			if u == "" {
				continue
			}
			if img.MaxWidth > bestWidth {
				bestWidth = img.MaxWidth
				bestURL = u
			}
		}
	}
	if bestURL != "" {
		return bestURL
	}
	if entity.CoverArt != nil {
		for _, src := range entity.CoverArt.Sources {
			u := strings.TrimSpace(src.URL)
			if u == "" {
				continue
			}
			if src.Width > bestWidth {
				bestWidth = src.Width
				bestURL = u
			}
		}
	}
	return bestURL
}

func splitEmbedArtists(subtitle string) []string {
	normalized := strings.ReplaceAll(subtitle, "\u00a0", " ")
	parts := strings.Split(normalized, ",")
	artists := make([]string, 0, len(parts))
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" {
			artists = append(artists, name)
		}
	}
	return artists
}

func extractSpotifyTrackIDFromURI(uri string) string {
	const prefix = "spotify:track:"
	trimmed := strings.TrimSpace(uri)
	if strings.HasPrefix(trimmed, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
	}
	return ""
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
