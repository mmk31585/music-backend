package catalog

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/modules/catalog/album"
	artistpkg "github.com/mmk31585/music-backend/internal/modules/catalog/artist"
	"github.com/mmk31585/music-backend/internal/modules/catalog/track"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	lyricsMod "github.com/mmk31585/music-backend/internal/modules/lyrics"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// EnrichHandler handles enrichment requests for published catalog items.
type EnrichHandler struct {
	enricher       *enrichment.Enricher
	trackSvc       *track.Service
	artistSvc      *artistpkg.Service
	albumSvc       *album.Service
	lyricsService  *lyricsMod.Service
	deezerClient   enrichment.DeezerClient
	coverArtClient enrichment.CoverArtClient
	lastFMClient   enrichment.LastFMClient
	spotifyClient  enrichment.SpotifyClient
	logger         *zap.Logger
	rdb            *redis.Client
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

	// Run enrichment
	scope := enrichment.ParseScope(scopeStr)
	result, err := h.enricher.Enrich(c.Request.Context(), tr.Title, artistName, "", tr.DurationSeconds, scope)
	if err != nil {
		h.logger.Error("enrichment failed", zap.String("track_id", trackID), zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "enrichment failed: " + err.Error()})
		return
	}

	enriched := map[string]interface{}{
		"track_id":    trackID,
		"title":       tr.Title,
		"suggestions": result.Suggestions,
	}

	// Apply enrichment based on scope
	lang := strings.TrimSpace(c.Query("lang"))
	if lang == "" {
		lang = strings.TrimSpace(c.Query("language"))
	}
	if lang == "" {
		lang = detectLyricsLanguage(tr.Title, artistName)
	}
	if enrichment.ScopeContains(scope, enrichment.SourceLRCLib) {
		h.applyLyrics(c.Request.Context(), trackID, result, lang)
	}

	// Fill missing cover_url and genres when found in enrichment results.
	var updateReq track.UpdateRequest
	needsUpdate := false

	if (tr.CoverURL == nil || strings.TrimSpace(*tr.CoverURL) == "") &&
		(enrichment.ScopeContains(scope, enrichment.SourceSpotify) ||
			enrichment.ScopeContains(scope, enrichment.SourceLastFM) ||
			enrichment.ScopeContains(scope, enrichment.SourceMusicBrainz)) {
		coverURL := pickSuggestionString(result.Suggestions, "album_cover_url", "album_cover_url_lastfm")
		if coverURL != "" {
			coverURLPtr := &coverURL
			updateReq.CoverURL = &coverURLPtr
			enriched["cover_url"] = coverURL
			needsUpdate = true
		}
	}

	if len(tr.Genres) == 0 &&
		(enrichment.ScopeContains(scope, enrichment.SourceMusicBrainz) ||
			enrichment.ScopeContains(scope, enrichment.SourceLastFM)) {
		genreNames := collectSuggestionStrings(result.Suggestions, "genre", 5)
		if len(genreNames) > 0 {
			if genreIDs, gErr := h.trackSvc.FindOrCreateGenreIDsByNames(c.Request.Context(), genreNames); gErr != nil {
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

	if needsUpdate {
		if _, err := h.trackSvc.Update(c.Request.Context(), trackID, updateReq); err != nil {
			h.logger.Warn("failed to save enriched track metadata",
				zap.String("track_id", trackID),
				zap.Error(err),
			)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    enriched,
	})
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
	// Redis-based distributed lock: only one instance (API or worker) runs enrich-all at a time.
	if h.rdb == nil {
		h.logger.Warn("redis unavailable, skipping enrich-all")
		return
	}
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

	// Renew the lock periodically during the long-running enrich-all so it
	// doesn't expire mid-run, and delete only our own lock on release.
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

		// Skip if already enriched (lyrics exist)
		_, lyricErr := h.lyricsService.GetLyricsByTrackAndLanguage(ctx, tr.ID.String(), lang)
		if lyricErr == nil {
			skipCount++
			h.logger.Debug("track already enriched, skipping",
				zap.String("track_id", tr.ID.String()),
				zap.String("title", tr.Title),
			)
			time.Sleep(1 * time.Second) // rate limit
			continue
		}

		trCtx, cancel := context.WithTimeout(ctx, 30*time.Second)

		result, err := h.enricher.Enrich(trCtx, tr.Title, artistName, "", tr.DurationSeconds)
		if err != nil {
			cancel()
			failCount++
			h.logger.Warn("enrichment failed for track",
				zap.String("track_id", tr.ID.String()),
				zap.String("title", tr.Title),
				zap.Error(err),
			)
			time.Sleep(1 * time.Second) // rate limit
			continue
		}

		// Track how many sources actually returned data.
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

		h.applyLyrics(trCtx, tr.ID.String(), result, lang)
		cancel()
		h.logger.Info("enriched track",
			zap.String("track_id", tr.ID.String()),
			zap.String("title", tr.Title),
			zap.Int("suggestions", len(result.Suggestions)),
		)

		time.Sleep(1 * time.Second) // rate limit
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

	// Build update request — only set ImageURL when we have a new image
	// to avoid overwriting an existing image with empty string
	updateReq := artistpkg.UpdateRequest{
		IsVerified:       &artist.IsVerified,
		MonthlyListeners: &artist.MonthlyListeners,
	}
	if imageURL != "" {
		updateReq.ImageURL = &imageURL
	}

	// Apply bio from Last.fm
	if lastfmResp.bio != nil {
		updateReq.Bio = lastfmResp.bio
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
