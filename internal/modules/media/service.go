package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/mmk31585/music-backend/internal/pkg/audioinfo"
)

type Config struct {
	MaxFileSizeBytes int64

	MaxImageSizeBytes int64
	MaxAudioSizeBytes int64
	MaxVideoSizeBytes int64

	AllowedImageMime    []string
	AllowedAudioMime    []string
	AllowedVideoMime    []string
	StorageProviderName string
}

type Service struct {
	storage platformstorage.Storage
	repo    *Repository
	cfg     Config
	logger  *zap.Logger
}

func NewService(storage platformstorage.Storage, repo *Repository, cfg Config, logger *zap.Logger) *Service {
	return &Service{
		storage: storage,
		repo:    repo,
		cfg:     cfg,
		logger:  logger,
	}
}

type UploadCategory string

const (
	UploadCategoryArtistImage   UploadCategory = "artist-images"
	UploadCategoryAlbumCover    UploadCategory = "album-covers"
	UploadCategoryTrackCover    UploadCategory = "track-covers"
	UploadCategoryTrackAudio    UploadCategory = "track-audio"
	UploadCategoryPlaylistCover UploadCategory = "playlist-covers"
	UploadCategoryVideo         UploadCategory = "video"
	UploadCategoryVideoAudio    UploadCategory = "video-audio"
)

func (s *Service) Upload(
	ctx context.Context,
	category UploadCategory,
	file multipart.File,
	header *multipart.FileHeader,
	createdBy *uuid.UUID,
	idempotencyKey *string,
) (*UploadResponse, error) {

	if file == nil || header == nil {
		return nil, ErrNoFileProvided
	}

	if !s.isKnownCategory(category) {
		return nil, ErrInvalidFieldName
	}

	maxSize := s.maxSizeForCategory(category)
	if maxSize > 0 && header.Size > maxSize {
		return nil, ErrFileTooLarge
	}

	s.logger.Debug("upload category", zap.String("category", string(category)))
	s.logger.Debug("upload file", zap.String("filename", header.Filename))
	s.logger.Debug("upload size", zap.Int64("size", header.Size))

	mimeType, err := detectMimeType(file)
	if err != nil {
		s.logger.Warn("mime detection error", zap.Error(err))
		return nil, ErrInvalidMimeType
	}

	s.logger.Debug("detected mime", zap.String("mime", mimeType))

	if !s.isAllowedMime(category, mimeType) {
		return nil, ErrInvalidMimeType
	}

	// ── Idempotency: return existing asset if key already used ──
	if idempotencyKey != nil && *idempotencyKey != "" {
		existing, err := s.repo.FindByIdempotencyKey(ctx, *idempotencyKey)
		if err != nil {
			s.logger.Warn("media find by idempotency key fail",
				zap.String("idempotencyKey", *idempotencyKey),
				zap.Error(err),
			)
			return nil, err
		}
		if existing != nil {
			s.logger.Debug("upload duplicate by idempotency key",
				zap.String("idempotencyKey", *idempotencyKey),
				zap.String("mediaID", existing.ID.String()),
			)
			return uploadResponseFromMedia(existing, true), nil
		}
	}

	// ── Audio duration extraction (track audio only) ──
	var durationSec *int
	if category == UploadCategoryTrackAudio {
		info, infoErr := readAudioDuration(file)
		if infoErr != nil {
			s.logger.Warn("could not extract audio duration", zap.Error(infoErr))
		} else {
			d := int(info.Duration)
			durationSec = &d
			s.logger.Debug("extracted audio duration",
				zap.Float64("duration", info.Duration),
				zap.String("format", info.Format),
				zap.Int("bitrate", info.Bitrate),
			)
		}
		// detectMimeType already seeked back to 0; file is at start
	}

	// Streaming upload with inline SHA256 computation
	hasher := sha256.New()
	teeReader := io.TeeReader(file, hasher)

	original := sanitizeFilename(header.Filename)
	key := buildObjectKey(category, original)

	// ── Phase 1: Create DB row as 'pending' ──
	mediaItem, err := s.repo.Create(ctx, CreateMediaRequest{
		MediaType:        mediaTypeForCategory(category),
		StorageProvider:  s.cfg.StorageProviderName,
		Bucket:           nil,
		ObjectKey:        key,
		PublicURL:        nil,
		MimeType:         &mimeType,
		FileSize:         &header.Size,
		ChecksumSHA256:   nil,
		DurationSeconds:  durationSec,
		Width:            nil,
		Height:           nil,
		OriginalFilename: &header.Filename,
		Metadata:         buildUploadMetadata(category, header.Filename),
		CreatedBy:        createdBy,
		Status:           StatusPending,
		IdempotencyKey:   idempotencyKey,
	})
	if err != nil {
		s.logger.Warn("media db create (pending) fail",
			zap.String("key", key),
			zap.Error(err),
		)
		return nil, err
	}

	// ── Phase 2: Upload object to storage ──
	err = s.storage.Upload(
		ctx,
		key,
		teeReader,
		header.Size,
		mimeType,
	)
	if err != nil {
		s.logger.Warn("upload storage fail",
			zap.String("key", key),
			zap.String("mime", mimeType),
			zap.Error(err),
		)
		// Best-effort cleanup: mark row as 'deleting' so cleanup job removes it
		_ = s.repo.UpdateStatus(ctx, mediaItem.ID, StatusDeleting)
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	hash := hex.EncodeToString(hasher.Sum(nil))

	// Check for duplicate after streaming
	existing, err := s.repo.FindByChecksum(ctx, hash)
	if err != nil {
		s.logger.Warn("media find by checksum fail",
			zap.String("hash", hash),
			zap.Error(err),
		)
		_ = s.storage.Delete(ctx, key)
		_ = s.repo.UpdateStatus(ctx, mediaItem.ID, StatusDeleting)
		return nil, err
	}

	if existing != nil {
		// Duplicate found — remove the uploaded file and the pending row
		_ = s.storage.Delete(ctx, key)
		_ = s.repo.HardDelete(ctx, mediaItem.ID)
		s.logger.Debug("upload duplicate",
			zap.String("key", existing.ObjectKey),
			zap.String("url", strPtrVal(existing.PublicURL)),
		)
		return uploadResponseFromMedia(existing, true), nil
	}

	url, err := s.storage.GetURL(ctx, key)
	if err != nil {
		s.logger.Warn("storage.GetURL error", zap.Error(err))
		_ = s.storage.Delete(ctx, key)
		_ = s.repo.UpdateStatus(ctx, mediaItem.ID, StatusDeleting)
		return nil, fmt.Errorf("%w: %v", ErrStorageFailed, err)
	}

	size := header.Size

	// ── Phase 3: Mark row as 'ready' with all metadata ──
	if err := s.repo.UpdateReady(ctx, mediaItem.ID, &url, &hash, &size); err != nil {
		s.logger.Warn("media db update (ready) fail",
			zap.String("key", key),
			zap.String("url", url),
			zap.Error(err),
		)

		_ = s.storage.Delete(ctx, key)
		return nil, err
	}

	// Fetch the updated row to return complete response
	mediaItem, err = s.repo.GetByID(ctx, mediaItem.ID)
	if err != nil {
		s.logger.Warn("media get after ready fail",
			zap.String("key", key),
			zap.Error(err),
		)
		return nil, err
	}

	resp := uploadResponseFromMedia(mediaItem, false)
	resp.FileName = original

	s.logger.Debug("upload success",
		zap.String("key", key),
		zap.String("url", resp.URL),
		zap.Bool("duplicate", resp.Duplicate),
	)

	return resp, nil
}

// readAudioDuration reads the audio file header to extract duration and other info.
// The caller must ensure the file is seeked back to position 0 before and after calling.
func readAudioDuration(file io.ReadSeeker) (*audioinfo.Info, error) {
	buf := make([]byte, 128*1024) // 128KB covers all known audio headers (ID3v2, FLAC, OGG, MP4)
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		_, seekErr := file.Seek(0, io.SeekStart)
		if seekErr != nil {
			return nil, fmt.Errorf("read audio header: %w (seek: %v)", err, seekErr)
		}
		return nil, fmt.Errorf("read audio header: %w", err)
	}
	buf = buf[:n]

	_, seekErr := file.Seek(0, io.SeekStart)
	if seekErr != nil {
		return nil, fmt.Errorf("seek after audio header read: %w", seekErr)
	}

	return audioinfo.Extract(bytes.NewReader(buf))
}

func sanitizeFilename(name string) string {
	name = strings.ToLower(name)

	re := regexp.MustCompile(`[^a-z0-9.\-_]+`)
	name = re.ReplaceAllString(name, "-")

	return name
}
func uploadResponseFromMedia(item *MediaAsset, duplicate bool) *UploadResponse {
	if item == nil {
		return nil
	}

	url := ""
	if item.PublicURL != nil {
		url = *item.PublicURL
	}

	originalName := ""
	if item.OriginalFilename != nil {
		originalName = *item.OriginalFilename
	}

	size := int64(0)
	if item.FileSize != nil {
		size = *item.FileSize
	}

	mimeType := ""
	if item.MimeType != nil {
		mimeType = *item.MimeType
	}

	sha256Value := ""
	if item.ChecksumSHA256 != nil {
		sha256Value = *item.ChecksumSHA256
	}

	return &UploadResponse{
		MediaID:         item.ID.String(),
		URL:             url,
		Path:            item.ObjectKey,
		FileName:        filepath.Base(item.ObjectKey),
		OriginalName:    originalName,
		Size:            size,
		MimeType:        mimeType,
		SHA256:          sha256Value,
		Duplicate:       duplicate,
		DurationSeconds: item.DurationSeconds,
	}
}

func (s *Service) ListMedia(ctx context.Context, limit, offset int) ([]MediaAsset, error) {
	return s.repo.List(ctx, limit, offset)
}

func (s *Service) DeleteMedia(ctx context.Context, id uuid.UUID) error {
	existing, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}

	// ── Phase 1: Mark as 'deleting' ──
	if err := s.repo.UpdateStatus(ctx, id, StatusDeleting); err != nil {
		return err
	}

	// ── Phase 2: Remove object from storage ──
	if existing.ObjectKey != "" {
		if err := s.storage.Delete(ctx, existing.ObjectKey); err != nil {
			s.logger.Warn("storage delete during media delete",
				zap.String("objectKey", existing.ObjectKey),
				zap.Error(err),
			)
			// Don't fail here; row is already 'deleting', cleanup job can retry
		}
	}

	// ── Phase 3: Hard delete the row ──
	return s.repo.HardDelete(ctx, id)
}

func (s *Service) DeleteUploadedFile(ctx context.Context, upload *UploadResponse) error {
	if upload == nil || upload.Path == "" || upload.Duplicate {
		return nil
	}

	return s.storage.Delete(ctx, upload.Path)
}

// CleanupOrphans removes orphaned media_assets rows that are stuck in 'pending'
// or 'deleting' status older than olderThanMinutes. It also attempts to remove
// the corresponding storage objects before deleting the DB rows.
func (s *Service) CleanupOrphans(ctx context.Context, olderThanMinutes int) (int, error) {
	orphans, err := s.repo.FindOrphanedMedia(ctx, olderThanMinutes)
	if err != nil {
		return 0, err
	}

	cleaned := 0
	for _, orphan := range orphans {
		// Attempt to remove the storage object first
		if orphan.ObjectKey != "" {
			if err := s.storage.Delete(ctx, orphan.ObjectKey); err != nil {
				s.logger.Warn("cleanup orphan storage delete fail",
					zap.String("mediaID", orphan.ID.String()),
					zap.String("objectKey", orphan.ObjectKey),
					zap.Error(err),
				)
				// Continue to delete the DB row even if storage delete fails
			}
		}

		if err := s.repo.HardDelete(ctx, orphan.ID); err != nil {
			s.logger.Warn("cleanup orphan db delete fail",
				zap.String("mediaID", orphan.ID.String()),
				zap.Error(err),
			)
			continue
		}

		cleaned++
		s.logger.Debug("cleaned up orphan media",
			zap.String("mediaID", orphan.ID.String()),
			zap.String("status", orphan.Status),
			zap.String("objectKey", orphan.ObjectKey),
		)
	}

	return cleaned, nil
}

func buildObjectKey(category UploadCategory, fileName string) string {
	return fmt.Sprintf("%s/%s-%s", sanitizeCategory(string(category)), uuid.NewString(), fileName)
}

func mediaTypeForCategory(category UploadCategory) string {
	switch category {
	case UploadCategoryArtistImage, UploadCategoryAlbumCover, UploadCategoryTrackCover:
		return "image"
	case UploadCategoryTrackAudio:
		return "audio"
	case UploadCategoryVideo, UploadCategoryVideoAudio:
		return "video"
	default:
		return "other"
	}
}

func buildUploadMetadata(category UploadCategory, originalFilename string) string {
	return fmt.Sprintf(
		`{"uploadCategory":%q,"originalFilename":%q}`,
		string(category),
		originalFilename,
	)
}

func (s *Service) isKnownCategory(category UploadCategory) bool {
	switch category {
	case UploadCategoryArtistImage,
		UploadCategoryAlbumCover,
		UploadCategoryTrackCover,
		UploadCategoryTrackAudio,
		UploadCategoryPlaylistCover,
		UploadCategoryVideo,
		UploadCategoryVideoAudio:
		return true
	default:
		return false
	}
}

func (s *Service) maxSizeForCategory(category UploadCategory) int64 {
	switch category {
	case UploadCategoryArtistImage, UploadCategoryAlbumCover, UploadCategoryTrackCover, UploadCategoryPlaylistCover:
		if s.cfg.MaxImageSizeBytes > 0 {
			return s.cfg.MaxImageSizeBytes
		}
	case UploadCategoryTrackAudio:
		if s.cfg.MaxAudioSizeBytes > 0 {
			return s.cfg.MaxAudioSizeBytes
		}
	case UploadCategoryVideo, UploadCategoryVideoAudio:
		if s.cfg.MaxVideoSizeBytes > 0 {
			return s.cfg.MaxVideoSizeBytes
		}
	}

	return s.cfg.MaxFileSizeBytes
}

func (s *Service) isAllowedMime(category UploadCategory, mimeType string) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType == "" {
		return false
	}

	switch category {
	case UploadCategoryArtistImage, UploadCategoryAlbumCover, UploadCategoryTrackCover, UploadCategoryPlaylistCover:
		return containsMime(s.cfg.AllowedImageMime, mimeType)
	case UploadCategoryTrackAudio:
		return containsMime(s.cfg.AllowedAudioMime, mimeType)
	case UploadCategoryVideo, UploadCategoryVideoAudio:
		return containsMime(s.cfg.AllowedVideoMime, mimeType)
	default:
		return false
	}
}

func containsMime(list []string, value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))

	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == value {
			return true
		}
	}

	return false
}

func detectMimeType(file multipart.File) (string, error) {
	buffer := make([]byte, 512)

	n, err := file.Read(buffer)
	if err != nil && err != io.EOF {
		return "", err
	}

	if seeker, ok := file.(io.Seeker); ok {
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
	}

	return http.DetectContentType(buffer[:n]), nil
}

func strPtrVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func uuidPtrVal(u *uuid.UUID) string {
	if u == nil {
		return ""
	}
	return u.String()
}
