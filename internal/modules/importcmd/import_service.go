package importcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	appErr "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/acquisition"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/search"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/worker"
	"github.com/mmk31585/music-backend/internal/modules/ingestion"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type ImportService struct {
	logger       *zap.Logger
	downloader   *Service
	ingestionSvc *ingestion.Service
	resolver     *acquisition.Service
	searchSvc    *search.Service
	importWorker *worker.ImportWorker
	downloadDir  string
	rdb          redis.UniversalClient
}

func NewImportService(
	logger *zap.Logger,
	downloader *Service,
	ingestionSvc *ingestion.Service,
	resolver *acquisition.Service,
	searchSvc *search.Service,
	importWorker *worker.ImportWorker,
	downloadDir string,
	rdb redis.UniversalClient,
) *ImportService {
	return &ImportService{
		logger:       logger,
		downloader:   downloader,
		ingestionSvc: ingestionSvc,
		resolver:     resolver,
		searchSvc:    searchSvc,
		importWorker: importWorker,
		downloadDir:  downloadDir,
		rdb:          rdb,
	}
}

func (s *ImportService) Search(ctx context.Context, query string) ([]search.Result, error) {
	results, err := s.searchSvc.Search(ctx, query)
	if err != nil {
		s.logger.Warn("API search failed, falling back to yt-dlp search", zap.Error(err))
		return s.fallbackSearch(ctx, query)
	}
	if len(results) == 0 {
		s.logger.Info("API search returned no results, falling back to yt-dlp search", zap.String("query", query))
		return s.fallbackSearch(ctx, query)
	}
	return results, nil
}

func (s *ImportService) fallbackSearch(ctx context.Context, query string) ([]search.Result, error) {
	oldResults, err := s.downloader.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	converted := make([]search.Result, len(oldResults))
	for i, r := range oldResults {
		converted[i] = search.Result{
			Title:     r.Title,
			Artist:    r.Artist,
			URL:       r.URL,
			Duration:  r.Duration,
			Thumbnail: r.Thumbnail,
			Source:    r.Source,
		}
	}
	return converted, nil
}

// ErrServerlessAudioImportUnsupported is returned when audio download import is requested on Vercel serverless.
var ErrServerlessAudioImportUnsupported = appErr.New(
	http.StatusNotImplemented,
	"AUDIO_IMPORT_UNSUPPORTED_ON_SERVERLESS",
	"audio download import is not supported on Vercel serverless; use POST /api/v1/admin/import/spotify-metadata for metadata-only import or run audio download jobs via the dedicated worker",
	nil,
)

func isVercelServerless() bool {
	return os.Getenv("VERCEL") == "1"
}

func (s *ImportService) Import(ctx context.Context, url, source, title, artist, album string, externalIDs map[string]string, userID string) (*ImportResponse, error) {
	if isVercelServerless() {
		return nil, ErrServerlessAudioImportUnsupported
	}
	if s.importWorker == nil {
		return s.importSync(ctx, url, userID)
	}

	// If no URL, try to resolve one via the acquisition layer.
	// This handles metadata-only sources like MusicBrainz.
	downloadURL := url
	var resolveWarning string
	if downloadURL == "" && title != "" && artist != "" {
		resolveQuery := acquisition.ResolveQuery{
			Title:  title,
			Artist: artist,
		}
		// Map external IDs
		if isrc, ok := externalIDs["isrc"]; ok {
			resolveQuery.ISRC = isrc
		}
		if mbid, ok := externalIDs["mbid"]; ok {
			resolveQuery.ExternalIDs = map[string]string{"mbid": mbid}
		}

		resolveCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		candidate, err := s.resolver.Resolve(resolveCtx, resolveQuery)
		cancel()
		if err != nil {
			s.logger.Warn("failed to resolve download URL via acquisition",
				zap.String("title", title),
				zap.String("artist", artist),
				zap.Error(err),
			)
			resolveWarning = fmt.Sprintf("Could not find a downloadable copy of '%s - %s'. The worker will retry with advanced resolution. Try providing a direct YouTube or SoundCloud URL for faster results.", artist, title)
		} else if candidate != nil {
			downloadURL = candidate.URL
			source = candidate.Source
			s.logger.Info("resolved download URL",
				zap.String("title", title),
				zap.String("artist", artist),
				zap.String("url", downloadURL),
				zap.String("source", source),
			)
		}
	}

	// If we still have no URL and no worker, we can't proceed.
	if downloadURL == "" && s.importWorker == nil {
		return nil, fmt.Errorf("no downloadable URL available for %s - %s", artist, title)
	}

	jobID := uuid.New().String()
	job := &worker.Job{
		ID:     jobID,
		URL:    downloadURL,
		Source: source,
		Title:  title,
		Artist: artist,
		Album:  album,
		UserID: userID,
	}

	// On serverless (Vercel) no background worker process runs and yt-dlp is unavailable.
	if isVercelServerless() {
		return nil, ErrServerlessAudioImportUnsupported
	}

	if s.importWorker != nil {
		if err := s.importWorker.Enqueue(ctx, job); err != nil {
			return nil, err
		}
		resp := &ImportResponse{
			JobID:   jobID,
			Message: "import job queued. check progress endpoint for status.",
		}
		if resolveWarning != "" {
			resp.Warning = resolveWarning
		}
		return resp, nil
	}

	// No worker — run sync
	return s.importSync(ctx, downloadURL, userID)
}

func (s *ImportService) importSync(ctx context.Context, url, userID string) (*ImportResponse, error) {
	if isVercelServerless() {
		return nil, ErrServerlessAudioImportUnsupported
	}
	if err := os.MkdirAll(s.downloadDir, 0755); err != nil {
		return nil, err
	}

	entry, localPath, err := s.downloader.Download(ctx, url, s.downloadDir)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(localPath)
	if err != nil {
		_ = os.Remove(localPath)
		return nil, err
	}

	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		_ = os.Remove(localPath)
		return nil, err
	}

	ext := ".mp3"
	if idx := strings.LastIndex(localPath, "."); idx != -1 {
		ext = localPath[idx:]
	}
	header := &multipart.FileHeader{
		Filename: entry.Title + ext,
		Size:     stat.Size(),
	}

	result, err := s.ingestionSvc.Upload(ctx, f, header, userID)
	_ = f.Close()
	_ = os.Remove(localPath)

	if err != nil {
		return nil, err
	}

	return &ImportResponse{
		DraftID:  result.DraftID,
		Title:    entry.Title,
		Artist:   entry.Uploader,
		Duration: int(entry.Duration),
		Message:  "track imported successfully. review and publish from the ingestion page.",
	}, nil
}

func (s *ImportService) GetProgress(ctx context.Context, jobID string) (*worker.ProgressUpdate, error) {
	if s.importWorker == nil {
		return nil, nil
	}
	return s.importWorker.GetProgress(ctx, jobID)
}

// ── Batch Import ─────────────────────────────────────────────────

func (s *ImportService) BatchImport(ctx context.Context, items []BatchImportItem, userID string) (*BatchImportResponse, error) {
	if isVercelServerless() {
		return nil, ErrServerlessAudioImportUnsupported
	}
	batchID := uuid.New().String()
	results := make([]BatchJobResult, 0, len(items))

	for _, item := range items {
		// For each track, construct external IDs
		extIDs := item.ExternalIDs
		if extIDs == nil {
			extIDs = make(map[string]string)
		}

		// If user provided a direct URL, pass it through; otherwise worker resolves
		downloadURL := item.URL

		// Enqueue directly without pre-resolution (worker handles it)
		resp, err := s.enqueueJob(ctx, item.Title, item.Artist, item.Album, downloadURL, item.Source, extIDs, userID)
		result := BatchJobResult{
			Title:  item.Title,
			Artist: item.Artist,
		}
		if err != nil {
			result.Error = err.Error()
			s.logger.Warn("batch item import failed",
				zap.String("batch_id", batchID),
				zap.String("title", item.Title),
				zap.String("artist", item.Artist),
				zap.Error(err),
			)
		} else if resp != nil {
			result.JobID = resp.JobID
			// On serverless (VERCEL=1), importSync completed the job immediately,
			// so mark it complete for batch progress tracking.
			if resp.DraftID != "" {
				result.Status = "complete"
			}
		}
		results = append(results, result)
	}

	// Store batch progress in Redis (persists across serverless invocations).
	if err := s.storeBatchProgress(ctx, batchID, results); err != nil {
		s.logger.Warn("failed to store batch progress", zap.String("batch_id", batchID), zap.Error(err))
	}

	return &BatchImportResponse{
		BatchID: batchID,
		Jobs:    results,
		Message: fmt.Sprintf("batch import initiated: %d tracks processed", len(items)),
	}, nil
}

// enqueueJob directly enqueues a job for the worker without pre-resolution.
// If url is empty, the worker will resolve the download URL during processing.
// On serverless (Vercel) no background worker runs, so fall back to sync import.
func (s *ImportService) enqueueJob(ctx context.Context, title, artist, album, url, source string, externalIDs map[string]string, userID string) (*ImportResponse, error) {
	jobID := uuid.New().String()
	job := &worker.Job{
		ID:     jobID,
		URL:    url, // If set, worker skips resolution
		Source: source,
		Title:  title,
		Artist: artist,
		Album:  album,
		UserID: userID,
	}

	// On serverless (Vercel) no background worker process runs and yt-dlp is unavailable.
	if isVercelServerless() {
		return nil, ErrServerlessAudioImportUnsupported
	}

	if s.importWorker != nil {
		if err := s.importWorker.Enqueue(ctx, job); err != nil {
			return nil, err
		}
		return &ImportResponse{
			JobID:   jobID,
			Message: "import job queued. check progress endpoint for status.",
		}, nil
	}

	return nil, fmt.Errorf("no import worker available; cannot import '%s - %s'", artist, title)
}

// Redis key prefix for batch progress (persists across serverless invocations).
const batchProgressKeyPrefix = "import:batch:"

// BatchProgressEntry holds batch results for Redis persistence.
type BatchProgressEntry struct {
	Results []BatchJobResult `json:"results"`
}

func (s *ImportService) storeBatchProgress(ctx context.Context, batchID string, results []BatchJobResult) error {
	if s.rdb == nil {
		return nil
	}
	data, err := json.Marshal(BatchProgressEntry{Results: results})
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, batchProgressKeyPrefix+batchID, data, 24*time.Hour).Err()
}

func (s *ImportService) GetBatchProgress(ctx context.Context, batchID string) (*BatchProgressResponse, error) {
	if s.rdb == nil {
		return nil, nil
	}

	data, err := s.rdb.Get(ctx, batchProgressKeyPrefix+batchID).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var entry BatchProgressEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, fmt.Errorf("parse batch progress: %w", err)
	}

	total := len(entry.Results)
	completed := 0
	failed := 0
	inProgress := 0

	for _, r := range entry.Results {
		if r.Status == "complete" {
			completed++
		} else if r.Error != "" {
			failed++
		} else if r.JobID != "" {
			// Check if this job is complete via per-job progress in Redis.
			pu, err := s.importWorker.GetProgress(ctx, r.JobID)
			if err != nil || pu == nil {
				inProgress++
			} else if pu.Status == worker.StatusComplete {
				completed++
			} else if pu.Status == worker.StatusFailed {
				failed++
			} else {
				inProgress++
			}
		} else {
			inProgress++
		}
	}

	progressPct := 0
	if total > 0 {
		progressPct = (completed + failed) * 100 / total
	}

	return &BatchProgressResponse{
		BatchID:     batchID,
		Total:       total,
		Completed:   completed,
		Failed:      failed,
		InProgress:  inProgress,
		ProgressPct: progressPct,
	}, nil
}
