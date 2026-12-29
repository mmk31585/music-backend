package library

import "time"

type LikedTrack struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	TrackID   string    `json:"track_id"`
	CreatedAt time.Time `json:"created_at"`
}

type LikedAlbum struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	AlbumID   string    `json:"album_id"`
	CreatedAt time.Time `json:"created_at"`
}

type FollowedArtist struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	ArtistID  string    `json:"artist_id"`
	CreatedAt time.Time `json:"created_at"`
}

type PlayHistory struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	TrackID   string    `json:"track_id"`
	Duration  *int      `json:"duration,omitempty"`
	Completed *bool     `json:"completed,omitempty"`
	PlayedAt  time.Time `json:"played_at"`
}

type LibraryTrackItem struct {
	TrackID         string     `json:"track_id"`
	Title           string     `json:"title"`
	ArtistID        *string    `json:"artist_id,omitempty"`
	ArtistName      *string    `json:"artist_name,omitempty"`
	AlbumID         *string    `json:"album_id,omitempty"`
	AlbumTitle      *string    `json:"album_title,omitempty"`
	CoverURL        *string    `json:"cover_url,omitempty"`
	CoverKey        *string    `json:"-"`
	AudioURL        *string    `json:"audio_url,omitempty"`
	DurationSeconds *int       `json:"duration_seconds,omitempty"`
	AddedAt         time.Time  `json:"added_at"`
	LastPlayedAt    *time.Time `json:"last_played_at,omitempty"`
}

type LibraryAlbumItem struct {
	AlbumID     string     `json:"album_id"`
	Title       string     `json:"title"`
	ArtistID    *string    `json:"artist_id,omitempty"`
	ArtistName  *string    `json:"artist_name,omitempty"`
	CoverURL    *string    `json:"cover_url,omitempty"`
	CoverKey    *string    `json:"-"`
	ReleaseDate *time.Time `json:"release_date,omitempty"`
	AddedAt     time.Time  `json:"added_at"`
}

type LibraryArtistItem struct {
	ArtistID   string    `json:"artist_id"`
	Name       string    `json:"name"`
	CoverURL   *string   `json:"cover_url,omitempty"`
	ImageKey   *string   `json:"-"`
	FollowedAt time.Time `json:"followed_at"`
}
