package app

import (
	"context"
	"fmt"

	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/mmk31585/music-backend/internal/config"
	"github.com/mmk31585/music-backend/internal/platform/cache"
	"github.com/mmk31585/music-backend/internal/platform/database"
	"github.com/mmk31585/music-backend/internal/platform/events"
	"github.com/mmk31585/music-backend/internal/platform/logger"
	"github.com/redis/go-redis/v9"

	"go.uber.org/zap"
)

// Bootstrap creates the App with all core dependencies (config, logger, DB, Redis,
// validator, event bus) but does NOT create the Gin engine or register routes.
//
// Route registration and HTTP server creation are handled by main.go, ensuring
// routes are registered exactly once and middleware choices are explicit at the
// call site.
func Bootstrap(ctx context.Context) (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	log, err := logger.New(cfg.App.Env, cfg.Log.Level, cfg.Log.Dir)
	if err != nil {
		return nil, fmt.Errorf("init logger: %w", err)
	}
	// Set the global logger so zap.L() and all packages that use it
	// (enrichment, import, etc.) get the configured logger instead of the nop default.
	_ = zap.ReplaceGlobals(log)

	if cfg.Postgres.AutoMigrate && cfg.Postgres.UnpooledURL != "" {
		if err := database.RunMigrations(cfg.Postgres.UnpooledURL); err != nil {
			return nil, fmt.Errorf("run migrations: %w", err)
		}
		log.Info("database migrations up to date")
	}

	db, err := database.NewPostgres(ctx, cfg.Postgres.URL)
	if err != nil {
		return nil, fmt.Errorf("init postgres: %w", err)
	}

	var redisClient *redis.Client
	redisClient, err = cache.NewRedis(ctx, cache.RedisConfig{
		Addr:         cfg.Redis.Addr,
		Username:     cfg.Redis.Username,
		Password:     cfg.Redis.Password,
		DB:           cfg.Redis.DB,
		TLSConfig:    cfg.Redis.TLSConfig,
		DialTimeout:  cfg.Redis.DialTimeout,
		MaxRetries:   cfg.Redis.MaxRetries,
		MinIdleConns: 0,
	})
	if err != nil {
		log.Warn("redis unavailable, continuing without cache", zap.Error(err))
	}

	v := validator.New()

	eventBus := events.NewBus(log)

	appCtx, appCancel := context.WithCancel(context.Background())

	return &App{
		Config:    cfg,
		Logger:    log,
		DB:        db,
		Redis:     redisClient,
		Validator: v,
		Events:    eventBus,
		ctx:       appCtx,
		cancel:    appCancel,
	}, nil
}
