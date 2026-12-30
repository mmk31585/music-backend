package player

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/redis/go-redis/v9"

	"github.com/mmk31585/music-backend/internal/platform/events"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"go.uber.org/zap"
)

const (
	playbackMetaCacheTTL      = 10 * time.Minute
	playbackMetaCacheMaxItems = 256
	playbackMetaRedisPrefix   = "player:track:"
)

type cachedPlaybackEntry struct {
	track     PlaybackTrack
	expiresAt time.Time
}

var (
	ErrInvalidTrackID  = apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid track id", nil)
	ErrAudioNotFound   = apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "track audio not found", nil)
	ErrInvalidMediaURL = apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid media url", nil)
	ErrPrivateTrack    = apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "track is private", nil)
	ErrInvalidRange    = apperrors.New(http.StatusRequestedRangeNotSatisfiable, apperrors.CodeBadRequest, "invalid range header", nil)
)

type Service struct {
	repo       *Repository
	storage    platformstorage.Storage
	publisher  events.Publisher
	logger     *zap.Logger
	streamMode string
	rdb        *redis.Client
	metaMu     sync.RWMutex
	metaCache  map[string]cachedPlaybackEntry
}

// SetRedis attaches an optional Redis client for caching public playback track
// metadata across serverless instances (reduces DB round-trips on play startup).
func (s *Service) SetRedis(rdb *redis.Client) {
	s.rdb = rdb
}

func (s *Service) getCachedPublicTrack(ctx context.Context, id string) (*PlaybackTrack, bool) {
	now := time.Now()
	s.metaMu.RLock()
	entry, ok := s.metaCache[id]
	s.metaMu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		t := entry.track
		return &t, true
	}

	if s.rdb == nil {
		return nil, false
	}
	rctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	raw, err := s.rdb.Get(rctx, playbackMetaRedisPrefix+id).Result()
	if err != nil || raw == "" {
		return nil, false
	}
	var cached PlaybackTrack
	if err := json.Unmarshal([]byte(raw), &cached); err != nil || !cached.IsPublic {
		return nil, false
	}
	s.setLocalCachedTrack(id, cached)
	return &cached, true
}

func (s *Service) setCachedPublicTrack(ctx context.Context, track *PlaybackTrack) {
	if track == nil || !track.IsPublic || strings.TrimSpace(track.AudioURL) == "" {
		return
	}
	s.setLocalCachedTrack(track.ID, *track)
	if s.rdb == nil {
		return
	}
	payload, err := json.Marshal(track)
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	_ = s.rdb.Set(rctx, playbackMetaRedisPrefix+track.ID, payload, playbackMetaCacheTTL).Err()
}

func (s *Service) setLocalCachedTrack(id string, track PlaybackTrack) {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	if s.metaCache == nil {
		s.metaCache = make(map[string]cachedPlaybackEntry, 32)
	}
	if len(s.metaCache) >= playbackMetaCacheMaxItems {
		now := time.Now()
		for k, v := range s.metaCache {
			if !now.Before(v.expiresAt) || len(s.metaCache) >= playbackMetaCacheMaxItems {
				delete(s.metaCache, k)
			}
			if len(s.metaCache) < playbackMetaCacheMaxItems {
				break
			}
		}
	}
	s.metaCache[id] = cachedPlaybackEntry{
		track:     track,
		expiresAt: time.Now().Add(playbackMetaCacheTTL),
	}
}

func NewService(
	repo *Repository,
	storage platformstorage.Storage,
	publisher events.Publisher,
	logger *zap.Logger,
	streamMode string,
) *Service {
	return &Service{
		repo:       repo,
		storage:    storage,
		publisher:  publisher,
		logger:     logger,
		streamMode: streamMode,
	}
}

// Storage returns the underlying storage provider.
func (s *Service) Storage() platformstorage.Storage {
	return s.storage
}

// StreamMode returns the configured stream delivery mode: "redirect" or "proxy".
func (s *Service) StreamMode() string {
	return s.streamMode
}

// PresignStreamTrack resolves the storage key and returns a presigned URL
// without issuing an S3 HeadObject round-trip. Presigning is a local HMAC
// operation once credentials are cached, keeping playback endpoints fast.
func (s *Service) PresignStreamTrack(ctx context.Context, audioURL string) (string, error) {
	key, err := s.ResolveAudioStorageKey(audioURL)
	if err != nil {
		return "", err
	}

	resolvedURL, err := s.storage.GetURL(ctx, key)
	if err != nil || resolvedURL == "" {
		return "", ErrAudioNotFound
	}

	return resolvedURL, nil
}

// RedirectStreamTrack resolves the storage key, verifies the object exists, and
// returns a presigned URL for direct client-to-storage access. Used when an
// explicit existence check is required.
func (s *Service) RedirectStreamTrack(ctx context.Context, audioURL string) (string, error) {
	key, err := s.ResolveAudioStorageKey(audioURL)
	if err != nil {
		return "", err
	}

	_, err = s.storage.Stat(ctx, key)
	if err != nil {
		if errors.Is(err, platformstorage.ErrNotFound) {
			return "", ErrAudioNotFound
		}
		return "", ErrAudioNotFound
	}

	url, err := s.storage.GetURL(ctx, key)
	if err != nil {
		return "", ErrAudioNotFound
	}

	return url, nil
}

func (s *Service) GetPlaybackTrack(ctx context.Context, id string, userID string) (*PlaybackTrack, error) {
	return s.getPlaybackTrack(ctx, id, userID, false)
}

func (s *Service) GetAdminPlaybackTrack(ctx context.Context, id string) (*PlaybackTrack, error) {
	// Admin can access all tracks, including private ones.
	return s.getPlaybackTrack(ctx, id, "", true)
}

func (s *Service) getPlaybackTrack(ctx context.Context, id string, userID string, isAdmin bool) (*PlaybackTrack, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrInvalidTrackID
	}

	if !isAdmin {
		if cached, ok := s.getCachedPublicTrack(ctx, id); ok {
			return cached, nil
		}
	}

	track, err := s.repo.GetTrackForPlayback(ctx, id)
	if err != nil {
		s.logger.Warn("error getting playback track", zap.Error(err))
		return nil, err
	}

	if strings.TrimSpace(track.AudioURL) == "" {
		s.logger.Warn("error getting playback track: audio url is empty")
		return nil, ErrAudioNotFound
	}

	if track.IsPublic {
		s.setCachedPublicTrack(ctx, track)
	}

	// If track is private, check user access (admins bypass this check)
	if !track.IsPublic && !isAdmin {
		if userID == "" {
			s.logger.Warn("error getting playback track: playback is not public and no user")
			return nil, ErrPrivateTrack
		}
		// Check if user has access to this private track
		hasAccess, err := s.repo.UserHasTrackAccess(ctx, userID, id)
		if err != nil {
			s.logger.Warn("error checking track access", zap.Error(err))
			return nil, err
		}
		if !hasAccess {
			s.logger.Warn("error getting playback track: user does not have access to private track")
			return nil, ErrPrivateTrack
		}
	}

	return track, nil
}

func (s *Service) BuildPlaybackResponse(ctx context.Context, track *PlaybackTrack) PlaybackTrackResponse {
	streamURL := strings.TrimSpace(track.AudioURL)
	if streamURL == "" {
		streamURL = "/api/v1/public/media/audio/" + track.ID
	} else if s.streamMode == "redirect" {
		// Presign locally without an S3 HeadObject round-trip so playback
		// metadata endpoints return immediately.
		if url, err := s.PresignStreamTrack(ctx, track.AudioURL); err == nil {
			streamURL = url
		} else {
			if s.logger != nil {
				s.logger.Warn("redirect stream resolution failed, falling back to stream endpoint",
					zap.String("track_id", track.ID),
					zap.String("audio_url", track.AudioURL),
					zap.Error(err),
				)
			}
			streamURL = "/api/v1/player/tracks/" + track.ID + "/stream"
		}
	} else if !strings.HasPrefix(streamURL, "/api/v1/") {
		streamURL = "/api/v1/player/tracks/" + track.ID + "/stream"
	}

	coverURL := platformstorage.ResolveCoverURLPtr(ctx, s.storage, track.CoverKey, track.CoverURL)

	return PlaybackTrackResponse{
		ID:              track.ID,
		Title:           track.Title,
		ArtistID:        track.ArtistID,
		ArtistName:      track.ArtistName,
		AlbumID:         track.AlbumID,
		AlbumTitle:      track.AlbumTitle,
		CoverURL:        coverURL,
		DurationSeconds: track.DurationSeconds,

		StreamURL: streamURL,
	}
}

func (s *Service) BuildAdminPlaybackResponse(ctx context.Context, track *PlaybackTrack) PlaybackTrackResponse {
	streamURL := "/api/v1/admin/player/tracks/" + track.ID + "/stream"

	coverURL := platformstorage.ResolveCoverURLPtr(ctx, s.storage, track.CoverKey, track.CoverURL)

	return PlaybackTrackResponse{
		ID:              track.ID,
		Title:           track.Title,
		ArtistID:        track.ArtistID,
		ArtistName:      track.ArtistName,
		AlbumID:         track.AlbumID,
		AlbumTitle:      track.AlbumTitle,
		CoverURL:        coverURL,
		DurationSeconds: track.DurationSeconds,

		StreamURL: streamURL,
	}
}

// ResolveAudioStorageKey converts stored audio_url into your storage key.
//
// Examples:
//
//	http://localhost:8080/uploads/track-audio/file.mp3
//	-> track-audio/file.mp3
//
//	/uploads/track-audio/file.mp3
//	-> track-audio/file.mp3
//
//	track-audio/file.mp3
//	-> track-audio/file.mp3
func (s *Service) ResolveAudioStorageKey(audioURL string) (string, error) {
	audioURL = strings.TrimSpace(audioURL)
	if audioURL == "" {
		return "", ErrAudioNotFound
	}

	isURL := false
	parsedURL, err := url.Parse(audioURL)
	if err == nil && parsedURL.Scheme != "" {
		audioURL = parsedURL.Path
		isURL = true
	}

	audioURL = strings.ReplaceAll(audioURL, "\\", "/")
	audioURL = strings.TrimSpace(audioURL)
	audioURL = strings.TrimPrefix(audioURL, "/")

	// Match known storage key prefixes (stripping any leading path-style bucket or wrapper prefix).
	if !strings.Contains("/"+audioURL+"/", "/../") {
		keyPrefixes := []string{
			"catalog-audio/",
			"catalog-covers/",
			"catalog-external-images/",
			"ingestion-audio/",
			"track-covers/",
			"track-audio/",
			"album-covers/",
			"artist-images/",
		}
		wrapperPrefixes := []string{
			"uploads/",
			"media/",
		}

		matched := false
		withSlash := "/" + audioURL
		for _, p := range keyPrefixes {
			if strings.HasPrefix(audioURL, p) {
				matched = true
				break
			}
			if idx := strings.Index(withSlash, "/"+p); idx >= 0 {
				audioURL = withSlash[idx+1:]
				matched = true
				break
			}
		}
		if !matched {
			for _, p := range wrapperPrefixes {
				if idx := strings.Index(withSlash, "/"+p); idx >= 0 {
					audioURL = withSlash[idx+len("/"+p):]
					matched = true
					break
				}
			}
		}
		if !matched && isURL {
			if _, rest, ok := strings.Cut(audioURL, "/"); ok && rest != "" {
				audioURL = rest
			}
		}
	}

	if audioURL == "" {
		return "", ErrInvalidMediaURL
	}

	cleanKey := filepath.Clean(audioURL)
	cleanKey = strings.ReplaceAll(cleanKey, "\\", "/")

	if cleanKey == "." ||
		strings.HasPrefix(cleanKey, "../") ||
		strings.Contains(cleanKey, "/../") ||
		strings.HasPrefix(cleanKey, "/") {
		return "", ErrInvalidMediaURL
	}

	return cleanKey, nil
}

func (s *Service) ResolveAudioURL(ctx context.Context, audioURL string) (string, error) {
	s.logger.Debug("ResolveAudioURL input", zap.String("audioURL", audioURL))

	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	key, err := s.ResolveAudioStorageKey(audioURL)
	if err != nil {
		s.logger.Warn("ResolveAudioStorageKey error", zap.Error(err))
		return "", err
	}

	s.logger.Debug("resolved storage key", zap.String("key", key))

	exists, err := s.storage.Exists(ctx, key)
	if err != nil {
		s.logger.Warn("storage.Exists error", zap.Error(err))
		return "", ErrAudioNotFound
	}

	s.logger.Debug("storage.Exists result", zap.Bool("exists", exists))

	if !exists {
		return "", ErrAudioNotFound
	}

	resolvedURL, err := s.storage.GetURL(ctx, key)
	if err != nil {
		s.logger.Warn("storage.GetURL error", zap.Error(err))
		return "", ErrAudioNotFound
	}

	s.logger.Debug("storage.GetURL result", zap.String("resolvedURL", resolvedURL))

	return resolvedURL, nil
}

// GetCoverContent streams cover image from storage without loading entire file into RAM.
// Returns an io.ReadCloser that the caller must close.
func (s *Service) GetCoverContent(ctx context.Context, coverURL string) (io.ReadCloser, string, error) {
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}

	if strings.TrimSpace(coverURL) == "" {
		return nil, "", ErrAudioNotFound
	}

	key, err := s.ResolveAudioStorageKey(coverURL)
	if err != nil {
		s.logger.Warn("ResolveCoverStorageKey error", zap.Error(err))
		return nil, "", ErrAudioNotFound
	}

	s.logger.Debug("resolved cover storage key", zap.String("key", key))

	exists, err := s.storage.Exists(ctx, key)
	if err != nil {
		s.logger.Warn("storage.Exists error for cover", zap.Error(err))
		return nil, "", ErrAudioNotFound
	}
	if !exists {
		return nil, "", ErrAudioNotFound
	}

	result, err := s.storage.GetObject(ctx, key)
	if err != nil {
		s.logger.Warn("storage.GetObject error for cover", zap.Error(err))
		return nil, "", ErrAudioNotFound
	}

	ext := filepath.Ext(key)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "image/jpeg"
	}

	return result, contentType, nil
}

// GetAudioContent streams audio from S3 without loading entire file into RAM.
// Returns an io.ReadCloser that the caller must close.
func (s *Service) GetAudioContent(ctx context.Context, audioURL string) (io.ReadCloser, string, error) {
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}

	key, err := s.ResolveAudioStorageKey(audioURL)
	if err != nil {
		return nil, "", err
	}

	exists, err := s.storage.Exists(ctx, key)
	if err != nil {
		return nil, "", ErrAudioNotFound
	}
	if !exists {
		return nil, "", ErrAudioNotFound
	}

	// Get the object from S3 as a stream
	result, err := s.storage.GetObject(ctx, key)
	if err != nil {
		s.logger.Warn("storage.GetObject error", zap.Error(err))
		return nil, "", ErrAudioNotFound
	}

	ext := filepath.Ext(key)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "audio/mpeg"
	}

	return result, contentType, nil
}

func (s *Service) TrackPlayed(
	ctx context.Context,
	userID string,
	track *PlaybackTrack,
	duration int,
	completed bool,
	source string,
) {
	if track == nil {
		return
	}

	// Atomically increment play_count and record the play in listening_history.
	_ = s.repo.RecordPlay(ctx, track.ID, userID, duration, completed)

	if s.publisher == nil {
		return
	}

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return
	}

	trackUUID, err := uuid.Parse(strings.TrimSpace(track.ID))
	if err != nil {
		return
	}

	var artistUUID uuid.UUID
	if strings.TrimSpace(track.ArtistID) != "" {
		artistUUID, _ = uuid.Parse(track.ArtistID)
	}

	var albumUUID uuid.UUID
	if strings.TrimSpace(track.AlbumID) != "" {
		albumUUID, _ = uuid.Parse(track.AlbumID)
	}

	_ = s.publisher.Publish(ctx, events.TrackPlayedEvent{
		BaseEvent: events.NewBaseEvent(),
		UserID:    parsedUserID,
		TrackID:   trackUUID,
		ArtistID:  artistUUID,
		AlbumID:   albumUUID,
		Duration:  duration,
		Completed: completed,
		Source:    source,
	})
}
