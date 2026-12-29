package importcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"

	appErr "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/search"
	modsearch "github.com/mmk31585/music-backend/internal/modules/search"
	"github.com/mmk31585/music-backend/internal/platform/fuzzy"
)

const (
	// SpotifyMetadataSource identifies drafts created by the metadata-only Spotify importer.
	SpotifyMetadataSource = "spotify_metadata"
	// MaxSpotifyPlaylistImportLimit caps playlist metadata imports to stay safe on serverless timeouts.
	MaxSpotifyPlaylistImportLimit = search.DefaultSpotifyPlaylistLimit
)

// ErrInvalidSpotifyURL is returned when an input is not a valid Spotify track or playlist URL/URI.
var ErrInvalidSpotifyURL = errors.New("invalid spotify track or playlist URL or URI")

// SpotifyKind represents the supported Spotify resource kinds.
type SpotifyKind string

const (
	SpotifyKindTrack    SpotifyKind = "track"
	SpotifyKindPlaylist SpotifyKind = "playlist"
)

// SpotifyRef represents a parsed Spotify track or playlist reference.
type SpotifyRef struct {
	Kind SpotifyKind
	ID   string
}

// ParseSpotifyRef parses a Spotify track or playlist URL or URI:
//   - https://open.spotify.com/track/<id>[?si=...]
//   - https://open.spotify.com/playlist/<id>[?si=...]
//   - spotify:track:<id>
//   - spotify:playlist:<id>
func ParseSpotifyRef(raw string) (SpotifyRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SpotifyRef{}, fmt.Errorf("%w: empty input", ErrInvalidSpotifyURL)
	}

	if strings.HasPrefix(strings.ToLower(trimmed), "spotify:") {
		parts := strings.Split(trimmed, ":")
		if len(parts) != 3 {
			return SpotifyRef{}, fmt.Errorf("%w: malformed spotify URI", ErrInvalidSpotifyURL)
		}
		kind, ok := parseSpotifyKind(parts[1])
		if !ok {
			return SpotifyRef{}, fmt.Errorf("%w: unsupported URI type %q", ErrInvalidSpotifyURL, parts[1])
		}
		id := parts[2]
		if !isValidSpotifyID(id) {
			return SpotifyRef{}, fmt.Errorf("%w: invalid spotify ID", ErrInvalidSpotifyURL)
		}
		return SpotifyRef{Kind: kind, ID: id}, nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return SpotifyRef{}, fmt.Errorf("%w: malformed URL", ErrInvalidSpotifyURL)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return SpotifyRef{}, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidSpotifyURL, parsed.Scheme)
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "open.spotify.com" {
		return SpotifyRef{}, fmt.Errorf("%w: host must be open.spotify.com", ErrInvalidSpotifyURL)
	}

	rawSegs := strings.Split(parsed.Path, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, s := range rawSegs {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) >= 3 && strings.HasPrefix(strings.ToLower(segs[0]), "intl-") {
		segs = segs[1:]
	}
	if len(segs) != 2 {
		return SpotifyRef{}, fmt.Errorf("%w: expected /track/<id> or /playlist/<id>", ErrInvalidSpotifyURL)
	}

	kind, ok := parseSpotifyKind(segs[0])
	if !ok {
		return SpotifyRef{}, fmt.Errorf("%w: unsupported path type %q", ErrInvalidSpotifyURL, segs[0])
	}
	id := segs[1]
	if !isValidSpotifyID(id) {
		return SpotifyRef{}, fmt.Errorf("%w: invalid spotify ID", ErrInvalidSpotifyURL)
	}
	return SpotifyRef{Kind: kind, ID: id}, nil
}

func parseSpotifyKind(s string) (SpotifyKind, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "track":
		return SpotifyKindTrack, true
	case "playlist":
		return SpotifyKindPlaylist, true
	default:
		return "", false
	}
}

func isValidSpotifyID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum {
			return false
		}
	}
	return true
}

// SpotifyMetadataImportRequest is the request body for POST /api/v1/admin/import/spotify-metadata.
type SpotifyMetadataImportRequest struct {
	URL   string `json:"url" binding:"required"`
	Limit int    `json:"limit,omitempty"`
}

// SpotifyMetadataDraftSummary summarizes one track processed during a Spotify metadata import.
type SpotifyMetadataDraftSummary struct {
	ID        string `json:"id,omitempty"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Status    string `json:"status"`
	Duplicate bool   `json:"duplicate"`
	Error     string `json:"error,omitempty"`
}

// SpotifyMetadataImportResponse is the summary returned by POST /api/v1/admin/import/spotify-metadata.
type SpotifyMetadataImportResponse struct {
	Kind              string                        `json:"kind"`
	Name              string                        `json:"name"`
	Total             int                           `json:"total"`
	Created           int                           `json:"created"`
	SkippedDuplicates int                           `json:"skipped_duplicates"`
	Failed            int                           `json:"failed"`
	Drafts            []SpotifyMetadataDraftSummary `json:"drafts"`
}

// SpotifyMetadataFetcher fetches track and playlist metadata from Spotify Web API.
type SpotifyMetadataFetcher interface {
	IsConfigured() bool
	FetchTrack(ctx context.Context, trackID string) (*search.SpotifyTrackMetadata, error)
	FetchPlaylistTracks(ctx context.Context, playlistID string, maxItems int) (*search.SpotifyPlaylistMetadata, error)
}

// SpotifyDraftStore checks duplicates and persists metadata-only ingestion drafts.
type SpotifyDraftStore interface {
	FindDuplicate(ctx context.Context, isrc, normTitle, normArtist string) (bool, error)
	CreateReviewDraft(ctx context.Context, userID string, track search.SpotifyTrackMetadata) (string, error)
}

// SpotifyMetadataImporter imports Spotify track/playlist metadata into ingestion review drafts.
type SpotifyMetadataImporter struct {
	logger  *zap.Logger
	fetcher SpotifyMetadataFetcher
	store   SpotifyDraftStore
}

func NewSpotifyMetadataImporter(logger *zap.Logger, fetcher SpotifyMetadataFetcher, store SpotifyDraftStore) *SpotifyMetadataImporter {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &SpotifyMetadataImporter{
		logger:  logger,
		fetcher: fetcher,
		store:   store,
	}
}

func normalizeSpotifyMetaText(s string) string {
	s = modsearch.NormalizePersian(s)
	s = strings.NewReplacer(
		"\u200c", "", // ZWNJ
		"\u200b", "", // ZWSP
		"\u200e", "", // LRM
		"\u200f", "", // RLM
		"\u0640", "", // tatweel
		"\ufeff", "", // BOM
	).Replace(s)
	return fuzzy.Normalize(s)
}

func clampSpotifyLimit(limit int) int {
	if limit <= 0 {
		return MaxSpotifyPlaylistImportLimit
	}
	if limit > MaxSpotifyPlaylistImportLimit {
		return MaxSpotifyPlaylistImportLimit
	}
	return limit
}

// Import fetches Spotify metadata for a track or playlist URL/URI, skips duplicates,
// and creates ingestion_drafts rows with status='review' and source='spotify_metadata'.
func (imp *SpotifyMetadataImporter) Import(ctx context.Context, rawURL string, limit int, userID string) (*SpotifyMetadataImportResponse, error) {
	ref, err := ParseSpotifyRef(rawURL)
	if err != nil {
		return nil, appErr.New(http.StatusBadRequest, appErr.CodeBadRequest, err.Error(), nil)
	}

	if imp.fetcher == nil || !imp.fetcher.IsConfigured() {
		return nil, appErr.New(
			http.StatusServiceUnavailable,
			"SPOTIFY_NOT_CONFIGURED",
			"Spotify credentials (SPOTIFY_CLIENT_ID / SPOTIFY_CLIENT_SECRET) are not configured",
			nil,
		)
	}
	if imp.store == nil {
		return nil, appErr.New(http.StatusInternalServerError, appErr.CodeInternal, "draft store not configured", nil)
	}

	clampedLimit := clampSpotifyLimit(limit)

	var (
		name   string
		tracks []search.SpotifyTrackMetadata
	)
	switch ref.Kind {
	case SpotifyKindTrack:
		track, err := imp.fetcher.FetchTrack(ctx, ref.ID)
		if err != nil {
			return nil, mapSpotifyFetchError(err)
		}
		name = track.Title
		tracks = []search.SpotifyTrackMetadata{*track}
	case SpotifyKindPlaylist:
		playlist, err := imp.fetcher.FetchPlaylistTracks(ctx, ref.ID, clampedLimit)
		if err != nil {
			return nil, mapSpotifyFetchError(err)
		}
		name = playlist.Name
		tracks = playlist.Tracks
	}

	resp := &SpotifyMetadataImportResponse{
		Kind:   string(ref.Kind),
		Name:   name,
		Total:  len(tracks),
		Drafts: make([]SpotifyMetadataDraftSummary, 0, len(tracks)),
	}

	seenISRC := make(map[string]struct{}, len(tracks))
	seenTitleArtist := make(map[string]struct{}, len(tracks))

	for _, t := range tracks {
		normISRC := strings.ToLower(strings.TrimSpace(t.ISRC))
		normTitle := normalizeSpotifyMetaText(t.Title)
		normArtist := normalizeSpotifyMetaText(t.Artist)
		pairKey := normTitle + "\x00" + normArtist

		isDuplicate := false
		if normISRC != "" {
			if _, ok := seenISRC[normISRC]; ok {
				isDuplicate = true
			}
		}
		if !isDuplicate && normTitle != "" && normArtist != "" {
			if _, ok := seenTitleArtist[pairKey]; ok {
				isDuplicate = true
			}
		}

		if !isDuplicate {
			dup, dupErr := imp.store.FindDuplicate(ctx, normISRC, normTitle, normArtist)
			if dupErr != nil {
				resp.Failed++
				resp.Drafts = append(resp.Drafts, SpotifyMetadataDraftSummary{
					Title:     t.Title,
					Artist:    t.Artist,
					Status:    "failed",
					Duplicate: false,
					Error:     dupErr.Error(),
				})
				imp.logger.Warn("spotify duplicate check failed",
					zap.String("spotify_id", t.SpotifyID),
					zap.String("title", t.Title),
					zap.Error(dupErr),
				)
				continue
			}
			isDuplicate = dup
		}

		if isDuplicate {
			resp.SkippedDuplicates++
			resp.Drafts = append(resp.Drafts, SpotifyMetadataDraftSummary{
				Title:     t.Title,
				Artist:    t.Artist,
				Status:    "skipped",
				Duplicate: true,
			})
			continue
		}

		draftID, createErr := imp.store.CreateReviewDraft(ctx, userID, t)
		if createErr != nil {
			resp.Failed++
			resp.Drafts = append(resp.Drafts, SpotifyMetadataDraftSummary{
				Title:     t.Title,
				Artist:    t.Artist,
				Status:    "failed",
				Duplicate: false,
				Error:     createErr.Error(),
			})
			imp.logger.Warn("failed to create spotify metadata review draft",
				zap.String("spotify_id", t.SpotifyID),
				zap.String("title", t.Title),
				zap.Error(createErr),
			)
			continue
		}

		if normISRC != "" {
			seenISRC[normISRC] = struct{}{}
		}
		if normTitle != "" && normArtist != "" {
			seenTitleArtist[pairKey] = struct{}{}
		}

		resp.Created++
		resp.Drafts = append(resp.Drafts, SpotifyMetadataDraftSummary{
			ID:        draftID,
			Title:     t.Title,
			Artist:    t.Artist,
			Status:    "review",
			Duplicate: false,
		})
	}

	return resp, nil
}

func mapSpotifyFetchError(err error) error {
	switch {
	case errors.Is(err, search.ErrSpotifyNotConfigured):
		return appErr.New(
			http.StatusServiceUnavailable,
			"SPOTIFY_NOT_CONFIGURED",
			"Spotify credentials (SPOTIFY_CLIENT_ID / SPOTIFY_CLIENT_SECRET) are not configured",
			nil,
		)
	case errors.Is(err, search.ErrSpotifyNotFound):
		return appErr.New(http.StatusNotFound, appErr.CodeNotFound, "Spotify track or playlist not found", nil)
	default:
		return appErr.New(http.StatusBadGateway, "SPOTIFY_API_ERROR", "failed to fetch metadata from Spotify: "+err.Error(), nil)
	}
}

type spotifyDraftExtractedMetadata struct {
	Source          string   `json:"source"`
	Title           string   `json:"title,omitempty"`
	Artist          string   `json:"artist,omitempty"`
	Artists         []string `json:"artists,omitempty"`
	Album           string   `json:"album,omitempty"`
	Duration        float64  `json:"duration,omitempty"`
	DurationSeconds int      `json:"duration_seconds,omitempty"`
	Format          string   `json:"format,omitempty"`
	HasCoverArt     bool     `json:"hasCoverArt"`
	CoverURL        string   `json:"cover_url,omitempty"`
	CoverURLCamel   string   `json:"coverUrl,omitempty"`
	ISRC            string   `json:"isrc,omitempty"`
	SpotifyID       string   `json:"spotify_id,omitempty"`
	SpotifyURL      string   `json:"spotify_url,omitempty"`
}

type spotifyDraftFinalMetadata struct {
	Source          string `json:"source"`
	Title           string `json:"title,omitempty"`
	Artist          string `json:"artist,omitempty"`
	Album           string `json:"album,omitempty"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
	CoverURL        string `json:"cover_url,omitempty"`
	ISRC            string `json:"isrc,omitempty"`
	SpotifyID       string `json:"spotify_id,omitempty"`
	SpotifyURL      string `json:"spotify_url,omitempty"`
}

// SQLSpotifyDraftStore implements SpotifyDraftStore against existing ingestion_drafts and tracks tables.
type SQLSpotifyDraftStore struct {
	db *sqlx.DB
}

func NewSQLSpotifyDraftStore(db *sqlx.DB) *SQLSpotifyDraftStore {
	return &SQLSpotifyDraftStore{db: db}
}

// normalizeSQLExpr normalizes Persian/Arabic characters, strips ZWNJ/tatweel/diacritics/punctuation,
// lowercases, and collapses whitespace so SQL comparisons match normalizeSpotifyMetaText across locales.
func normalizeSQLExpr(expr string) string {
	return fmt.Sprintf(
		`BTRIM(REGEXP_REPLACE(REGEXP_REPLACE(LOWER(TRANSLATE(COALESCE(%s, ''), 'يكة٠١٢٣٤٥٦٧٨٩' || E'\u200c\u200b\u200e\u200f\u0640\ufeff\u064b\u064c\u064d\u064e\u064f\u0650\u0651\u0652\u0653', 'یکه۰۱۲۳۴۵۶۷۸۹')), '[[:punct:]]+', '', 'g'), '\s+', ' ', 'g'))`,
		expr,
	)
}

func (s *SQLSpotifyDraftStore) FindDuplicate(ctx context.Context, isrc, normTitle, normArtist string) (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("database not configured")
	}

	// 1. Check existing non-rejected ingestion drafts by ISRC.
	if isrc != "" {
		var exists bool
		err := s.db.GetContext(ctx, &exists, `
			SELECT EXISTS (
				SELECT 1
				FROM ingestion_drafts
				WHERE status <> 'rejected'
				  AND (
					LOWER(COALESCE(extracted_metadata->>'isrc', '')) = $1
					OR LOWER(COALESCE(final_metadata->>'isrc', '')) = $1
				  )
			)
		`, isrc)
		if err != nil {
			return false, fmt.Errorf("check duplicate draft by isrc: %w", err)
		}
		if exists {
			return true, nil
		}
	}

	if normTitle == "" || normArtist == "" {
		return false, nil
	}

	// 2. Check existing non-rejected ingestion drafts by normalized (title, artist).
	var draftExists bool
	draftQuery := fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM ingestion_drafts
			WHERE status <> 'rejected'
			  AND (
				(%s = $1 AND %s = $2)
				OR (%s = $1 AND %s = $2)
			  )
		)
	`,
		normalizeSQLExpr("extracted_metadata->>'title'"),
		normalizeSQLExpr("extracted_metadata->>'artist'"),
		normalizeSQLExpr("final_metadata->>'title'"),
		normalizeSQLExpr("final_metadata->>'artist'"),
	)
	if err := s.db.GetContext(ctx, &draftExists, draftQuery, normTitle, normArtist); err != nil {
		return false, fmt.Errorf("check duplicate draft by title/artist: %w", err)
	}
	if draftExists {
		return true, nil
	}

	// 3. Check existing non-deleted catalog tracks by normalized (title, artist).
	var trackExists bool
	trackQuery := fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM tracks t
			WHERE t.deleted_at IS NULL
			  AND %s = $1
			  AND (
				EXISTS (
					SELECT 1 FROM artists a
					WHERE a.id = t.artist_id AND %s = $2
				)
				OR EXISTS (
					SELECT 1 FROM track_artists ta
					JOIN artists a ON a.id = ta.artist_id
					WHERE ta.track_id = t.id AND %s = $2
				)
			  )
		)
	`,
		normalizeSQLExpr("t.title"),
		normalizeSQLExpr("a.name"),
		normalizeSQLExpr("a.name"),
	)
	if err := s.db.GetContext(ctx, &trackExists, trackQuery, normTitle, normArtist); err != nil {
		return false, fmt.Errorf("check duplicate track by title/artist: %w", err)
	}
	return trackExists, nil
}

func (s *SQLSpotifyDraftStore) CreateReviewDraft(ctx context.Context, userID string, track search.SpotifyTrackMetadata) (string, error) {
	if s.db == nil {
		return "", fmt.Errorf("database not configured")
	}

	draftID := "draft_" + uuid.New().String()
	originalFilename := track.Title + ".spotify"
	if track.Artist != "" {
		originalFilename = track.Artist + " - " + track.Title + ".spotify"
	}

	extracted := spotifyDraftExtractedMetadata{
		Source:          SpotifyMetadataSource,
		Title:           track.Title,
		Artist:          track.Artist,
		Artists:         track.Artists,
		Album:           track.Album,
		Duration:        float64(track.DurationSeconds),
		DurationSeconds: track.DurationSeconds,
		Format:          SpotifyMetadataSource,
		HasCoverArt:     track.CoverURL != "",
		CoverURL:        track.CoverURL,
		CoverURLCamel:   track.CoverURL,
		ISRC:            track.ISRC,
		SpotifyID:       track.SpotifyID,
		SpotifyURL:      track.SpotifyURL,
	}
	finalMeta := spotifyDraftFinalMetadata{
		Source:          SpotifyMetadataSource,
		Title:           track.Title,
		Artist:          track.Artist,
		Album:           track.Album,
		DurationSeconds: track.DurationSeconds,
		CoverURL:        track.CoverURL,
		ISRC:            track.ISRC,
		SpotifyID:       track.SpotifyID,
		SpotifyURL:      track.SpotifyURL,
	}

	extractedJSON, err := json.Marshal(extracted)
	if err != nil {
		return "", fmt.Errorf("marshal extracted metadata: %w", err)
	}
	finalJSON, err := json.Marshal(finalMeta)
	if err != nil {
		return "", fmt.Errorf("marshal final metadata: %w", err)
	}

	var durationPtr *float64
	if track.DurationSeconds > 0 {
		d := float64(track.DurationSeconds)
		durationPtr = &d
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO ingestion_drafts (
			id, uploaded_by, original_filename, file_path, file_size,
			duration_seconds, format, status, extracted_metadata, final_metadata
		)
		VALUES ($1, $2, $3, '', 0, $4, $5, 'review', $6::jsonb, $7::jsonb)
	`,
		draftID,
		userID,
		originalFilename,
		durationPtr,
		SpotifyMetadataSource,
		string(extractedJSON),
		string(finalJSON),
	)
	if err != nil {
		return "", fmt.Errorf("insert ingestion draft: %w", err)
	}

	if track.CoverURL != "" {
		assetID := "asset_" + uuid.New().String()
		_, _ = s.db.ExecContext(ctx, `
			INSERT INTO ingestion_draft_assets (id, draft_id, asset_type, url, source)
			VALUES ($1, $2, 'cover', $3, 'fetched')
			ON CONFLICT DO NOTHING
		`, assetID, draftID, track.CoverURL)
	}

	return draftID, nil
}
