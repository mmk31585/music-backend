package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	_ "github.com/mmk31585/music-backend/docs"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/app"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/mmk31585/music-backend/internal/platform/sentry"
	"github.com/mmk31585/music-backend/internal/platform/tracing"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	otelgin "go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.uber.org/zap"
)

// @title           Music Application API
// @version         1.0
// @description     This is the API server for the Music Streaming Application.
// @host            localhost:8080
// @BasePath        /api/v1

// @securityDefinitions.apikey Bearer
// @in header
// @name Authorization
// @description Type "Bearer " followed by your token

func main() {
	defer func() {
		if r := recover(); r != nil {
			// Log the panic to stderr so Vercel capture the stack trace
			// even when structured logging is not yet configured.
			_, _ = fmt.Fprintf(os.Stderr, "[PANIC] %v\n%s\n", r, debug.Stack())
			os.Exit(2)
		}
	}()

	ctx := context.Background()

	application, err := app.Bootstrap(ctx)
	if err != nil {
		panic(err)
	}

	log := application.Logger

	// ── OpenTelemetry Tracing ──────────────────────────────────────
	otelShutdown, err := tracing.Init(ctx, tracing.Config{
		ServiceName: "music-api",
		Environment: application.Config.App.Env,
	})
	if err != nil {
		log.Fatal("failed to init tracing", zap.Error(err))
	}
	defer otelShutdown()

	// ── Sentry Error Tracking ──────────────────────────────────────
	if application.Config.Sentry.DSN != "" {
		if err := sentry.Init(application.Config.Sentry.DSN, application.Config.App.Env); err != nil {
			log.Fatal("failed to init sentry", zap.Error(err))
		}
		defer sentry.Flush()
		log.Info("sentry initialized")
	}

	// ── Router setup (exactly once, all middleware explicit) ──
	// Release mode on serverless: disables debug info in error responses.
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	if err := router.SetTrustedProxies(application.Config.Auth.TrustedProxies); err != nil {
		log.Warn("failed to set gin trusted proxies", zap.Error(err))
	}
	router.MaxMultipartMemory = 100 << 20 // 100 MB
	router.Use(
		middleware.RequestIDGin(),
		middleware.SecurityHeaders(),
		middleware.CORS(application.Config.CORS.AllowedOrigins, log),
		middleware.OIDCTokenMiddleware(),
		middleware.GinRequestID(),
		middleware.BodyLimit(100*1024*1024),
		otelgin.Middleware("music-api"),
		// Never log /ws query strings (bearer token leaks into access logs).
		middleware.GinZapLogger(log, "/api/v1/ws"),
		middleware.GinZapRecovery(log),
		middleware.Sentry(),
		middleware.MaxBodySize(100<<20), // 100 MB global ingress limit (music uploads can exceed 10 MB)
	)

	// Lightweight health check that touches neither Redis nor the DB,
	// so startup and cold starts are never blocked by network checks.
	router.GET("/healthz", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// Serve uploaded media from local storage
	// (handled inside RegisterRoutes via RegisterMediaRoutes)

	// Register swagger endpoint
	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// Register all application routes (exactly one call)
	application.RegisterRoutes(router)

	// Serve uploaded media from local storage (GET/PUT /uploads/*filepath).
	// For local driver, this serves files directly from disk. For S3 driver
	// on serverless, it returns a configuration error.
	app.RegisterMediaRoutes(router, application.Config.Storage.Local.BaseDir)

	application.Router = router
	application.HTTPServer = application.NewHTTPServer()

	go func() {
		log.Info("starting server",
			zap.String("addr", application.HTTPServer.Addr),
			zap.String("env", application.Config.App.Env),
		)

		if err := application.HTTPServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("server failed", zap.Error(err))
		}
	}()

	// ── Background workers (import, notifications, etc.) ──
	// On serverless (VERCEL=1) never start in-process workers — the API should
	// only serve requests. Otherwise honor RUN_BACKGROUND_WORKERS so a dedicated
	// worker container doesn't run every job twice.
	runWorkers := application.Config.App.RunBackgroundWorkers && os.Getenv("VERCEL") != "1"

	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	defer cancelWorkers()

	var workerContainer *app.WorkerContainer
	if runWorkers {
		workerContainer = app.NewWorkerContainer(application)
		go func() {
			log.Info("starting background workers",
				zap.String("env", application.Config.App.Env),
			)
			if err := workerContainer.Run(workerCtx); err != nil && err != context.Canceled {
				log.Fatal("background workers failed", zap.Error(err))
			}
		}()
	} else {
		log.Info("in-process background workers disabled; expecting a dedicated worker container")
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Info("shutdown signal received")

	// Cancel workers first so they stop accepting jobs
	cancelWorkers()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), application.Config.App.ShutdownTimeout)
	defer cancel()

	if workerContainer != nil {
		if err := workerContainer.Shutdown(shutdownCtx); err != nil {
			log.Error("worker shutdown failed", zap.Error(err))
		}
	}

	if err := application.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", zap.Error(err))
	}

	log.Info("server stopped")
	time.Sleep(100 * time.Millisecond)
}
