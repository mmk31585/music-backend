package catalog

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/modules/catalog/album"
	artistpkg "github.com/mmk31585/music-backend/internal/modules/catalog/artist"
	"github.com/mmk31585/music-backend/internal/modules/catalog/track"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	lyricsMod "github.com/mmk31585/music-backend/internal/modules/lyrics"
	"github.com/mmk31585/music-backend/internal/pkg/audioinfo"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// EnrichHandler handles enrichment requests for published catalog items.
type EnrichHandler struct {
	enricher           *enrichment.Enricher
	trackSvc           *track.Service
	artistSvc          *artistpkg.Service
	albumSvc           *album.Service
	lyricsService      *lyricsMod.Service
	deezerClient       enrichment.DeezerClient
	coverArtClient     enrichment.CoverArtClient
	lastFMClient       enrichment.LastFMClient
	spotifyClient      enrichment.SpotifyClient
	logger             *zap.Logger
	rdb                *redis.Client
	storage            platformstorage.Storage
	trackBatchRunning  atomic.Bool
	artistBatchRunning atomic.Bool
	albumBatchRunning  atomic.Bool
}

// SetStorage attaches the storage provider so enrichment can extract missing audio durations directly.
func (h *EnrichHandler) SetStorage(s platformstorage.Storage) {
	h.storage = s
}

func NewEnrichHandler(
	enricher *enrichment.Enricher,
	trackSvc *track.Service,
	artistSvc *artistpkg.Service,
	albumSvc *album.Service,
	lyricsService *lyricsMod.Service,
	deezerClient enrichment.DeezerClient,
	coverArtClient enrichment.CoverArtClient,
	lastFMClient enrichment.LastFMClient,
	spotifyClient enrichment.SpotifyClient,
	logger *zap.Logger,
	rdb *redis.Client,
) *EnrichHandler {
	return &EnrichHandler{
		enricher:       enricher,
		trackSvc:       trackSvc,
		artistSvc:      artistSvc,
		albumSvc:       albumSvc,
		lyricsService:  lyricsService,
		deezerClient:   deezerClient,
		coverArtClient: coverArtClient,
		lastFMClient:   lastFMClient,
		spotifyClient:  spotifyClient,
		logger:         logger,
		rdb:            rdb,
	}
}

// EnrichTrack runs full enrichment for a single catalog track.
// Scope query param: "all" (default), "lyrics", "cover", "artist"
func (h *EnrichHandler) EnrichTrack(c *gin.Context) {
	trackID := c.Param("trackId")
	if trackID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "track id is required"})
		return
	}

	scopeStr := c.DefaultQuery("scope", "all")

	tr, err := h.trackSvc.GetByID(c.Request.Context(), trackID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "track not found"})
		return
	}

	// Get primary artist name
	artistName := h.getArtistName(c.Request.Context(), tr)

	forceCover := scopeStr == "cover" || c.Query("force") == "true"

	// Run enrichment
	scope := enrichment.ParseScope(scopeStr)
	result, err := h.enricher.Enrich(c.Request.Context(), tr.Title, artistName, "", tr.DurationSeconds, scope)
	if err != nil {
		h.logger.Error("enrichment failed", zap.String("track_id", trackID), zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "enrichment failed: " + err.Error()})
		return
	}

	lang := strings.TrimSpace(c.Query("lang"))
	if lang == "" {
		lang = strings.TrimSpace(c.Query("language"))
	}
	if lang == "" {
		lang = detectLyricsLanguage(tr.Title, artistName)
	}

	enriched := h.applyTrackEnrichment(c.Request.Context(), tr, result, scope, lang, forceCover)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    enriched,
	})
}

func (h *EnrichHandler) applyTrackEnrichment(
	ctx context.Context,
	tr *track.Track,
	result *enrichment.EnrichmentResult,
	scope enrichment.EnrichScope,
	lang string,
	forceCover bool,
) map[string]interface{} {
	trackID := tr.ID.String()
	enriched := map[string]interface{}{
		"track_id":    trackID,
		"title":       tr.Title,
		"suggestions": result.Suggestions,
	}

	if enrichment.ScopeContains(scope, enrichment.SourceLRCLib) && h.lyricsService != nil {
		h.applyLyrics(ctx, trackID, result, lang)
	}

	var updateReq track.UpdateRequest
	needsUpdate := false

	coverMissing := tr.CoverURL == nil || strings.TrimSpace(*tr.CoverURL) == ""
	if (coverMissing || forceCover) &&
		(enrichment.ScopeContains(scope, enrichment.SourceSpotify) ||
			enrichment.ScopeContains(scope, enrichment.SourceLastFM) ||
			enrichment.ScopeContains(scope, enrichment.SourceMusicBrainz)) {
		coverURL := pickSuggestionString(
			result.Suggestions,
			"album_cover_url",
			"cover_url",
			"album_cover_url_lastfm",
			"deezer_cover_url",
		)
		if coverURL != "" && (coverMissing || (tr.CoverURL != nil && *tr.CoverURL != coverURL)) {
			coverURLPtr := &coverURL
			updateReq.CoverURL = &coverURLPtr
			enriched["cover_url"] = coverURL
			needsUpdate = true
		}
	}

	if len(tr.Genres) == 0 &&
		(enrichment.ScopeContains(scope, enrichment.SourceMusicBrainz) ||
			enrichment.ScopeContains(scope, enrichment.SourceLastFM) ||
			enrichment.ScopeContains(scope, enrichment.SourceSpotify)) {
		genreNames := collectSuggestionStrings(result.Suggestions, "genre", 5)
		if len(genreNames) > 0 {
			if genreIDs, gErr := h.trackSvc.FindOrCreateGenreIDsByNames(ctx, genreNames); gErr != nil {
				h.logger.Warn("failed to resolve enriched genres",
					zap.String("track_id", trackID),
					zap.Error(gErr),
				)
			} else if len(genreIDs) > 0 {
				updateReq.GenreIDs = genreIDs
				enriched["genres"] = genreNames
				needsUpdate = true
			}
		}
	}

	if tr.DurationSeconds <= 0 {
		var resolvedDur int
		if tr.AudioURL != nil {
			resolvedDur = h.extractTrackDuration(ctx, *tr.AudioURL)
		}
		if resolvedDur <= 0 {
			resolvedDur = pickDurationSuggestion(result)
		}
		if resolvedDur > 0 {
			updateReq.DurationSeconds = &resolvedDur
			enriched["duration_seconds"] = resolvedDur
			needsUpdate = true
		}
	}

	if needsUpdate {
		if _, err := h.trackSvc.Update(ctx, trackID, updateReq); err != nil {
			h.logger.Warn("failed to save enriched track metadata",
				zap.String("track_id", trackID),
				zap.Error(err),
			)
		} else {
			h.logger.Info("saved enriched track metadata",
				zap.String("track_id", trackID),
				zap.Any("cover_url", enriched["cover_url"]),
				zap.Any("genres", enriched["genres"]),
			)
		}
	}

	return enriched
}

// EnrichAllTracks starts background enrichment for ALL catalog tracks.
func (h *EnrichHandler) EnrichAllTracks(c *gin.Context) {
	// Detach from the request context: it is cancelled as soon as this handler
	// writes its 202 response, which would abort the background work on its
	// first query. WithoutCancel keeps the job running for its full duration.
	go h.EnrichAllBackground(context.WithoutCancel(c.Request.Context()))

	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": "enrichment started for all tracks in background",
	})
}

func (h *EnrichHandler) getArtistName(ctx context.Context, tr *track.Track) string {
	if tr.ArtistID != uuidNil {
		artist, err := h.artistSvc.GetByID(ctx, tr.ArtistID.String())
		if err == nil && artist != nil {
			return artist.Name
		}
	}
	// Try from Artists slice
	if len(tr.Artists) > 0 {
		for _, a := range tr.Artists {
			if a.Role == "primary" || a.Role == "" {
				artist, err := h.artistSvc.GetByID(ctx, a.ArtistID.String())
				if err == nil && artist != nil {
					return artist.Name
				}
			}
		}
		// Fallback to first artist
		artist, err := h.artistSvc.GetByID(ctx, tr.Artists[0].ArtistID.String())
		if err == nil && artist != nil {
			return artist.Name
		}
	}
	return ""
}

func detectLyricsLanguage(texts ...string) string {
	for _, s := range texts {
		for _, r := range s {
			if (r >= 0x0600 && r <= 0x06FF) ||
				(r >= 0xFB50 && r <= 0xFDFF) ||
				(r >= 0xFE70 && r <= 0xFEFF) {
				return "fa"
			}
		}
	}
	return "en"
}

func pickSuggestionString(suggestions []enrichment.EnrichedSuggestion, fields ...string) string {
	for _, field := range fields {
		for _, s := range suggestions {
			if s.Field != field {
				continue
			}
			if v, ok := s.Value.(string); ok {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func collectSuggestionStrings(suggestions []enrichment.EnrichedSuggestion, field string, limit int) []string {
	var out []string
	seen := make(map[string]bool)
	for _, s := range suggestions {
		if s.Field != field {
			continue
		}
		v, ok := s.Value.(string)
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		lower := strings.ToLower(v)
		if v == "" || seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, v)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (h *EnrichHandler) applyLyrics(ctx context.Context, trackID string, result *enrichment.EnrichmentResult, language ...string) {
	if result == nil || result.LRCLib == nil {
		return
	}
	lrc := result.LRCLib
	content := lrc.SyncedLyrics
	lrcType := "lrc"
	if content == "" {
		content = lrc.PlainLyrics
		lrcType = "plain"
	}
	if content == "" {
		return
	}

	lang := ""
	if len(language) > 0 {
		lang = strings.TrimSpace(language[0])
	}
	if lang == "" {
		lang = detectLyricsLanguage(lrc.TrackName, lrc.ArtistName, content)
	}

	// Remove existing lyrics for this language, then create new
	existing, lookupErr := h.lyricsService.GetLyricsByTrackAndLanguage(ctx, trackID, lang)
	if lookupErr == nil {
		_ = h.lyricsService.DeleteLyrics(ctx, existing.ID)
	}

	_, err := h.lyricsService.CreateLyrics(ctx, lyricsMod.CreateLyricsRequest{
		TrackID:  trackID,
		Language: lang,
		Type:     lrcType,
		Content:  content,
	})
	if err != nil {
		h.logger.Warn("failed to save enriched lyrics",
			zap.String("track_id", trackID),
			zap.Error(err),
		)
	}
}

func (h *EnrichHandler) EnrichAllBackground(ctx context.Context) {
	if h.rdb == nil {
		if !h.trackBatchRunning.CompareAndSwap(false, true) {
			h.logger.Info("enrich-all tracks already in progress (in-memory), skipping")
			return
		}
		defer h.trackBatchRunning.Store(false)
	} else {
		lockKey := "catalog:enrich-all:lock"
		lockTTL := 30 * time.Minute
		lockToken := uuid.NewString()

		acquired, err := h.rdb.SetNX(ctx, lockKey, lockToken, lockTTL).Result()
		if err != nil {
			h.logger.Warn("failed to acquire enrich-all lock", zap.Error(err))
			return
		}
		if !acquired {
			h.logger.Info("enrich-all already in progress, skipping")
			return
		}

		renewCtx, cancelRenew := context.WithCancel(ctx)
		defer cancelRenew()
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-renewCtx.Done():
					return
				case <-ticker.C:
					if _, err := h.rdb.Expire(ctx, lockKey, lockTTL).Result(); err != nil {
						h.logger.Warn("failed to renew enrich-all lock", zap.Error(err))
						return
					}
				}
			}
		}()
		defer h.rdb.Eval(ctx, `if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("del", KEYS[1]) else return 0 end`, []string{lockKey}, lockToken)
	}

	tracks, err := h.trackSvc.List(ctx, 10000, 0, false)
	if err != nil {
		h.logger.Error("failed to list tracks for enrich-all", zap.Error(err))
		return
	}

	h.logger.Info("starting enrich-all", zap.Int("count", len(tracks)))

	var (
		successCount int
		failCount    int
		skipCount    int
	)

	allScope := enrichment.ParseScope("all")

	for i, tr := range tracks {
		select {
		case <-ctx.Done():
			h.logger.Warn("enrich-all cancelled",
				zap.Int("processed", i),
				zap.Int("success", successCount),
				zap.Int("failed", failCount),
				zap.Int("skipped", skipCount),
			)
			return
		default:
		}

		artistName := h.getArtistName(ctx, &tr)
		lang := detectLyricsLanguage(tr.Title, artistName)

		hasCover := tr.CoverURL != nil && strings.TrimSpace(*tr.CoverURL) != ""
		hasGenres := len(tr.Genres) > 0
		hasDuration := tr.DurationSeconds > 0
		hasLyrics := false
		if h.lyricsService != nil {
			_, lyricErr := h.lyricsService.GetLyricsByTrackAndLanguage(ctx, tr.ID.String(), lang)
			hasLyrics = lyricErr == nil
		}

		if hasLyrics && hasCover && hasGenres && hasDuration {
			skipCount++
			continue
		}

		trCtx, cancel := context.WithTimeout(ctx, 30*time.Second)

		result, err := h.enricher.Enrich(trCtx, tr.Title, artistName, "", tr.DurationSeconds, allScope)
		if err != nil {
			cancel()
			failCount++
			h.logger.Warn("enrichment failed for track",
				zap.String("track_id", tr.ID.String()),
				zap.String("title", tr.Title),
				zap.Error(err),
			)
			time.Sleep(500 * time.Millisecond)
			continue
		}

		hasData := false
		for _, sr := range result.SourceResults {
			if sr.Status == enrichment.SourceStatusSuccess {
				hasData = true
				break
			}
		}
		if !hasData {
			skipCount++
		} else {
			successCount++
		}

		h.applyTrackEnrichment(trCtx, &tr, result, allScope, lang, false)
		cancel()
		h.logger.Info("enriched track",
			zap.String("track_id", tr.ID.String()),
			zap.String("title", tr.Title),
			zap.Int("suggestions", len(result.Suggestions)),
		)

		time.Sleep(500 * time.Millisecond)
	}

	h.logger.Info("enrich-all completed",
		zap.Int("total", len(tracks)),
		zap.Int("success", successCount),
		zap.Int("failed", failCount),
		zap.Int("skipped", skipCount),
	)
}

// EnrichArtist looks up artist info from external sources and updates the record.
func (h *EnrichHandler) EnrichArtist(c *gin.Context) {
	artistID := c.Param("artistID")
	if artistID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "artist id is required"})
		return
	}

	artist, err := h.artistSvc.GetByID(c.Request.Context(), artistID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "artist not found"})
		return
	}

	h.logger.Info("enriching artist",
		zap.String("artist_id", artistID),
		zap.String("name", artist.Name),
	)

	// Normalize name to strip invisible characters (soft hyphens, zero-width spaces)
	// that can break matching with external APIs
	artistName := enrichment.NormalizeName(artist.Name)

	// We enrich artist by looking up their info from multiple external sources.
	// Run lookups in parallel:
	// 1. Deezer search for artist image
	// 2. Last.fm artist.getInfo for bio, image, tags, similar artists
	// 3. Spotify search for artist image (high quality)

	type imgResult struct {
		url string
		err error
	}
	type lastFMResult struct {
		bio *string
		img *string
		err error
	}

	deezerCh := make(chan imgResult, 1)
	spotifyCh := make(chan imgResult, 1)
	lastfmCh := make(chan lastFMResult, 1)

	// 1. Deezer lookup for image (with 15s timeout)
	go func() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		imgURL, err := h.deezerClient.SearchArtistImage(ctx, artistName)
		deezerCh <- imgResult{url: imgURL, err: err}
	}()

	// 2. Spotify lookup for high-res artist image
	go func() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		imgURL, err := h.spotifyClient.SearchArtistImage(ctx, artistName)
		spotifyCh <- imgResult{url: imgURL, err: err}
	}()

	// 3. Last.fm artist.getInfo for bio and image
	go func() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		result, err := h.lastFMClient.SearchArtist(ctx, artistName)
		if err != nil || result == nil {
			lastfmCh <- lastFMResult{err: err}
			return
		}

		var bio *string
		var img *string
		if result.ArtistBio != "" {
			bio = &result.ArtistBio
		}
		if result.ArtistImageURL != "" {
			img = &result.ArtistImageURL
		}
		lastfmCh <- lastFMResult{bio: bio, img: img}
	}()

	// Wait for all three
	var deezerResp, spotifyResp imgResult
	var lastfmResp lastFMResult
	for i := 0; i < 3; i++ {
		select {
		case dr := <-deezerCh:
			deezerResp = dr
		case sr := <-spotifyCh:
			spotifyResp = sr
		case lr := <-lastfmCh:
			lastfmResp = lr
		case <-c.Request.Context().Done():
			c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "enrichment timed out"})
			return
		}
	}

	// Merge results: Spotify > Deezer > Last.fm > existing
	// Log what each source returned for debugging
	if spotifyResp.err != nil {
		h.logger.Warn("spotify enrichment failed",
			zap.String("artist", artistName),
			zap.Error(spotifyResp.err),
		)
	} else {
		h.logger.Info("spotify enrichment result",
			zap.String("artist", artistName),
			zap.String("image_url", spotifyResp.url),
		)
	}

	if deezerResp.err != nil {
		h.logger.Warn("deezer enrichment failed",
			zap.String("artist", artistName),
			zap.Error(deezerResp.err),
		)
	} else {
		h.logger.Info("deezer enrichment result",
			zap.String("artist", artistName),
			zap.String("image_url", deezerResp.url),
		)
	}

	if lastfmResp.err != nil {
		h.logger.Warn("lastfm enrichment failed",
			zap.String("artist", artistName),
			zap.Error(lastfmResp.err),
		)
	} else {
		h.logger.Info("lastfm enrichment result",
			zap.String("artist", artistName),
			zap.Any("image_url", lastfmResp.img),
			zap.Any("bio", lastfmResp.bio != nil),
		)
	}

	imageURL := spotifyResp.url
	if imageURL == "" {
		imageURL = deezerResp.url
	}
	if imageURL == "" && lastfmResp.img != nil {
		imageURL = *lastfmResp.img
	}

	h.logger.Info("final image selection",
		zap.String("artist", artistName),
		zap.String("selected_url", imageURL),
		zap.String("current_url", derefStr(artist.ImageURL)),
	)

	// Build update request — only set fields we actually enriched
	// to avoid overwriting existing metadata.
	updateReq := artistpkg.UpdateRequest{}
	if imageURL != "" {
		updateReq.ImageURL = &imageURL
	}

	// Apply bio from Last.fm
	if lastfmResp.bio != nil {
		updateReq.Bio = lastfmResp.bio
	}

	if updateReq.ImageURL == nil && updateReq.Bio == nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    artistpkg.ArtistToResponse(artist),
			"message": "no new artist data found",
		})
		return
	}

	updated, err := h.artistSvc.Update(c.Request.Context(), artistID, updateReq)
	if err != nil {
		h.logger.Error("failed to update artist after enrichment",
			zap.String("artist_id", artistID),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to save enriched data"})
		return
	}

	h.logger.Info("artist enriched successfully",
		zap.String("artist_id", artistID),
		zap.String("name", artist.Name),
		zap.String("new_image_url", derefStr(updated.ImageURL)),
	)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    artistpkg.ArtistToResponse(updated),
	})
}

// EnrichAlbum looks up album cover and info from external sources and updates the record.
func (h *EnrichHandler) EnrichAlbum(c *gin.Context) {
	albumID := c.Param("albumID")
	if albumID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "album id is required"})
		return
	}

	al, err := h.albumSvc.GetByID(c.Request.Context(), albumID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "album not found"})
		return
	}

	h.logger.Info("enriching album",
		zap.String("album_id", albumID),
		zap.String("title", al.Title),
	)

	// Get artist name for external lookups, normalize to strip invisible characters
	artistName := ""
	artists, listErr := h.albumSvc.ListArtists(c.Request.Context(), albumID)
	if listErr == nil && len(artists) > 0 {
		artistName = enrichment.NormalizeName(artists[0].Name)
	} else {
		if al.ArtistID != uuidNil {
			art, artErr := h.artistSvc.GetByID(c.Request.Context(), al.ArtistID.String())
			if artErr == nil && art != nil {
				artistName = enrichment.NormalizeName(art.Name)
			}
		}
	}
	albumTitle := enrichment.NormalizeName(al.Title)

	// Look for cover art from multiple sources in parallel
	type coverResult struct {
		url string
		err error
	}

	lastfmCh := make(chan coverResult, 1)
	mbCh := make(chan coverResult, 1)
	deezerCh := make(chan coverResult, 1)

	// 1. Deezer album search for cover (fast, free, no API key)
	go func() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		coverURL, err := h.deezerClient.SearchAlbumCover(ctx, albumTitle, artistName)
		deezerCh <- coverResult{url: coverURL, err: err}
	}()

	// 2. Last.fm album search for cover (via track enrichment)
	go func() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		result, err := h.enricher.Enrich(ctx, albumTitle, artistName, albumTitle, 0, enrichment.ParseScope("cover"))
		if err != nil || result == nil {
			lastfmCh <- coverResult{err: err}
			return
		}
		for _, s := range result.Suggestions {
			if s.Field == "album_cover_url" || s.Field == "album_cover_url_lastfm" {
				if v, ok := s.Value.(string); ok && v != "" {
					lastfmCh <- coverResult{url: v}
					return
				}
			}
		}
		lastfmCh <- coverResult{}
	}()

	// 3. MusicBrainz / Cover Art Archive (via CoverArtClient)
	go func() {
		coverURL, err := h.coverArtClient.SearchAlbumCover(c.Request.Context(), albumTitle, artistName)
		mbCh <- coverResult{url: coverURL, err: err}
	}()

	// Wait for all three
	var deezerRes, lfmRes, mbRes coverResult
	for i := 0; i < 3; i++ {
		select {
		case r := <-deezerCh:
			deezerRes = r
		case r := <-lastfmCh:
			lfmRes = r
		case r := <-mbCh:
			mbRes = r
		case <-c.Request.Context().Done():
			c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "enrichment timed out"})
			return
		}
	}

	// Pick best cover URL (Deezer > CAA > Last.fm > existing)
	coverURL := deezerRes.url
	if coverURL == "" {
		coverURL = mbRes.url
	}
	if coverURL == "" {
		coverURL = lfmRes.url
	}
	if coverURL == "" && al.CoverURL != nil {
		coverURL = *al.CoverURL
	}

	if coverURL == "" || (al.CoverURL != nil && *al.CoverURL == coverURL) {
		h.logger.Info("no new cover data for album",
			zap.String("album_id", albumID),
		)
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    album.AlbumToResponse(al),
			"message": "no new cover found",
		})
		return
	}

	// Update album
	updateReq := album.UpdateRequest{
		CoverURL: &coverURL,
	}

	updated, err := h.albumSvc.Update(c.Request.Context(), albumID, updateReq)
	if err != nil {
		h.logger.Error("failed to update album after enrichment",
			zap.String("album_id", albumID),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to save enriched data"})
		return
	}

	h.logger.Info("album enriched successfully",
		zap.String("album_id", albumID),
	)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    album.AlbumToResponse(updated),
	})
}

// uuidNil is a helper for zero UUID comparison
var uuidNil = [16]byte{}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

var (
	ErrEnrichInProgress = errors.New("enrichment already in progress")
)

// EnrichAllArtists starts background enrichment for all artists missing image or bio.
func (h *EnrichHandler) EnrichAllArtists(c *gin.Context) {
	if !h.artistBatchRunning.CompareAndSwap(false, true) {
		c.JSON(http.StatusAccepted, gin.H{
			"success": true,
			"message": "artist enrichment already running in background",
		})
		return
	}

	go func() {
		defer h.artistBatchRunning.Store(false)
		h.EnrichAllArtistsBackground(context.WithoutCancel(c.Request.Context()))
	}()

	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": "enrichment started for all artists in background",
	})
}

func (h *EnrichHandler) EnrichAllArtistsBackground(ctx context.Context) {
	artists, err := h.artistSvc.List(ctx, 5000, 0)
	if err != nil {
		h.logger.Error("failed to list artists for enrich-all", zap.Error(err))
		return
	}
	h.logger.Info("starting enrich-all artists", zap.Int("count", len(artists)))
	for _, a := range artists {
		if ctx.Err() != nil {
			return
		}
		hasImg := a.ImageURL != nil && strings.TrimSpace(*a.ImageURL) != ""
		hasBio := a.Bio != nil && strings.TrimSpace(*a.Bio) != ""
		if hasImg && hasBio {
			continue
		}
		artCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_ = h.enrichSingleArtist(artCtx, &a)
		cancel()
		time.Sleep(400 * time.Millisecond)
	}
	h.logger.Info("enrich-all artists completed", zap.Int("total", len(artists)))
}

func (h *EnrichHandler) enrichSingleArtist(ctx context.Context, artist *artistpkg.Artist) *artistpkg.Artist {
	artistName := enrichment.NormalizeName(artist.Name)
	var imageURL string
	var bioPtr *string

	if h.spotifyClient != nil {
		if u, err := h.spotifyClient.SearchArtistImage(ctx, artistName); err == nil && u != "" {
			imageURL = u
		}
	}
	if imageURL == "" && h.deezerClient != nil {
		if u, err := h.deezerClient.SearchArtistImage(ctx, artistName); err == nil && u != "" {
			imageURL = u
		}
	}
	if h.lastFMClient != nil {
		if res, err := h.lastFMClient.SearchArtist(ctx, artistName); err == nil && res != nil {
			if imageURL == "" && res.ArtistImageURL != "" {
				imageURL = res.ArtistImageURL
			}
			if res.ArtistBio != "" {
				bioPtr = &res.ArtistBio
			}
		}
	}

	updateReq := artistpkg.UpdateRequest{
		IsVerified:       &artist.IsVerified,
		MonthlyListeners: &artist.MonthlyListeners,
	}
	changed := false
	if imageURL != "" && (artist.ImageURL == nil || strings.TrimSpace(*artist.ImageURL) == "") {
		updateReq.ImageURL = &imageURL
		changed = true
	}
	if bioPtr != nil && (artist.Bio == nil || strings.TrimSpace(*artist.Bio) == "") {
		updateReq.Bio = bioPtr
		changed = true
	}
	if !changed {
		return artist
	}
	updated, err := h.artistSvc.Update(ctx, artist.ID.String(), updateReq)
	if err != nil {
		h.logger.Warn("failed to update artist in batch enrich", zap.String("artist_id", artist.ID.String()), zap.Error(err))
		return artist
	}
	return updated
}

// EnrichAllAlbums starts background enrichment for all albums missing cover_url.
func (h *EnrichHandler) EnrichAllAlbums(c *gin.Context) {
	if !h.albumBatchRunning.CompareAndSwap(false, true) {
		c.JSON(http.StatusAccepted, gin.H{
			"success": true,
			"message": "album enrichment already running in background",
		})
		return
	}

	go func() {
		defer h.albumBatchRunning.Store(false)
		h.EnrichAllAlbumsBackground(context.WithoutCancel(c.Request.Context()))
	}()

	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": "enrichment started for all albums in background",
	})
}

func (h *EnrichHandler) EnrichAllAlbumsBackground(ctx context.Context) {
	albums, err := h.albumSvc.List(ctx, 5000, 0)
	if err != nil {
		h.logger.Error("failed to list albums for enrich-all", zap.Error(err))
		return
	}
	h.logger.Info("starting enrich-all albums", zap.Int("count", len(albums)))
	for _, al := range albums {
		if ctx.Err() != nil {
			return
		}
		if al.CoverURL != nil && strings.TrimSpace(*al.CoverURL) != "" {
			continue
		}
		alCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_ = h.enrichSingleAlbum(alCtx, &al)
		cancel()
		time.Sleep(400 * time.Millisecond)
	}
	h.logger.Info("enrich-all albums completed", zap.Int("total", len(albums)))
}

func (h *EnrichHandler) enrichSingleAlbum(ctx context.Context, al *album.Album) *album.Album {
	artistName := ""
	if artists, err := h.albumSvc.ListArtists(ctx, al.ID.String()); err == nil && len(artists) > 0 {
		artistName = enrichment.NormalizeName(artists[0].Name)
	} else if al.ArtistID != uuidNil {
		if art, err := h.artistSvc.GetByID(ctx, al.ArtistID.String()); err == nil && art != nil {
			artistName = enrichment.NormalizeName(art.Name)
		}
	}
	albumTitle := enrichment.NormalizeName(al.Title)
	var coverURL string
	if h.deezerClient != nil {
		if u, err := h.deezerClient.SearchAlbumCover(ctx, albumTitle, artistName); err == nil && u != "" {
			coverURL = u
		}
	}
	if coverURL == "" && h.coverArtClient != nil {
		if u, err := h.coverArtClient.SearchAlbumCover(ctx, albumTitle, artistName); err == nil && u != "" {
			coverURL = u
		}
	}
	if coverURL == "" {
		return al
	}
	updated, err := h.albumSvc.Update(ctx, al.ID.String(), album.UpdateRequest{CoverURL: &coverURL})
	if err != nil {
		h.logger.Warn("failed to update album in batch enrich", zap.String("album_id", al.ID.String()), zap.Error(err))
		return al
	}
	return updated
}

func (h *EnrichHandler) extractTrackDuration(ctx context.Context, audioURL string) int {
	if h.storage == nil || strings.TrimSpace(audioURL) == "" {
		return 0
	}
	key := resolveCatalogStorageKey(audioURL)
	if key == "" {
		return 0
	}
	rc, err := h.storage.GetObject(ctx, key)
	if err != nil {
		return 0
	}
	defer func() { _ = rc.Close() }()

	if rs, ok := rc.(io.ReadSeeker); ok {
		if info, err := audioinfo.Extract(rs); err == nil && info != nil && info.Duration > 0 {
			return int(math.Round(info.Duration))
		}
		return 0
	}
	data, err := io.ReadAll(io.LimitReader(rc, 32*1024*1024))
	if err != nil || len(data) == 0 {
		return 0
	}
	if info, err := audioinfo.Extract(bytes.NewReader(data)); err == nil && info != nil && info.Duration > 0 {
		return int(math.Round(info.Duration))
	}
	return 0
}

func resolveCatalogStorageKey(audioURL string) string {
	raw := strings.TrimSpace(audioURL)
	if parsed, err := url.Parse(raw); err == nil && parsed.Scheme != "" {
		raw = parsed.Path
	}
	raw = strings.TrimPrefix(strings.ReplaceAll(raw, "\\", "/"), "/")
	if strings.Contains("/"+raw+"/", "/../") {
		return ""
	}
	for _, prefix := range []string{"catalog-audio/", "ingestion-audio/", "track-audio/", "seed-audio/"} {
		if idx := strings.Index(raw, prefix); idx != -1 {
			return raw[idx:]
		}
	}
	if strings.HasPrefix(raw, "uploads/") {
		return strings.TrimPrefix(raw, "uploads/")
	}
	return raw
}

func pickDurationSuggestion(result *enrichment.EnrichmentResult) int {
	if result == nil {
		return 0
	}
	for _, s := range result.Suggestions {
		if s.Field != "duration" {
			continue
		}
		switch v := s.Value.(type) {
		case int:
			if v > 0 {
				return v
			}
		case float64:
			if v > 0 {
				return int(math.Round(v))
			}
		}
	}
	if result.LRCLib != nil {
		if dur, err := result.LRCLib.Duration.Float64(); err == nil && dur > 0 {
			return int(math.Round(dur))
		}
	}
	return 0
}
