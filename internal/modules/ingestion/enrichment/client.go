package enrichment

import (
	"context"
	"strings"
)

type Source string

const (
	SourceFile        Source = "file"
	SourceMusicBrainz Source = "musicbrainz"
	SourceLastFM      Source = "lastfm"
	SourceSpotify     Source = "spotify"
	SourceLRCLib      Source = "lrclib"
)

// EnrichScope defines which sources to run during enrichment.
// Empty or nil means run all sources.
type EnrichScope []Source

type Confidence string

const (
	ConfidenceExact    Confidence = "exact_match"
	ConfidenceFuzzy    Confidence = "fuzzy"
	ConfidenceFallback Confidence = "fallback"
)

type SourceStatus string

const (
	SourceStatusSuccess       SourceStatus = "success"
	SourceStatusFailed        SourceStatus = "failed"
	SourceStatusSkipped       SourceStatus = "skipped"
	SourceStatusNotConfigured SourceStatus = "not_configured"
)

type SourceResult struct {
	Source Source       `json:"source"`
	Status SourceStatus `json:"status"`
	Result interface{}  `json:"result,omitempty"`
	Err    string       `json:"error,omitempty"`
}

type TrackQuery struct {
	Title    string
	Artist   string
	Album    string
	Duration int // seconds, used by LRCLIB for matching
}

type MusicBrainzResult struct {
	MBID        string   `json:"mbid"`
	Title       string   `json:"title"`
	ArtistName  string   `json:"artistName"`
	Artists     []string `json:"artists,omitempty"`
	ArtistMBID  string   `json:"artistMbid"`
	AlbumName   string   `json:"albumName"`
	AlbumMBID   string   `json:"albumMbid"`
	ReleaseYear int      `json:"releaseYear"`
	Duration    int      `json:"duration"`
	Genres      []string `json:"genres"`
}

type LastFMResult struct {
	PlayCount      int      `json:"playCount"`
	ListenerCount  int      `json:"listenerCount"`
	Tags           []string `json:"tags"`
	ArtistBio      string   `json:"artistBio"`
	ArtistImageURL string   `json:"artistImageUrl"`
	AlbumCoverURL  string   `json:"albumCoverUrl"`
	SimilarArtists []string `json:"similarArtists"`
}

type SpotifyResult struct {
	SpotifyID      string   `json:"spotifyId"`
	ArtistName     string   `json:"artistName,omitempty"`
	Artists        []string `json:"artists,omitempty"`
	PreviewURL     string   `json:"previewUrl"`
	AlbumCoverURL  string   `json:"albumCoverUrl"`
	ArtistImageURL string   `json:"artistImageUrl"`
	Popularity     int      `json:"popularity"`
}

type EnrichedSuggestion struct {
	Field      string      `json:"field"`
	Value      interface{} `json:"value"`
	Source     Source      `json:"source"`
	Confidence Confidence  `json:"confidence"`
}

type EnrichmentResult struct {
	MusicBrainz   *MusicBrainzResult   `json:"musicbrainz,omitempty"`
	LastFM        *LastFMResult        `json:"lastfm,omitempty"`
	Spotify       *SpotifyResult       `json:"spotify,omitempty"`
	LRCLib        *LRCLibResult        `json:"lrclib,omitempty"`
	Suggestions   []EnrichedSuggestion `json:"suggestions"`
	Attempted     bool                 `json:"enrichment_attempted"`
	SourceResults []SourceResult       `json:"source_results,omitempty"`
}

type MusicBrainzClient interface {
	SearchRecording(ctx context.Context, query TrackQuery) (*MusicBrainzResult, error)
}

type LastFMClient interface {
	SearchTrack(ctx context.Context, query TrackQuery) (*LastFMResult, error)
	SearchArtist(ctx context.Context, name string) (*LastFMResult, error)
}

type SpotifyClient interface {
	SearchTrack(ctx context.Context, query TrackQuery) (*SpotifyResult, error)
	SearchArtistImage(ctx context.Context, name string) (string, error)
}

type DeezerClient interface {
	SearchArtistImage(ctx context.Context, name string) (string, error)
	SearchAlbumCover(ctx context.Context, albumTitle, artistName string) (string, error)
}

type CoverArtClient interface {
	SearchAlbumCover(ctx context.Context, albumTitle, artistName string) (string, error)
}

// ParseScope converts a query string scope (e.g. "all", "lyrics", "cover", "artist",
// or a comma-separated list of source names) into an EnrichScope.
// An empty or unrecognised scope defaults to running all sources.
func ParseScope(scope string) EnrichScope {
	if scope == "" {
		return nil
	}
	parts := splitComma(scope)
	out := make(EnrichScope, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		switch strings.ToLower(p) {
		case "all":
			out = append(out, SourceMusicBrainz, SourceLastFM, SourceSpotify, SourceLRCLib)
		case "lyrics":
			out = append(out, SourceLRCLib)
		case "cover":
			out = append(out, SourceMusicBrainz, SourceLastFM, SourceSpotify)
		case "artist":
			out = append(out, SourceLastFM, SourceSpotify)
		default:
			out = append(out, Source(p))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

// ScopeContains reports whether the given EnrichScope includes the source.
func ScopeContains(scope EnrichScope, s Source) bool {
	for _, src := range scope {
		if src == s {
			return true
		}
	}
	return false
}
