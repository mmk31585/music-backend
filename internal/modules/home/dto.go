package home

import "time"

// LookupRequest is the request body for POST /tracks/lookup.
type LookupRequest struct {
	IDs []string `json:"ids" validate:"required,min=1,max=50"`
}

// LookupResponse is the response body for POST /tracks/lookup.
type LookupResponse struct {
	Results []LookupResult `json:"results"`
}

// TrackCardResponse is the JSON representation of a TrackCard.
type TrackCardResponse struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	ArtistID    *string    `json:"artist_id,omitempty"`
	ArtistName  *string    `json:"artist_name,omitempty"`
	AlbumID     *string    `json:"album_id,omitempty"`
	AlbumTitle  *string    `json:"album_title,omitempty"`
	CoverSmall  *string    `json:"cover_small,omitempty"`
	CoverMedium *string    `json:"cover_medium,omitempty"`
	CoverLarge  *string    `json:"cover_large,omitempty"`
	DurationMs  *int       `json:"duration_ms,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Playable    bool       `json:"playable"`
}

// toCardResponse converts a TrackCard to its JSON response form.
func toCardResponse(c *TrackCard) TrackCardResponse {
	return TrackCardResponse{
		ID:          c.ID,
		Title:       c.Title,
		ArtistID:    c.ArtistID,
		ArtistName:  c.ArtistName,
		AlbumID:     c.AlbumID,
		AlbumTitle:  c.AlbumTitle,
		CoverSmall:  c.CoverSmall,
		CoverMedium: c.CoverMedium,
		CoverLarge:  c.CoverLarge,
		DurationMs:  c.DurationMs,
		PublishedAt: c.PublishedAt,
		Playable:    c.Playable,
	}
}

// NewReleasesRequest is the query params for GET /tracks/new-releases.
type NewReleasesRequest struct {
	Limit      int    `form:"limit" validate:"omitempty,min=1,max=50"`
	Cursor     string `form:"cursor" validate:"omitempty"`
	Scope      string `form:"scope" validate:"omitempty,oneof=home"`
	WindowDays int    `form:"window_days" validate:"omitempty,min=1"`
}

// NewReleasesResponse is the response body for GET /tracks/new-releases.
type NewReleasesResponse struct {
	Items      []TrackCardResponse `json:"items"`
	HasMore    bool                `json:"has_more"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

// Compile-time checks.
var _ = time.Time{}
