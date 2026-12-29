package recommendation

type HomeFeedSection struct {
	ID             string      `json:"id"`
	Title          string      `json:"title"`
	TitleFa        string      `json:"title_fa,omitempty"`
	Subtitle       string      `json:"subtitle,omitempty"`
	Type           string      `json:"type"`
	ReasonCode     string      `json:"reason_code,omitempty"`
	SeedTrackTitle string      `json:"seed_track_title,omitempty"`
	SeedArtistName string      `json:"seed_artist_name,omitempty"`
	Items          []TrackItem `json:"items"`
	SeedTrack      *TrackItem  `json:"seed_track,omitempty"`
}

type HomeFeedOptions struct {
	Refresh bool
	Seed    string
	Hour    *int // Optional 0-23; nil derives from server time
}

type HomeFeedResponse struct {
	Sections []HomeFeedSection `json:"sections"`
}
