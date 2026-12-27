package recommendation

import "time"

type RadioSession struct {
	ID             string    `json:"id" db:"id"`
	UserID         string    `json:"user_id" db:"user_id"`
	SeedTrackID    string    `json:"seed_track_id" db:"seed_track_id"`
	SeedType       string    `json:"seed_type" db:"seed_type"`
	PlayedTrackIDs []string  `json:"played_track_ids" db:"played_track_ids"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	LastActiveAt   time.Time `json:"last_active_at" db:"last_active_at"`
}

type RadioTrackItem struct {
	ID              string  `json:"id" db:"id"`
	Title           string  `json:"title" db:"title"`
	ArtistName      string  `json:"artist_name" db:"artist_name"`
	ArtistID        *string `json:"artist_id,omitempty" db:"artist_id"`
	AlbumTitle      *string `json:"album_title,omitempty" db:"album_title"`
	CoverURL        *string `json:"cover_url,omitempty" db:"cover_url"`
	AudioURL        *string `json:"audio_url,omitempty" db:"audio_url"`
	DurationSeconds *int    `json:"duration_seconds,omitempty" db:"duration_seconds"`
	SimilarityScore float64 `json:"similarity_score,omitempty" db:"-"`
}

type StartRadioResponse struct {
	SessionID string           `json:"session_id"`
	Tracks    []RadioTrackItem `json:"tracks"`
}

type NextBatchResponse struct {
	Tracks  []RadioTrackItem `json:"tracks"`
	HasMore bool             `json:"has_more"`
}
