package browse

import (
	"time"

	"github.com/google/uuid"
)

const (
	DefaultLimit         = 20
	MaxLimit             = 100
	OverviewSectionLimit = 12

	AlbumSortReleaseDateDesc = "release_date_desc"
	AlbumSortReleaseDateAsc  = "release_date_asc"
	AlbumSortPopular         = "popular"
	AlbumSortTitle           = "title"

	ArtistSortPopular = "popular"
	ArtistSortNewest  = "newest"
	ArtistSortName    = "name"
)

// GenreSummary represents a genre with its discoverable track and album counts.
type GenreSummary struct {
	ID         uuid.UUID `db:"id" json:"id"`
	Name       string    `db:"name" json:"name"`
	Slug       string    `db:"slug" json:"slug"`
	TrackCount int64     `db:"track_count" json:"track_count"`
	AlbumCount int64     `db:"album_count" json:"album_count"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
}

// YearSummary represents a release year with the count of albums released in it.
type YearSummary struct {
	Year       int   `db:"year" json:"year"`
	Decade     int   `db:"decade" json:"decade"`
	AlbumCount int64 `db:"album_count" json:"album_count"`
}

// DecadeSummary groups release years into a decade bucket.
type DecadeSummary struct {
	Decade     int    `json:"decade"`
	Label      string `json:"label"`
	AlbumCount int64  `json:"album_count"`
	Years      []int  `json:"years"`
}

// YearsResponse contains decades and individual years derived from albums.release_date.
type YearsResponse struct {
	Decades []DecadeSummary `json:"decades"`
	Years   []YearSummary   `json:"years"`
}

// AlbumItem represents an album in browse listing responses.
type AlbumItem struct {
	ID          uuid.UUID  `db:"id" json:"id"`
	ArtistID    uuid.UUID  `db:"artist_id" json:"artist_id"`
	ArtistName  *string    `db:"artist_name" json:"artist_name"`
	ArtistSlug  *string    `db:"artist_slug" json:"artist_slug"`
	Title       string     `db:"title" json:"title"`
	Slug        string     `db:"slug" json:"slug"`
	CoverURL    *string    `db:"cover_url" json:"cover_url"`
	CoverKey    *string    `db:"cover_key" json:"-"`
	ReleaseDate *time.Time `db:"release_date" json:"release_date"`
	AlbumType   string     `db:"album_type" json:"album_type"`
	TrackCount  int64      `db:"track_count" json:"track_count"`
	PlayCount   int64      `db:"play_count" json:"play_count"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
}

// ArtistItem represents an artist in browse listing responses.
type ArtistItem struct {
	ID               uuid.UUID `db:"id" json:"id"`
	Name             string    `db:"name" json:"name"`
	Slug             string    `db:"slug" json:"slug"`
	ImageURL         *string   `db:"image_url" json:"image_url"`
	ImageKey         *string   `db:"image_key" json:"-"`
	Country          *string   `db:"country" json:"country"`
	IsVerified       bool      `db:"is_verified" json:"is_verified"`
	MonthlyListeners int64     `db:"monthly_listeners" json:"monthly_listeners"`
	AlbumCount       int64     `db:"album_count" json:"album_count"`
	TrackCount       int64     `db:"track_count" json:"track_count"`
	CreatedAt        time.Time `db:"created_at" json:"created_at"`
}

// OverviewResponse is returned by GET /api/v1/browse.
type OverviewResponse struct {
	Genres         []GenreSummary  `json:"genres"`
	Decades        []DecadeSummary `json:"decades"`
	Years          []YearSummary   `json:"years"`
	PopularAlbums  []AlbumItem     `json:"popular_albums"`
	NewReleases    []AlbumItem     `json:"new_releases"`
	PopularArtists []ArtistItem    `json:"popular_artists"`
}

// AlbumFilter holds combinable query filters for browsing albums.
type AlbumFilter struct {
	Genre       string // genre slug or UUID
	YearFrom    *int
	YearTo      *int
	ArtistID    *uuid.UUID
	ReleaseType string // filters albums.album_type
	Sort        string
	Limit       int
	Offset      int
}

// ArtistFilter holds combinable query filters for browsing artists.
type ArtistFilter struct {
	Genre   string // genre slug or UUID
	Country string // ISO 3166-1 alpha-2 country code
	Sort    string
	Limit   int
	Offset  int
}

// PageResponse wraps a paginated browse list response.
type PageResponse[T any] struct {
	Items   []T   `json:"items"`
	Total   int64 `json:"total"`
	Limit   int   `json:"limit"`
	Offset  int   `json:"offset"`
	HasMore bool  `json:"has_more"`
}
