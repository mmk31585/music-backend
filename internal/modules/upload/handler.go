package upload

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

// allowedAudioExt is the allowlist of audio file extensions.
var allowedAudioExt = map[string]bool{
	".mp3":  true,
	".ogg":  true,
	".flac": true,
	".wav":  true,
	".m4a":  true,
	".aac":  true,
}

// allowedAudioMime is the allowlist of audio MIME types detected by magic bytes.
var allowedAudioMime = map[string]bool{
	"audio/mpeg":      true,
	"audio/ogg":       true,
	"audio/flac":      true,
	"audio/wav":       true,
	"audio/x-wav":     true,
	"audio/wave":      true,
	"audio/mp4":       true,
	"audio/aac":       true,
	"application/ogg": true,
}

// allowedImageExt is the allowlist of image file extensions for cover uploads.
var allowedImageExt = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
}

// allowedImageMime is the allowlist of image MIME types detected by magic bytes.
var allowedImageMime = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

// maxCoverSize is the maximum size for an uploaded cover image (10 MB).
const maxCoverSize = 10 << 20

type Handler struct {
	svc     ServiceInterface
	storage platformstorage.Storage
}

func NewHandler(svc ServiceInterface, storage platformstorage.Storage) *Handler {
	return &Handler{svc: svc, storage: storage}
}

func (h *Handler) CreateDraft(c *gin.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	var req CreateUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeValidation, "invalid request", err.Error())
	}

	draft, err := h.svc.CreateDraft(c.Request.Context(), userID, req)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusCreated, "upload draft created", draft)
	return nil
}

func (h *Handler) UploadDraftFile(c *gin.Context) error {
	const hardLimit = 200 << 20

	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	draftID := c.Param("draftId")

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, hardLimit)
	if err := c.Request.ParseMultipartForm(hardLimit); err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "file too large or invalid multipart form", err)
	}

	// ── Audio (required) ──
	audioFile, audioHeader, err := c.Request.FormFile("audio")
	if err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "no audio file provided in 'audio' field", err)
	}
	defer func() { _ = audioFile.Close() }()

	buf := make([]byte, 512)
	if _, err := io.ReadFull(audioFile, buf); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "failed to read uploaded file", err)
	}
	if _, err := audioFile.Seek(0, io.SeekStart); err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to rewind uploaded file", err)
	}
	audioContentType := http.DetectContentType(buf)
	if !allowedAudioMime[audioContentType] {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid file type; audio files only", nil)
	}

	audioExt := filepathExt(audioHeader.Filename)
	if !allowedAudioExt[audioExt] {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid file extension; audio files only", nil)
	}

	audioKey := fmt.Sprintf("uploads/listener/%s/audio/%d%s", userID, time.Now().UnixMilli(), audioExt)

	if err := h.storage.Upload(c.Request.Context(), audioKey, audioFile, audioHeader.Size, audioContentType); err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to store audio file", err)
	}

	audioURL, err := h.storage.GetURL(c.Request.Context(), audioKey)
	if err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to get audio URL", err)
	}

	if err := h.svc.AttachFile(c.Request.Context(), draftID, userID, audioKey, audioURL, audioHeader.Size); err != nil {
		return err
	}

	// ── Cover (optional) ──
	var coverURL, coverKey string
	var coverSize int64
	var coverWidth, coverHeight *int

	if coverFile, coverHeader, err := c.Request.FormFile("cover"); err == nil {
		defer func() { _ = coverFile.Close() }()

		if coverHeader.Size > maxCoverSize {
			return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "cover image too large; max 10 MB", nil)
		}

		coverBuf := make([]byte, 512)
		if _, err := io.ReadFull(coverFile, coverBuf); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "failed to read cover image", err)
		}
		if _, err := coverFile.Seek(0, io.SeekStart); err != nil {
			return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to rewind cover image", err)
		}
		coverContentType := http.DetectContentType(coverBuf)
		if !allowedImageMime[coverContentType] {
			return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid cover image type; jpg, png, webp only", nil)
		}

		coverExt := filepathExt(coverHeader.Filename)
		if !allowedImageExt[coverExt] {
			return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid cover image extension; jpg, png, webp only", nil)
		}

		coverKey = fmt.Sprintf("uploads/listener/%s/covers/%d%s", userID, time.Now().UnixMilli(), coverExt)
		coverSize = coverHeader.Size

		if err := h.storage.Upload(c.Request.Context(), coverKey, coverFile, coverHeader.Size, coverContentType); err != nil {
			return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to store cover image", err)
		}

		coverURL, err = h.storage.GetURL(c.Request.Context(), coverKey)
		if err != nil {
			return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "failed to get cover URL", err)
		}

		if err := h.svc.AttachCover(c.Request.Context(), draftID, userID, coverKey, coverURL); err != nil {
			return err
		}

		// Extract image dimensions from the cover bytes
		if w, h, err := decodeImageDimensions(coverBuf); err == nil {
			coverWidth = &w
			coverHeight = &h
		}
	}

	response.Success(c, http.StatusOK, "file uploaded", map[string]any{
		"draftId":     draftID,
		"fileUrl":     audioURL,
		"fileSize":    audioHeader.Size,
		"coverUrl":    coverURL,
		"coverSize":   coverSize,
		"imageWidth":  coverWidth,
		"imageHeight": coverHeight,
	})
	return nil
}

func filepathExt(filename string) string {
	for i := len(filename) - 1; i >= 0; i-- {
		if filename[i] == '.' {
			return filename[i:]
		}
	}
	return ".bin"
}

// decodeImageDimensions reads image config from the first bytes of an image
// to extract width and height. Returns zero values if the format is unknown.
func decodeImageDimensions(buf []byte) (int, int, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(buf))
	if err != nil {
		return 0, 0, err
	}
	return config.Width, config.Height, nil
}

func (h *Handler) GetDraft(c *gin.Context) error {
	draftID := c.Param("draftId")
	draft, err := h.svc.GetDraft(c.Request.Context(), draftID)
	if err != nil {
		return err
	}
	response.Success(c, http.StatusOK, "draft retrieved", draft)
	return nil
}

func (h *Handler) DeleteDraft(c *gin.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	draftID := c.Param("draftId")
	draft, err := h.svc.DeleteDraft(c.Request.Context(), draftID, userID)
	if err != nil {
		return err
	}

	// Best-effort storage cleanup; missing objects must not fail draft deletion.
	if h.storage != nil {
		for _, raw := range []string{draft.FilePath, draft.CoverPath, draft.CoverURL} {
			key := extractUploadStorageKey(raw)
			if key == "" {
				continue
			}
			if delErr := h.storage.Delete(c.Request.Context(), key); delErr != nil {
				zap.L().Warn("failed to delete upload draft asset from storage",
					zap.String("draft_id", draft.ID),
					zap.String("key", key),
					zap.Error(delErr),
				)
			}
		}
	}

	response.Success(c, http.StatusOK, "draft deleted", struct{}{})
	return nil
}

func extractUploadStorageKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if idx := strings.Index(trimmed, "uploads/listener/"); idx != -1 {
		key := trimmed[idx:]
		if qIdx := strings.IndexAny(key, "?#"); qIdx >= 0 {
			key = key[:qIdx]
		}
		return key
	}
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	return ""
}

func (h *Handler) ListPendingDrafts(c *gin.Context) error {
	source := c.Query("source")
	var sourcePtr *string
	if source != "" {
		sourcePtr = &source
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	drafts, total, err := h.svc.ListPendingDrafts(c.Request.Context(), sourcePtr, limit, offset)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "pending drafts retrieved", drafts, map[string]any{
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
	return nil
}

func (h *Handler) ListMyDrafts(c *gin.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	drafts, total, err := h.svc.ListUserDrafts(c.Request.Context(), userID, limit, offset)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "your drafts retrieved", drafts, map[string]any{
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
	return nil
}

func (h *Handler) ReviewDraft(c *gin.Context) error {
	reviewerID := auth.UserIDFromContext(c)
	if reviewerID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	draftID := c.Param("draftId")
	var req ReviewDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeValidation, "invalid request", err.Error())
	}

	if err := h.svc.ReviewDraft(c.Request.Context(), draftID, reviewerID, req); err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "draft reviewed", struct{}{})
	return nil
}

func (h *Handler) GetUploadSlots(c *gin.Context) error {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		return apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil)
	}

	slots, err := h.svc.GetUploadSlots(c.Request.Context(), userID)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "upload slots retrieved", slots)
	return nil
}

func (h *Handler) GetCoUploaders(c *gin.Context) error {
	trackIDStr := c.Param("trackId")
	trackID, err := strconv.ParseInt(trackIDStr, 10, 64)
	if err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid track ID", nil)
	}

	cos, err := h.svc.GetCoUploaders(c.Request.Context(), trackID)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "co-uploaders retrieved", cos)
	return nil
}

func (h *Handler) AddCoUploader(c *gin.Context) error {
	trackIDStr := c.Param("trackId")
	trackID, err := strconv.ParseInt(trackIDStr, 10, 64)
	if err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid track ID", nil)
	}

	var req CoUploaderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeValidation, "invalid request", err.Error())
	}

	co, err := h.svc.AddCoUploader(c.Request.Context(), trackID, req)
	if err != nil {
		return err
	}

	response.Success(c, http.StatusCreated, "co-uploader added", co)
	return nil
}

func (h *Handler) RemoveCoUploader(c *gin.Context) error {
	trackIDStr := c.Param("trackId")
	trackID, err := strconv.ParseInt(trackIDStr, 10, 64)
	if err != nil {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid track ID", nil)
	}

	userID := c.Param("userId")
	if err := h.svc.RemoveCoUploader(c.Request.Context(), trackID, userID); err != nil {
		return err
	}

	response.Success(c, http.StatusOK, "co-uploader removed", struct{}{})
	return nil
}
