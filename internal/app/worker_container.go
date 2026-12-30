package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	catalogTrack "github.com/mmk31585/music-backend/internal/modules/catalog/track"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/acquisition"
	"github.com/mmk31585/music-backend/internal/modules/importcmd/worker"
	"github.com/mmk31585/music-backend/internal/modules/ingestion"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	"github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/mmk31585/music-backend/internal/workers/account_deletion"
	"github.com/mmk31585/music-backend/internal/workers/analytics"
	"github.com/mmk31585/music-backend/internal/workers/analytics_retention"
	"github.com/mmk31585/music-backend/internal/workers/cleanup"
	"github.com/mmk31585/music-backend/internal/workers/recommendation"
	"go.uber.org/zap"
)

type BackgroundWorker interface {
	Run(ctx context.Context) error
	Name() string
}

type WorkerContainer struct {
	App *App

	AccountDeletionWorker    BackgroundWorker
	AnalyticsWorker          BackgroundWorker
	AnalyticsRetentionWorker BackgroundWorker
	RecommendationWorker     BackgroundWorker
	CleanupWorker            BackgroundWorker
	ImportWorker             BackgroundWorker

	workers []BackgroundWorker
}

func NewWorkerContainer(a *App) *WorkerContainer {
	c := &WorkerContainer{
		App: a,
	}

	c.buildWorkers()

	return c
}

func (c *WorkerContainer) buildWorkers() {
	c.AnalyticsWorker = analytics.NewWorker(c.App.DB, c.App.Logger)
	c.RecommendationWorker = recommendation.NewWorker(c.App.DB, c.App.Logger)
	c.CleanupWorker = cleanup.NewWorker(c.App.DB, c.App.Logger)
	c.AnalyticsRetentionWorker = analytics_retention.NewWorker(
		c.App.DB,
		c.App.Logger,
		c.App.Config.Analytics.RetentionDays,
	)

	proxy := os.Getenv("IMPORT_PROXY")
	downloadDir := os.Getenv("IMPORT_DOWNLOAD_DIR")
	if downloadDir == "" {
		downloadDir = filepath.Join(os.TempDir(), "music-imports")
	}

	dlSvc := worker.NewDownloadService(proxy)
	acqSvc := acquisition.NewService(c.App.Logger, proxy)

	sqlDB := stdlib.OpenDBFromPool(c.App.DB)
	sqlxDB := sqlx.NewDb(sqlDB, "pgx")

	c.AccountDeletionWorker = account_deletion.NewWorker(sqlDB, c.App.Logger)

	ingestionRepo := ingestion.NewRepository(sqlxDB)

	trackRepo := catalogTrack.NewRepository(sqlxDB)
	trackSvc := catalogTrack.NewService(trackRepo)

	enrichCfg := enrichment.DefaultConfig()
	enrichCfg.LastFM.APIKey = c.App.Config.Enrichment.LastFmAPIKey
	enrichCfg.Spotify.ClientID = c.App.Config.Enrichment.SpotifyClientID
	enrichCfg.Spotify.ClientSecret = c.App.Config.Enrichment.SpotifyClientSecret

	mbClient := enrichment.NewMusicBrainzClient(enrichCfg.MusicBrainz)
	lfmClient := enrichment.NewLastFMClient(enrichCfg.LastFM)
	spotClient := enrichment.NewSpotifyClient(enrichCfg.Spotify, c.App.Logger)
	lrcClient := enrichment.NewLRCLibClient()
	enricher := enrichment.NewEnricher(mbClient, lfmClient, spotClient, lrcClient, c.App.Logger)

	storageClient, err := storage.New(c.App.ctx, storage.Config{
		Driver: c.App.Config.Storage.Driver,
		Local: storage.LocalConfig{
			BaseDir: c.App.Config.Storage.Local.BaseDir,
			BaseURL: c.App.Config.Storage.Local.BaseURL,
		},
		S3: storage.S3Config{
			Bucket:          c.App.Config.Storage.S3.Bucket,
			Region:          c.App.Config.Storage.S3.Region,
			Endpoint:        c.App.Config.Storage.S3.Endpoint,
			AccessKeyID:     c.App.Config.Storage.S3.AccessKeyID,
			SecretAccessKey: c.App.Config.Storage.S3.SecretAccessKey,
			RoleARN:         c.App.Config.Storage.S3.RoleARN,
			AccountID:       c.App.Config.Storage.S3.AccountID,
			PublicBaseURL:   c.App.Config.Storage.S3.PublicBaseURL,
			UsePathStyle:    c.App.Config.Storage.S3.UsePathStyle,
			PresignURLs:     c.App.Config.Storage.S3.PresignURLs,
			PresignTTL:      c.App.Config.Storage.S3.PresignTTL,
		},
	})
	if err != nil {
		c.App.Logger.Fatal("failed to create storage for worker", zap.Error(err))
	}

	ingestionSvc := ingestion.NewService(storageClient, ingestionRepo, enricher, trackSvc, c.App.Logger)

	c.ImportWorker = worker.NewImportWorker(
		c.App.Logger,
		c.App.Redis,
		dlSvc,
		ingestionSvc,
		acqSvc,
		downloadDir,
	)

	c.workers = []BackgroundWorker{
		c.AccountDeletionWorker,
		c.AnalyticsWorker,
		c.AnalyticsRetentionWorker,
		c.RecommendationWorker,
		c.CleanupWorker,
		c.ImportWorker,
	}
}

func (c *WorkerContainer) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	errCh := make(chan error, len(c.workers))

	for _, worker := range c.workers {
		if worker == nil {
			continue
		}

		wg.Add(1)

		go func(w BackgroundWorker) {
			defer wg.Done()

			if err := w.Run(ctx); err != nil && err != context.Canceled {
				c.App.Logger.Error("worker failed", zap.String("name", w.Name()), zap.Error(err))
				errCh <- err
			}
		}(worker)
	}

	select {
	case <-ctx.Done():
		wg.Wait()
		return ctx.Err()
	case err := <-errCh:
		return err
	}
}

func (c *WorkerContainer) Shutdown(ctx context.Context) error {
	c.App.Logger.Info("worker container shutdown: cancelling contexts")

	// Cancel the app context to signal all workers to stop
	if c.App.cancel != nil {
		c.App.cancel()
	}

	// Wait for all workers with timeout
	done := make(chan struct{})
	go func() {
		c.App.backgroundWg.Wait()
		close(done)
	}()

	select {
	case <-done:
		c.App.Logger.Info("worker container: all workers shut down gracefully")
	case <-ctx.Done():
		c.App.Logger.Warn("worker container: timeout waiting for workers", zap.Error(ctx.Err()))
	}

	// Close infrastructure
	if c.App.DB != nil {
		c.App.DB.Close()
	}
	if c.App.Redis != nil {
		_ = c.App.Redis.Close()
	}
	if c.App.Logger != nil {
		_ = c.App.Logger.Sync()
	}

	return nil
}
