package ingestion

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/oklog/ulid/v2"
	"go.uber.org/zap"
)

const (
	MaxUploadSize    = 200 << 20
	StorageAudioDir  = "ingestion-audio"
	StorageCoverDir  = "track-covers"
	StorageEnrichDir = "enrichment-images"
)

type Service struct {
	storage  platformstorage.Storage
	repo     *Repository
	enricher *enrichment.Enricher
	trackSvc trackCatalogService
	logger   *zap.Logger
}

// trackCatalog.Service is defined in catalog/track package
type trackCatalogService interface {
	Delete(ctx context.Context, id string) error
}

func NewService(storage platformstorage.Storage, repo *Repository, enricher *enrichment.Enricher, trackSvc trackCatalogService, logger *zap.Logger) *Service {
	return &Service{
		storage:  storage,
		repo:     repo,
		enricher: enricher,
		trackSvc: trackSvc,
		logger:   logger,
	}
}

func (s *Service) EnrichDraft(ctx context.Context, draftID string, scope ...enrichment.EnrichScope) error {
	draft, err := s.repo.GetDraftByID(ctx, draftID)
	if err != nil {
		return err
	}
	if draft == nil {
		return ErrDraftNotFound
	}

	// Allow enrichment from any non-terminal state
	if draft.Status != DraftStatusPending && draft.Status != DraftStatusEnrichmentFailed && draft.Status != DraftStatusReview {
		return nil
	}

	// Always persist enriching status before spawning async enrichment so status polling works.
	if err := s.repo.UpdateDraftStatus(ctx, draftID, DraftStatusEnriching); err != nil {
		return err
	}

	tags := parseExtractedTags(draft.ExtractedMetadata)

	go s.enrichAsync(draftID, tags.Title, tags.Artist, tags.Album, int(tags.Duration), scope...)

	return nil
}

func (s *Service) enrichAsync(draftID, title, artist, album string, durationSeconds int, scope ...enrichment.EnrichScope) {
	ctx := context.Background()

	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("enrichment panicked", zap.String("draft_id", draftID), zap.Any("recover", r))
			_ = s.repo.UpdateDraftStatus(ctx, draftID, DraftStatusEnrichmentFailed)
		}
	}()

	result, err := s.enricher.Enrich(ctx, title, artist, album, durationSeconds, scope...)
	if err != nil {
		s.logger.Error("enrichment failed", zap.String("draft_id", draftID), zap.Error(err))
		_ = s.repo.UpdateDraftStatus(ctx, draftID, DraftStatusEnrichmentFailed)
		return
	}

	if result.Spotify != nil {
		if result.Spotify.AlbumCoverURL != "" {
			if localURL, err := s.downloadAndStoreImage(ctx, result.Spotify.AlbumCoverURL, draftID, "album-cover"); err != nil {
				s.logger.Warn("failed to download album cover", zap.String("draft_id", draftID), zap.Error(err))
			} else {
				result.Spotify.AlbumCoverURL = localURL
				for i, sug := range result.Suggestions {
					if sug.Field == "album_cover_url" {
						result.Suggestions[i].Value = localURL
						break
					}
				}
				s.createAsset(ctx, draftID, "album_cover", localURL, "enrichment")
			}
		}
		if result.Spotify.ArtistImageURL != "" {
			if localURL, err := s.downloadAndStoreImage(ctx, result.Spotify.ArtistImageURL, draftID, "artist-image"); err != nil {
				s.logger.Warn("failed to download artist image", zap.String("draft_id", draftID), zap.Error(err))
			} else {
				result.Spotify.ArtistImageURL = localURL
				for i, sug := range result.Suggestions {
					if sug.Field == "artist_image_url" {
						result.Suggestions[i].Value = localURL
						break
					}
				}
				s.createAsset(ctx, draftID, "artist_image", localURL, "enrichment")
			}
		}
	}

	if result.Spotify == nil || result.Spotify.ArtistImageURL == "" {
		if result.LastFM != nil && result.LastFM.ArtistImageURL != "" {
			if localURL, err := s.downloadAndStoreImage(ctx, result.LastFM.ArtistImageURL, draftID, "artist-image-lfm"); err != nil {
				s.logger.Warn("failed to download last.fm artist image", zap.String("draft_id", draftID), zap.Error(err))
			} else {
				result.LastFM.ArtistImageURL = localURL
				for i, sug := range result.Suggestions {
					if sug.Field == "artist_image_url" {
						result.Suggestions[i].Value = localURL
						break
					}
				}
				s.createAsset(ctx, draftID, "artist_image", localURL, "enrichment")
			}
		}
	}

	if (result.Spotify == nil || result.Spotify.AlbumCoverURL == "") && result.LastFM != nil && result.LastFM.AlbumCoverURL != "" {
		if localURL, err := s.downloadAndStoreImage(ctx, result.LastFM.AlbumCoverURL, draftID, "album-cover-lfm"); err != nil {
			s.logger.Warn("failed to download last.fm album cover", zap.String("draft_id", draftID), zap.Error(err))
		} else {
			result.LastFM.AlbumCoverURL = localURL
			for i, sug := range result.Suggestions {
				if sug.Field == "album_cover_url" {
					result.Suggestions[i].Value = localURL
					break
				}
			}
			s.createAsset(ctx, draftID, "album_cover", localURL, "enrichment")
		}
	}

	if len(scope) > 0 && len(scope[0]) > 0 {
		existingDraft, getErr := s.repo.GetDraftByID(ctx, draftID)
		if getErr != nil {
			s.logger.Warn("failed to load existing draft metadata for merge", zap.String("draft_id", draftID), zap.Error(getErr))
		} else if existingDraft != nil && existingDraft.EnrichedMetadata != nil && *existingDraft.EnrichedMetadata != "" {
			if existingResult, decErr := enrichment.DeserializeResult(*existingDraft.EnrichedMetadata); decErr == nil && existingResult != nil {
				result = mergeEnrichmentResults(existingResult, result, scope[0])
			} else if decErr != nil {
				s.logger.Warn("failed to deserialize existing enrichment metadata", zap.String("draft_id", draftID), zap.Error(decErr))
			}
		}
	}

	enrichedJSON, err := enrichment.SerializeResult(result)
	if err != nil {
		s.logger.Error("failed to serialize enrichment", zap.String("draft_id", draftID), zap.Error(err))
		_ = s.repo.UpdateDraftStatus(ctx, draftID, DraftStatusEnrichmentFailed)
		return
	}

	newStatus := DraftStatusReview

	if err := s.repo.UpdateDraftEnrichedMetadata(ctx, draftID, enrichedJSON, newStatus); err != nil {
		s.logger.Error("failed to save enrichment", zap.String("draft_id", draftID), zap.Error(err))
		_ = s.repo.UpdateDraftStatus(ctx, draftID, DraftStatusEnrichmentFailed)
		return
	}
}

func mergeEnrichmentResults(existing, incoming *enrichment.EnrichmentResult, scope enrichment.EnrichScope) *enrichment.EnrichmentResult {
	if existing == nil {
		return incoming
	}
	if incoming == nil {
		return existing
	}

	ranSources := make(map[enrichment.Source]bool)
	for _, sr := range incoming.SourceResults {
		if sr.Status != enrichment.SourceStatusSkipped {
			ranSources[sr.Source] = true
		}
	}
	if len(ranSources) == 0 {
		for _, s := range scope {
			for _, resolved := range enrichment.ParseScope(string(s)) {
				ranSources[resolved] = true
			}
		}
	}

	merged := *existing
	merged.Attempted = existing.Attempted || incoming.Attempted

	if ranSources[enrichment.SourceMusicBrainz] {
		merged.MusicBrainz = incoming.MusicBrainz
	}
	if ranSources[enrichment.SourceLastFM] {
		merged.LastFM = incoming.LastFM
	}
	if ranSources[enrichment.SourceSpotify] {
		merged.Spotify = incoming.Spotify
	}
	if ranSources[enrichment.SourceLRCLib] {
		merged.LRCLib = incoming.LRCLib
	}

	suggestions := make([]enrichment.EnrichedSuggestion, 0, len(existing.Suggestions)+len(incoming.Suggestions))
	for _, sug := range existing.Suggestions {
		if !ranSources[sug.Source] {
			suggestions = append(suggestions, sug)
		}
	}
	suggestions = append(suggestions, incoming.Suggestions...)
	merged.Suggestions = suggestions

	sourceResults := make([]enrichment.SourceResult, 0, len(existing.SourceResults)+len(incoming.SourceResults))
	for _, sr := range existing.SourceResults {
		if !ranSources[sr.Source] {
			sourceResults = append(sourceResults, sr)
		}
	}
	for _, sr := range incoming.SourceResults {
		if ranSources[sr.Source] {
			sourceResults = append(sourceResults, sr)
		}
	}
	merged.SourceResults = sourceResults

	return &merged
}

func (s *Service) resolveAssetURLPtr(ctx context.Context, raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return raw
	}
	resolved := s.resolveAssetURL(ctx, *raw)
	return &resolved
}

func (s *Service) resolveAssetURL(ctx context.Context, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || s.storage == nil {
		return trimmed
	}

	// Bare storage key (no scheme, not root-relative API path)
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") && !strings.HasPrefix(trimmed, "/") {
		if fresh, err := s.storage.GetURL(ctx, trimmed); err == nil && fresh != "" {
			return fresh
		}
		return trimmed
	}

	// Refresh S3 presigned URLs (or URLs containing our known storage key prefixes) at read time
	// so embedded covers never break after the original presigned TTL expires.
	key, ok := extractStorageKey(trimmed)
	if !ok || key == "" {
		return trimmed
	}
	if fresh, err := s.storage.GetURL(ctx, key); err == nil && fresh != "" {
		return fresh
	}
	return trimmed
}

func (s *Service) createAsset(ctx context.Context, draftID, assetType, url, source string) {
	_, err := s.repo.CreateAsset(ctx, CreateAssetParams{
		ID:        uuid.New().String(),
		DraftID:   draftID,
		AssetType: assetType,
		URL:       url,
		Source:    source,
	})
	if err != nil {
		s.logger.Warn("failed to create asset", zap.String("draft_id", draftID), zap.String("asset_type", assetType), zap.Error(err))
	}
}

func (s *Service) downloadAndStoreImage(ctx context.Context, imageURL, draftID, suffix string) (string, error) {
	parsed, err := url.Parse(imageURL)
	if err != nil {
		return "", fmt.Errorf("parse url: %w", err)
	}

	ext := filepath.Ext(parsed.Path)
	if ext == "" {
		ext = ".jpg"
	}
	key := fmt.Sprintf("%s/%s-%s%s", StorageEnrichDir, draftID, suffix, ext)

	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "image/jpeg"
	}

	if err := s.storage.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), contentType); err != nil {
		return "", fmt.Errorf("store: %w", err)
	}

	localURL, err := s.storage.GetURL(ctx, key)
	if err != nil {
		return "", fmt.Errorf("get url: %w", err)
	}

	return localURL, nil
}

func (s *Service) GetDraftSuggestions(ctx context.Context, id string) (*enrichment.EnrichmentResult, error) {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, ErrDraftNotFound
	}

	if draft.EnrichedMetadata == nil || *draft.EnrichedMetadata == "" {
		return &enrichment.EnrichmentResult{Suggestions: []enrichment.EnrichedSuggestion{}, Attempted: false}, nil
	}

	return enrichment.DeserializeResult(*draft.EnrichedMetadata)
}

func (s *Service) Upload(ctx context.Context, file multipart.File, header *multipart.FileHeader, uploadedBy string) (*UploadResponse, error) {
	if file == nil || header == nil {
		return nil, ErrNoFileProvided
	}

	if header.Size > MaxUploadSize {
		return nil, ErrFileTooLarge
	}

	ext := strings.ToLower(filepath.Ext(header.Filename))
	format := formatFromExt(ext)
	if format == "" {
		return nil, ErrInvalidFileType
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	if len(content) == 0 {
		return nil, ErrNoFileProvided
	}

	hash := sha256.Sum256(content)
	fileHash := hex.EncodeToString(hash[:])

	existing, err := s.repo.SearchByFileHash(ctx, fileHash)
	if err != nil {
		s.logger.Warn("failed to check duplicate hash", zap.Error(err))
	} else if len(existing) > 0 {
		for _, ex := range existing {
			if ex.Status != DraftStatusRejected && ex.Status != DraftStatusEnrichmentFailed {
				s.logger.Info("duplicate file rejected",
					zap.String("existing_draft", ex.ID),
					zap.String("existing_status", string(ex.Status)),
				)
				return nil, ErrDuplicateFile
			}
		}
	}

	draftID := ulid.Make().String()

	audioKey := fmt.Sprintf("%s/%s-%s", StorageAudioDir, draftID, sanitizeFilename(header.Filename))

	if err := s.storage.Upload(ctx, audioKey, bytes.NewReader(content), int64(len(content)), detectMimeByExt(ext)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	audioURL, err := s.storage.GetURL(ctx, audioKey)
	if err != nil {
		_ = s.storage.Delete(ctx, audioKey)
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	result, err := extractMetadata(header.Filename, bytes.NewReader(content))
	if err != nil {
		s.logger.Warn("metadata extraction failed", zap.String("filename", header.Filename), zap.Error(err))
		result = &extractionResult{
			Tags: &ExtractedTags{Format: format},
		}
	}

	if result.Audio != nil {
		if result.Audio.Format != "" {
			format = result.Audio.Format
		}
	}

	extractedJSON, err := extractedTagsToJSON(result.Tags)
	if err != nil {
		extractedJSON = "{}"
	}

	var duration *float64
	var bitrate *int
	if result.Audio != nil {
		duration = &result.Audio.Duration
		bitrate = &result.Audio.Bitrate
	}

	draft, err := s.repo.CreateDraft(ctx, CreateDraftParams{
		ID:                draftID,
		UploadedBy:        uploadedBy,
		OriginalFilename:  header.Filename,
		FilePath:          audioKey,
		FileSize:          header.Size,
		DurationSeconds:   duration,
		Bitrate:           bitrate,
		Format:            format,
		FileHash:          fileHash,
		ExtractedMetadata: extractedJSON,
	})
	if err != nil {
		_ = s.storage.Delete(ctx, audioKey)
		return nil, err
	}

	assets := []AssetResponse{}
	var coverArtURL *string

	assets = append(assets, AssetResponse{
		ID:        ulid.Make().String(),
		AssetType: "audio",
		URL:       audioURL,
		Source:    "uploaded",
	})

	if len(result.CoverArt) > 0 {
		coverExt := result.CoverExt
		if coverExt == "" {
			coverExt = ".jpg"
		}
		coverKey := fmt.Sprintf("%s/%s-cover%s", StorageCoverDir, draftID, coverExt)
		coverMime := detectCoverMime(coverExt)

		if err := s.storage.Upload(ctx, coverKey, bytes.NewReader(result.CoverArt), int64(len(result.CoverArt)), coverMime); err != nil {
			s.logger.Warn("failed to store embedded cover art",
				zap.String("draft_id", draftID),
				zap.Int("cover_size", len(result.CoverArt)),
				zap.String("cover_ext", coverExt),
				zap.Error(err),
			)
		} else {
			coverURL, err := s.storage.GetURL(ctx, coverKey)
			if err != nil {
				s.logger.Warn("failed to get cover art URL",
					zap.String("draft_id", draftID),
					zap.String("cover_key", coverKey),
					zap.Error(err),
				)
			} else {
				coverArtURL = &coverURL
				assetID := ulid.Make().String()
				_, err := s.repo.CreateAsset(ctx, CreateAssetParams{
					ID:        assetID,
					DraftID:   draftID,
					AssetType: "cover",
					URL:       coverURL,
					Source:    "embedded",
				})
				if err == nil {
					assets = append(assets, AssetResponse{
						ID:        assetID,
						AssetType: "cover",
						URL:       coverURL,
						Source:    "embedded",
					})
				}
			}
		}
	}

	go s.enrichAsync(draftID, result.Tags.Title, result.Tags.Artist, result.Tags.Album, int(result.Tags.Duration))

	return &UploadResponse{
		DraftID:           draft.ID,
		OriginalFilename:  draft.OriginalFilename,
		FileSize:          draft.FileSize,
		Format:            draft.Format,
		DurationSeconds:   draft.DurationSeconds,
		Bitrate:           draft.Bitrate,
		Status:            DraftStatusEnriching,
		ExtractedMetadata: result.Tags,
		CoverArtURL:       coverArtURL,
		Assets:            assets,
		CreatedAt:         draft.CreatedAt,
	}, nil
}

// PrepareUpload validates the requested upload and returns a presigned PUT URL
// for direct client-to-S3 upload. It does not create a draft yet.
func (s *Service) PrepareUpload(ctx context.Context, filename, contentType string, size int64, uploadedBy string) (*PrepareUploadResponse, error) {
	if filename == "" {
		return nil, ErrNoFileProvided
	}

	if size > MaxUploadSize {
		return nil, ErrFileTooLarge
	}

	if size == 0 {
		return nil, ErrNoFileProvided
	}

	ext := strings.ToLower(filepath.Ext(filename))
	format := formatFromExt(ext)
	if format == "" {
		return nil, ErrInvalidFileType
	}

	draftID := ulid.Make().String()
	key := fmt.Sprintf("%s/%s-%s", StorageAudioDir, draftID, sanitizeFilename(filename))

	presignTTL := 10 * time.Minute
	uploadURL, err := s.storage.PresignPut(ctx, key, contentType, presignTTL)
	if err != nil {
		s.logger.Error("presign put failed", zap.String("step", uploadStepPresign), zap.String("key", key), zap.Error(err))
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	s.logger.Info("presigned upload url created",
		zap.String("step", uploadStepPresign),
		zap.String("draft_id", draftID),
		zap.String("key", key),
		zap.String("filename", filename),
		zap.Int64("size", size),
		zap.String("user_id", uploadedBy),
	)

	return &PrepareUploadResponse{
		DraftID:   draftID,
		Key:       key,
		UploadURL: uploadURL,
		ExpiresIn: int64(presignTTL.Seconds()),
	}, nil
}

// CompleteUpload is called after the client PUTs the file to S3 via the presigned URL.
// It verifies the object exists, downloads it, extracts metadata, creates the draft,
// and returns the upload response.
func (s *Service) CompleteUpload(ctx context.Context, draftID, key, uploadedBy string) (*UploadResponse, error) {
	if draftID == "" || key == "" {
		return nil, ErrNoFileProvided
	}

	// Verify the object exists in S3
	exists, err := s.storage.Exists(ctx, key)
	if err != nil {
		s.logger.Error("s3 head object failed", zap.String("step", "s3_head_object"), zap.String("key", key), zap.Error(err))
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}
	if !exists {
		s.logger.Error("s3 object not found", zap.String("step", "s3_head_object"), zap.String("key", key))
		return nil, ErrNoFileProvided
	}

	// Download the object for hash + metadata extraction
	content, err := s.storage.Get(ctx, key)
	if err != nil {
		s.logger.Error("s3 get object failed", zap.String("step", "s3_get_object"), zap.String("key", key), zap.Error(err))
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	if len(content) == 0 {
		return nil, ErrNoFileProvided
	}

	// Extract filename from key (format: ingestion-audio/<draftID>-[<hash>-]<filename>)
	filename := extractOriginalFilename(key, draftID)

	ext := strings.ToLower(filepath.Ext(filename))
	format := formatFromExt(ext)
	if format == "" {
		return nil, ErrInvalidFileType
	}

	hash := sha256.Sum256(content)
	fileHash := hex.EncodeToString(hash[:])

	existing, err := s.repo.SearchByFileHash(ctx, fileHash)
	if err != nil {
		s.logger.Warn("failed to check duplicate hash", zap.Error(err))
	} else if len(existing) > 0 {
		for _, ex := range existing {
			if ex.Status != DraftStatusRejected && ex.Status != DraftStatusEnrichmentFailed {
				s.logger.Info("duplicate file rejected",
					zap.String("existing_draft", ex.ID),
					zap.String("existing_status", string(ex.Status)),
				)
				_ = s.storage.Delete(ctx, key)
				return nil, ErrDuplicateFile
			}
		}
	}

	result, err := extractMetadata(filename, bytes.NewReader(content))
	if err != nil {
		s.logger.Warn("metadata extraction failed", zap.String("filename", filename), zap.Error(err))
		result = &extractionResult{
			Tags: &ExtractedTags{Format: format},
		}
	}

	if result.Audio != nil {
		if result.Audio.Format != "" {
			format = result.Audio.Format
		}
	}

	extractedJSON, err := extractedTagsToJSON(result.Tags)
	if err != nil {
		extractedJSON = "{}"
	}

	var duration *float64
	var bitrate *int
	if result.Audio != nil {
		duration = &result.Audio.Duration
		bitrate = &result.Audio.Bitrate
	}

	audioURL, err := s.storage.GetURL(ctx, key)
	if err != nil {
		_ = s.storage.Delete(ctx, key)
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	draft, err := s.repo.CreateDraft(ctx, CreateDraftParams{
		ID:                draftID,
		UploadedBy:        uploadedBy,
		OriginalFilename:  filename,
		FilePath:          key,
		FileSize:          int64(len(content)),
		DurationSeconds:   duration,
		Bitrate:           bitrate,
		Format:            format,
		FileHash:          fileHash,
		ExtractedMetadata: extractedJSON,
	})
	if err != nil {
		_ = s.storage.Delete(ctx, key)
		return nil, err
	}

	assets := []AssetResponse{}
	var coverArtURL *string

	assets = append(assets, AssetResponse{
		ID:        ulid.Make().String(),
		AssetType: "audio",
		URL:       audioURL,
		Source:    "uploaded",
	})

	if len(result.CoverArt) > 0 {
		coverExt := result.CoverExt
		if coverExt == "" {
			coverExt = ".jpg"
		}
		coverKey := fmt.Sprintf("%s/%s-cover%s", StorageCoverDir, draftID, coverExt)
		coverMime := detectCoverMime(coverExt)

		if err := s.storage.Upload(ctx, coverKey, bytes.NewReader(result.CoverArt), int64(len(result.CoverArt)), coverMime); err != nil {
			s.logger.Warn("failed to store embedded cover art",
				zap.String("draft_id", draftID),
				zap.Int("cover_size", len(result.CoverArt)),
				zap.String("cover_ext", coverExt),
				zap.Error(err),
			)
		} else {
			coverURL, err := s.storage.GetURL(ctx, coverKey)
			if err != nil {
				s.logger.Warn("failed to get cover art URL",
					zap.String("draft_id", draftID),
					zap.String("cover_key", coverKey),
					zap.Error(err),
				)
			} else {
				coverArtURL = &coverURL
				assetID := ulid.Make().String()
				_, err := s.repo.CreateAsset(ctx, CreateAssetParams{
					ID:        assetID,
					DraftID:   draftID,
					AssetType: "cover",
					URL:       coverURL,
					Source:    "embedded",
				})
				if err == nil {
					assets = append(assets, AssetResponse{
						ID:        assetID,
						AssetType: "cover",
						URL:       coverURL,
						Source:    "embedded",
					})
				}
			}
		}
	}

	go s.enrichAsync(draftID, result.Tags.Title, result.Tags.Artist, result.Tags.Album, int(result.Tags.Duration))

	s.logger.Info("upload complete (direct S3)",
		zap.String("step", uploadStepDBCreate),
		zap.String("draft_id", draftID),
		zap.String("user_id", uploadedBy),
	)

	return &UploadResponse{
		DraftID:           draft.ID,
		OriginalFilename:  draft.OriginalFilename,
		FileSize:          draft.FileSize,
		Format:            draft.Format,
		DurationSeconds:   draft.DurationSeconds,
		Bitrate:           draft.Bitrate,
		Status:            DraftStatusEnriching,
		ExtractedMetadata: result.Tags,
		CoverArtURL:       coverArtURL,
		Assets:            assets,
		CreatedAt:         draft.CreatedAt,
	}, nil
}

func (s *Service) GetDraftByID(ctx context.Context, id string) (*DraftDetailResponse, error) {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, ErrDraftNotFound
	}

	assets, err := s.repo.GetAssetsByDraftID(ctx, id)
	if err != nil {
		return nil, err
	}

	assetResponses := make([]AssetResponse, 0, len(assets)+1)
	hasAudioAsset := false
	for _, a := range assets {
		if a.AssetType == "audio" && strings.TrimSpace(a.URL) != "" {
			hasAudioAsset = true
		}
		assetResponses = append(assetResponses, AssetResponse{
			ID:        a.ID,
			AssetType: a.AssetType,
			URL:       s.resolveAssetURL(ctx, a.URL),
			Source:    a.Source,
			CreatedAt: a.CreatedAt,
		})
	}
	// Synthesize an audio preview asset from draft.FilePath when ingestion_draft_assets
	// does not store an explicit audio row (all standard & S3-presigned uploads).
	if !hasAudioAsset && strings.TrimSpace(draft.FilePath) != "" && !strings.EqualFold(strings.TrimSpace(draft.Format), "spotify_metadata") {
		if audioURL := s.resolveAssetURL(ctx, draft.FilePath); audioURL != "" {
			assetResponses = append(assetResponses, AssetResponse{
				ID:        draft.ID + "-audio",
				AssetType: "audio",
				URL:       audioURL,
				Source:    "upload",
				CreatedAt: draft.CreatedAt,
			})
		}
	}

	tags := parseExtractedTags(draft.ExtractedMetadata)

	resp := &DraftDetailResponse{
		ID:                draft.ID,
		UploadedBy:        draft.UploadedBy,
		OriginalFilename:  draft.OriginalFilename,
		FileSize:          draft.FileSize,
		Format:            draft.Format,
		DurationSeconds:   draft.DurationSeconds,
		Bitrate:           draft.Bitrate,
		Status:            draft.Status,
		ExtractedMetadata: tags,
		Assets:            assetResponses,
		CreatedAt:         draft.CreatedAt,
		UpdatedAt:         draft.UpdatedAt,
	}

	if draft.EnrichedMetadata != nil {
		resp.EnrichedMetadata = jsonToMap(*draft.EnrichedMetadata)
	}
	if draft.FinalMetadata != nil {
		resp.FinalMetadata = jsonToMap(*draft.FinalMetadata)
	}

	return resp, nil
}

func (s *Service) ListDrafts(ctx context.Context, status string, page, limit int, sort ...string) (*ListDraftsResponse, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	if status != "" {
		valid := false
		for _, st := range []DraftStatus{DraftStatusPending, DraftStatusEnriching, DraftStatusReview, DraftStatusAccepted, DraftStatusRejected, DraftStatusPublished, DraftStatusEnrichmentFailed} {
			if DraftStatus(status) == st {
				valid = true
				break
			}
		}
		if !valid {
			return nil, ErrInvalidStatus
		}
	}

	sortBy := ""
	if len(sort) > 0 {
		sortBy = strings.ToLower(strings.TrimSpace(sort[0]))
	}
	switch sortBy {
	case "", "newest", "oldest", "status", "review", "ready_for_review", "needs_review":
	default:
		sortBy = "newest"
	}

	rows, total, err := s.repo.ListDrafts(ctx, ListDraftsParams{
		Status: status,
		Sort:   sortBy,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}

	items := make([]DraftListItem, 0, len(rows))
	for _, row := range rows {
		tags := parseExtractedTags(row.ExtractedMetadata)
		fileHash := ""
		if row.FileHash != nil {
			fileHash = *row.FileHash
		}
		item := DraftListItem{
			ID:               row.ID,
			OriginalFilename: row.OriginalFilename,
			FileSize:         row.FileSize,
			Format:           row.Format,
			DurationSeconds:  row.DurationSeconds,
			Status:           row.Status,
			FileHash:         fileHash,
			Stale:            row.Stale,
			Title:            tags.Title,
			Artist:           tags.Artist,
			Album:            tags.Album,
			CoverArtURL:      s.resolveAssetURLPtr(ctx, row.CoverArtURL),
			HasCoverArt:      tags.HasCoverArt,
			CreatedAt:        row.CreatedAt,
		}
		items = append(items, item)
	}

	return &ListDraftsResponse{
		Items: items,
		Total: total,
		Page:  page,
		Limit: limit,
	}, nil
}

func extractOriginalFilename(key, draftID string) string {
	base := key
	if idx := strings.LastIndex(key, "/"); idx != -1 {
		base = key[idx+1:]
	}
	if draftID != "" && strings.HasPrefix(base, draftID+"-") {
		base = strings.TrimPrefix(base, draftID+"-")
	} else if parts := strings.SplitN(base, "-", 2); len(parts) == 2 {
		base = parts[1]
	}
	if len(base) > 17 && base[16] == '-' && isLowerHex(base[:16]) {
		base = base[17:]
	}
	return base
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func sanitizeFilename(name string) string {
	name = strings.ToLower(name)
	hash := sha256.Sum256([]byte(name + uuid.New().String()))
	return hex.EncodeToString(hash[:8]) + "-" + strings.ReplaceAll(strings.ToLower(filepath.Base(name)), " ", "-")
}

func detectMimeByExt(ext string) string {
	switch ext {
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

func detectCoverMime(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// UpdateExtractedMetadata overrides the draft's extracted (ffprobe) metadata
// with provided values. This is used by the import worker when the downloaded
// file has incorrect embedded tags (e.g., iTunes previews with generic IDs).
func (s *Service) UpdateExtractedMetadata(ctx context.Context, draftID, title, artist, album, coverURL string) error {
	draft, err := s.repo.GetDraftByID(ctx, draftID)
	if err != nil {
		return err
	}
	if draft == nil {
		return ErrDraftNotFound
	}

	tags := parseExtractedTags(draft.ExtractedMetadata)
	if title != "" {
		tags.Title = title
	}
	if artist != "" {
		tags.Artist = artist
	}
	if album != "" {
		tags.Album = album
	}
	if coverURL != "" {
		tags.CoverURL = coverURL
	}

	extractedJSON, err := extractedTagsToJSON(tags)
	if err != nil {
		return fmt.Errorf("marshal metadata: %w", err)
	}

	return s.repo.UpdateDraftExtractedMetadata(ctx, draftID, extractedJSON)
}

// GetCoverImage streams cover image from S3 through the Go backend.
// Returns io.ReadCloser, contentType, error.
func (s *Service) GetCoverImage(ctx context.Context, key string) (io.ReadCloser, string, error) {
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}

	key = strings.TrimLeft(key, "/")

	exists, err := s.storage.Exists(ctx, key)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", ErrDraftNotFound
	}

	result, err := s.storage.GetObject(ctx, key)
	if err != nil {
		s.logger.Warn("storage.GetObject error", zap.Error(err))
		return nil, "", err
	}

	ext := filepath.Ext(key)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "image/jpeg"
	}

	return result, contentType, nil
}

func (s *Service) SaveFinalMetadata(ctx context.Context, id string, req SaveFinalMetadataRequest) error {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return err
	}
	if draft == nil {
		return ErrDraftNotFound
	}
	switch draft.Status {
	case DraftStatusPending, DraftStatusReview, DraftStatusEnrichmentFailed, DraftStatusAccepted:
		// allowed
	default:
		return ErrInvalidStatus
	}

	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal final metadata: %w", err)
	}

	return s.repo.UpdateDraftFinalMetadata(ctx, id, string(data), DraftStatusAccepted)
}

func (s *Service) RejectDraft(ctx context.Context, id string, reason string) error {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return err
	}
	if draft == nil {
		return ErrDraftNotFound
	}

	rejectMeta := map[string]string{"reason": reason}
	data, err := json.Marshal(rejectMeta)
	if err != nil {
		return fmt.Errorf("marshal reject metadata: %w", err)
	}

	return s.repo.UpdateDraftFinalMetadata(ctx, id, string(data), DraftStatusRejected)
}

func (s *Service) SearchArtists(ctx context.Context, q string) ([]ArtistSearchResult, error) {
	if q == "" {
		return []ArtistSearchResult{}, nil
	}
	const limit = 20
	return s.repo.SearchArtists(ctx, q, limit)
}

func (s *Service) SearchAlbums(ctx context.Context, q string) ([]AlbumSearchResult, error) {
	if q == "" {
		return []AlbumSearchResult{}, nil
	}
	const limit = 20
	return s.repo.SearchAlbums(ctx, q, limit)
}

func (s *Service) UploadDraftImage(ctx context.Context, draftID, entityType string, file multipart.File, ext string) (string, error) {
	draft, err := s.repo.GetDraftByID(ctx, draftID)
	if err != nil {
		return "", err
	}
	if draft == nil {
		return "", ErrDraftNotFound
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("read file: %w", err)
	}

	dir := StorageEnrichDir
	if entityType == "track" || entityType == "cover" {
		dir = StorageCoverDir
	}
	imageKey := fmt.Sprintf("%s/%s-%s%s", dir, draftID, entityType, ext)
	mimeType := detectImageMime(ext)

	if err := s.storage.Upload(ctx, imageKey, bytes.NewReader(content), int64(len(content)), mimeType); err != nil {
		return "", fmt.Errorf("store image: %w", err)
	}

	imageURL, err := s.storage.GetURL(ctx, imageKey)
	if err != nil {
		_ = s.storage.Delete(ctx, imageKey)
		return "", fmt.Errorf("get url: %w", err)
	}

	// Only update draft cover URL for track/cover image uploads.
	if entityType == "track" || entityType == "cover" {
		if err := s.repo.UpdateDraftCoverURL(ctx, draftID, imageURL); err != nil {
			s.logger.Warn("failed to save cover URL to draft", zap.String("draft_id", draftID), zap.Error(err))
		}
	}

	return imageURL, nil
}

func detectImageMime(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

func (s *Service) GetDraftRaw(ctx context.Context, id string) (*IngestionDraft, error) {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, ErrDraftNotFound
	}
	return draft, nil
}

func (s *Service) DeleteDraft(ctx context.Context, id, requestingUserID string) error {
	draft, err := s.repo.GetDraftByID(ctx, id)
	if err != nil {
		return err
	}
	if draft == nil {
		return ErrDraftNotFound
	}

	// Admin access is enforced at the route level (authMW + adminMW), so any admin can delete drafts.

	// Clean up storage files and asset references before deleting DB rows
	// (because trackSvc.Delete may cascade-delete the ingestion_drafts row).
	assets, err := s.repo.GetAssetsByDraftID(ctx, id)
	if err != nil {
		s.logger.Warn("failed to fetch assets for cleanup", zap.String("draft_id", id), zap.Error(err))
	}

	// If the draft was published to the catalog, delete the catalog track too.
	trackDeleted := false
	if s.trackSvc != nil && draft.TrackID != nil && *draft.TrackID != "" {
		if err := s.trackSvc.Delete(ctx, *draft.TrackID); err != nil {
			s.logger.Warn("failed to delete catalog track",
				zap.String("draft_id", id),
				zap.String("track_id", *draft.TrackID),
				zap.Error(err),
			)
			// Continue deleting the draft even if catalog track deletion fails
		} else {
			trackDeleted = true
		}
	}

	// Clean up storage files associated with the draft (missing objects are non-fatal).
	if s.storage != nil {
		if draft.FilePath != "" {
			if err := s.storage.Delete(ctx, draft.FilePath); err != nil {
				s.logger.Warn("failed to delete draft audio file from storage",
					zap.String("draft_id", id),
					zap.String("file_path", draft.FilePath),
					zap.Error(err),
				)
			}
		}

		for _, a := range assets {
			if a.URL != "" {
				// Extract storage key from URL if needed
				if key, ok := extractStorageKey(a.URL); ok {
					if err := s.storage.Delete(ctx, key); err != nil {
						s.logger.Warn("failed to delete asset from storage",
							zap.String("draft_id", id),
							zap.String("asset_url", a.URL),
							zap.Error(err),
						)
					}
				}
			}
		}
	}

	if err := s.repo.DeleteDraft(ctx, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			if trackDeleted {
				return nil
			}
			return ErrDraftNotFound
		}
		return err
	}
	return nil
}

func (s *Service) GetIngestionStats(ctx context.Context) (*IngestionStats, error) {
	published, err := s.repo.CountPublishedThisMonth(ctx)
	if err != nil {
		return nil, err
	}
	byStatus, err := s.repo.CountDraftsByStatus(ctx)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, c := range byStatus {
		total += c
	}
	return &IngestionStats{
		PublishedThisMonth: published,
		PendingReview:      byStatus[DraftStatusReview],
		TotalDrafts:        total,
		ByStatus:           map[string]int{"pending": byStatus[DraftStatusPending], "enriching": byStatus[DraftStatusEnriching], "review": byStatus[DraftStatusReview], "accepted": byStatus[DraftStatusAccepted], "rejected": byStatus[DraftStatusRejected], "published": byStatus[DraftStatusPublished], "enrichment_failed": byStatus[DraftStatusEnrichmentFailed]},
	}, nil
}

// extractStorageKey attempts to extract a storage key from a stored URL.
// Returns the key and true if successful, or ("", false) if the URL doesn't
// match the local storage pattern (meaning it's an external URL, not stored).
//
// This is a best-effort helper for cleanup — it only handles local storage URLs
// that contain the known storage directory prefixes.
func extractStorageKey(rawURL string) (string, bool) {
	for _, prefix := range []string{StorageAudioDir, StorageCoverDir, StorageEnrichDir} {
		if idx := strings.Index(rawURL, prefix); idx != -1 {
			key := rawURL[idx:]
			if qIdx := strings.IndexAny(key, "?#"); qIdx >= 0 {
				key = key[:qIdx]
			}
			return key, true
		}
	}
	return "", false
}

func jsonToMap(rawJSON string) map[string]interface{} {
	data := map[string]interface{}{}
	if rawJSON == "" || rawJSON == "{}" {
		return data
	}
	if err := json.Unmarshal([]byte(rawJSON), &data); err != nil {
		return map[string]interface{}{}
	}
	return data
}
