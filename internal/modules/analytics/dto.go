package analytics

type TrackEventRequest struct {
	EventType  string         `json:"event_type" binding:"required"`
	TrackID    string         `json:"track_id,omitempty"`
	ArtistID   string         `json:"artist_id,omitempty"`
	AlbumID    string         `json:"album_id,omitempty"`
	PlaylistID string         `json:"playlist_id,omitempty"`
	Query      string         `json:"query,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type TrackEventResponse struct {
	Message string `json:"message"`
}

// Home analytics events are self-hosted, contain no PII, and are submitted in
// batches. Only the allowlisted properties below are accepted; anything else
// in the request body is dropped.
var AllowedHomeEventNames = map[string]bool{
	string(EventHomeViewed):          true,
	string(EventHomeSectionViewed):   true,
	string(EventTrackClicked):        true,
	string(EventSectionViewAll):      true,
	string(EventFeaturedTrackClicked): true,
	string(EventHistoryTrackClicked): true,
}

var AllowedHomeProperties = map[string]bool{
	"section":  true,
	"position": true,
	"track_id": true,
	"kind":     true,
	"surface":  true,
}

// MaxHomeEventsBatch is the maximum number of events accepted in a single
// /analytics/events batch submission.
const MaxHomeEventsBatch = 20

// MaxHomeEventsBodyBytes is the maximum request body size for a batch
// submission (8 KB).
const MaxHomeEventsBodyBytes = 8 * 1024

type HomeAnalyticsEvent struct {
	EventName   string `json:"event_name" binding:"required"`
	Section     string `json:"section,omitempty"`
	Position    *int   `json:"position,omitempty"`
	TrackID     string `json:"track_id,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Surface     string `json:"surface,omitempty"`
	AnonymousID string `json:"anonymous_id,omitempty"`
}

type HomeAnalyticsBatchRequest struct {
	Events []HomeAnalyticsEvent `json:"events" binding:"required,min=1,max=20"`
}

type HomeAnalyticsBatchResponse struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
}


type TopTrackStat struct {
	TrackID         string `json:"track_id" db:"track_id"`
	Title           string `json:"title" db:"title"`
	ArtistName      string `json:"artist_name" db:"artist_name"`
	DurationSeconds int    `json:"duration_seconds" db:"duration_seconds"`
	PlayCount       int    `json:"play_count" db:"play_count"`
	UniqueListeners int    `json:"unique_listeners" db:"unique_listeners"`
	CompletedCount  int    `json:"completed_count" db:"completed_count"`
}

type OverviewResponse struct {
	TotalTracks     int            `json:"total_tracks"`
	TotalUsers      int            `json:"total_users"`
	TotalAlbums     int            `json:"total_albums"`
	TotalPlays      int            `json:"total_plays"`
	CompletedPlays  int            `json:"completed_plays"`
	TotalLikes      int            `json:"total_likes"`
	TotalPlaylists  int            `json:"total_playlists"`
	ActiveUsers24h  int            `json:"active_users_last_24h"`
	ActiveUsers7d   int            `json:"active_users_last_7d"`
	ActiveUsers30d  int            `json:"active_users_last_30d"`
	StorageUsedMB   float64        `json:"storage_used_mb"`
	TopTracks       []TopTrackStat `json:"top_tracks"`
}
