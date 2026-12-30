package app

import (
	"context"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/mmk31585/music-backend/internal/modules/ai"
	"github.com/mmk31585/music-backend/internal/modules/analytics"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/modules/browse"
	"github.com/mmk31585/music-backend/internal/modules/cacheadmin"
	"github.com/mmk31585/music-backend/internal/modules/catalog"
	"github.com/mmk31585/music-backend/internal/modules/contribution"
	"github.com/mmk31585/music-backend/internal/modules/covers"
	"github.com/mmk31585/music-backend/internal/modules/creator"
	"github.com/mmk31585/music-backend/internal/modules/dashboard"
	"github.com/mmk31585/music-backend/internal/modules/features"
	"github.com/mmk31585/music-backend/internal/modules/follow"
	"github.com/mmk31585/music-backend/internal/modules/gamification"
	"github.com/mmk31585/music-backend/internal/modules/health"
	"github.com/mmk31585/music-backend/internal/modules/history"
	"github.com/mmk31585/music-backend/internal/modules/home"
	"github.com/mmk31585/music-backend/internal/modules/importcmd"
	"github.com/mmk31585/music-backend/internal/modules/ingestion"
	"github.com/mmk31585/music-backend/internal/modules/library"
	"github.com/mmk31585/music-backend/internal/modules/lyrics"
	"github.com/mmk31585/music-backend/internal/modules/media"
	"github.com/mmk31585/music-backend/internal/modules/moderation"
	"github.com/mmk31585/music-backend/internal/modules/notification"
	"github.com/mmk31585/music-backend/internal/modules/permissions"
	"github.com/mmk31585/music-backend/internal/modules/player"
	"github.com/mmk31585/music-backend/internal/modules/playlist"
	publicmedia "github.com/mmk31585/music-backend/internal/modules/public/media"
	"github.com/mmk31585/music-backend/internal/modules/queue"
	"github.com/mmk31585/music-backend/internal/modules/reactions"
	"github.com/mmk31585/music-backend/internal/modules/realtime"
	"github.com/mmk31585/music-backend/internal/modules/recommendation"
	"github.com/mmk31585/music-backend/internal/modules/reporting"
	"github.com/mmk31585/music-backend/internal/modules/reputation"
	"github.com/mmk31585/music-backend/internal/modules/search"
	"github.com/mmk31585/music-backend/internal/modules/social"
	"github.com/mmk31585/music-backend/internal/modules/subscription"
	"github.com/mmk31585/music-backend/internal/modules/upload"
	"github.com/mmk31585/music-backend/internal/modules/video"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func (a *App) RegisterRoutes(r *gin.Engine) {
	// Root & lightweight health check (avoids Gin 404 stack traces on Vercel previews)
	r.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"service": "muse-api",
			"status":  "ok",
			"health":  "/api/v1/health",
		})
	})
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := r.Group("/api/v1")
	api.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	api.GET("/metrics", gin.WrapH(promhttp.Handler()))
	api.GET("/favicon.ico", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	c := NewContainer(a)

	health.RegisterRoutes(api, c.HealthHandler)
	features.RegisterRoutes(api, c.FeaturesHandler)

	// Public media (no auth) — cover images and audio previews for guests
	public := api.Group("/public")
	publicmedia.RegisterPublicRoutes(public, c.PublicMediaHandler, c.RDB)
	dashboard.RegisterRoutes(api, c.DashboardHandler)
	c.AuthHandler.WithOTPFlow(c.OTPFlow, trustedProxies(a.Config.Auth.TrustedProxies))
	auth.RegisterRoutes(api, c.AuthHandler, c.AuthMW, c.AdminMW, c.RDB, c.OptionalAuthMW)

	// Phone+OTP auth endpoints.
	auth.RegisterOTPRoutes(api, c.AuthHandler, c.RDB)

	permissions.RegisterRoutes(api, c.PermissionHandler, c.AuthMW, c.AdminMW, c.PermissionService)
	reputation.RegisterRoutes(api, c.ReputationHandler, c.AuthMW)
	upload.RegisterRoutes(api, c.UploadHandler, c.AuthMW, c.PermissionService)

	media.RegisterAdminRoutes(api, c.MediaHandler, c.AuthMW, c.AdminMW)

	ingestion.RegisterAdminRoutes(api, c.IngestionHandler, c.AuthMW, c.AdminMW)

	catalogHandlers := catalog.Handlers{
		Artist: c.ArtistHandler,
		Album:  c.AlbumHandler,
		Genre:  c.GenreHandler,
		Track:  c.TrackHandler,
		Stats:  c.StatsHandler,
		Enrich: c.EnrichHandler,
	}

	catalog.RegisterPublicRoutes(api, catalogHandlers, c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 180), middleware.CacheControl(60*time.Second))
	browse.RegisterRoutes(api, c.BrowseHandler, c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 180), middleware.CacheControl(60*time.Second))

	// Alias for frontend compatibility: /tracks → /catalog/tracks
	tracks := api.Group("/tracks")
	tracks.Use(c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 180))
	tracks.GET("", catalogHandlers.Track.ListPublic)
	tracks.GET("/random", catalogHandlers.Track.Random)
	tracks.GET("/:trackId", catalogHandlers.Track.Get)
	tracks.GET("/:trackId/credits", catalogHandlers.Track.Credits)
	tracks.GET("/:trackId/artists", catalogHandlers.Track.Artists)

	home.RegisterRoutes(tracks, c.HomeHandler, a.Validator)
	home.RegisterHomeRoutes(api, c.HomeHandler, c.OptionalAuthMW)
	home.RegisterAdminRoutes(api, c.FeaturedHandler, c.AuthMW, c.AdminMW)
	home.RegisterPlaybackRoutes(api, c.PlaybackHandler, c.OptionalAuthMW)

	catalog.RegisterAdminRoutes(api, catalogHandlers, c.AuthMW, c.AdminMW)

	lyrics.RegisterRoutes(api, c.LyricsHandler, c.AuthMW, c.AdminMW)
	lyrics.RegisterInternalRoutes(api, c.LyricsHandler, c.MLServiceHMACMW)

	covers.RegisterInternalRoutes(api, c.CoverHandler, c.MLServiceHMACMW)

	playlist.RegisterRoutes(api, c.PlaylistHandler, c.AuthMW, c.OptionalAuthMW)
	library.RegisterRoutes(api, c.LibraryHandler, c.AuthMW)
	queue.RegisterRoutes(api, c.QueueHandler, c.AuthMW)
	follow.RegisterRoutes(api, c.FollowHandler, c.AuthMW)
	recommendation.RegisterRoutes(api, c.RecommendationHandler, c.OnboardingHandler, c.AuthMW)
	history.RegisterRoutes(api, c.HistoryHandler, c.AuthMW)

	analytics.RegisterRoutes(api, c.AnalyticsHandler,
		middleware.BodyLimit(8*1024),
		middleware.RateLimitOptional(c.RDB, 90),
	)
	analytics.RegisterAdminRoutes(api, c.AnalyticsHandler, c.AuthMW, c.AdminMW)
	notification.RegisterRoutes(api, c.NotificationHandler, c.AuthMW)
	moderation.RegisterRoutes(api, c.ModerationHandler, c.AuthMW, c.ModeratorMW)
	reporting.RegisterRoutes(api, c.ReportingHandler, c.AuthMW, c.AdminMW, c.RDB)
	dashboard.RegisterAdminRoutes(api, c.DashboardHandler, c.AuthMW, c.AdminMW)
	contribution.RegisterRoutes(api, c.ContributionHandler, c.AuthMW, c.ModeratorMW, c.AdminMW)
	importcmd.RegisterAdminRoutes(api, c.ImportHandler, c.AuthMW, c.AdminMW)
	subscription.RegisterRoutes(api, c.SubscriptionHandler, c.AuthMW)

	player.RegisterPublicRoutes(api, c.PlayerHandler, c.AuthMW, c.OptionalAuthMW)
	player.RegisterAdminRoutes(api, c.PlayerHandler, c.AuthMW, c.AdminMW)

	if c.SearchHandler != nil {
		search.RegisterRoutes(api, c.SearchHandler, c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 180))

		// Alias for frontend compatibility: /catalog/search → /search
		catalogSearch := api.Group("/catalog")
		catalogSearch.Use(c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 180))
		catalogSearch.GET("/search", c.SearchHandler.Search)
	}

	// NewTokenManager for legacy code cleanup (kept for future reference)
	// tokenManager := auth.NewTokenManager(
	//	a.Config.Auth.JWTAccessSecret,
	//	a.Config.Auth.JWTRefreshSecret,
	//	a.Config.Auth.AccessTTL,
	//	a.Config.Auth.RefreshTTL,
	//)

	// POST /ws/ticket — authenticated user gets a single-use WS ticket (Redis GETDEL).
	// Ticket TTL: 60 seconds. Origin checked by hub's upgrader.
	api.POST("/ws/ticket", c.AuthMW, func(ctx *gin.Context) {
		userIDStr := auth.UserIDFromContext(ctx)
		if userIDStr == "" {
			ctx.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		ticket := uuid.NewString()
		key := "ws:ticket:" + ticket

		// Store userID with 60s TTL
		if err := c.RDB.Set(ctx.Request.Context(), key, userIDStr, 60*time.Second).Err(); err != nil {
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create ticket"})
			return
		}

		ctx.JSON(http.StatusOK, gin.H{"ticket": ticket})
	})

	// GET /ws — consume single-use ticket from Redis (GETDEL), upgrade to WS.
	api.GET("/ws", func(ctx *gin.Context) {
		ticket := ctx.Query("ticket")
		if ticket == "" {
			ctx.JSON(http.StatusUnauthorized, gin.H{"error": "missing ticket"})
			return
		}

		key := "ws:ticket:" + ticket

		// GETDEL: atomic consume — ticket invalid after first use
		userIDStr, err := c.RDB.GetDel(ctx.Request.Context(), key).Result()
		if err != nil {
			ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired ticket"})
			return
		}

		userID, err := uuid.Parse(userIDStr)
		if err != nil {
			ctx.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user id in ticket"})
			return
		}

		c.WSHub.HandleWebSocket(ctx.Writer, ctx.Request, userID)
	})

	reactions.RegisterRoutes(api, c.ReactionsHandler, c.AuthMW)
	gamification.RegisterRoutes(api, c.GamificationHandler, c.AuthMW, c.AdminMW)
	creator.RegisterRoutes(api, c.CreatorHandler, c.AuthMW)
	social.RegisterRoutes(api, c.SocialHandler, c.AuthMW, c.OptionalAuthMW)
	ai.RegisterRoutes(api, c.AIHandler, c.AuthMW)

	realtime.RegisterRoutes(api, c.RealtimeHandler, c.AuthMW, c.RealtimeTicketSvc, c.RealtimeWSHandler)

	cacheadmin.RegisterAdminRoutes(api, c.CacheAdminHandler, c.AuthMW, c.AdminMW)

	video.RegisterRoutes(api, c.VideoHandler, c.AuthMW, c.AdminMW, c.OptionalAuthMW)
	video.RegisterInternalRoutes(api, c.VideoHandler, c.MLServiceHMACMW)

	// Start periodic enrichment only when background workers are enabled on this process
	// (never on Vercel serverless or dedicated HTTP-only API containers).
	if c.EnrichHandler != nil && a.Config.App.RunBackgroundWorkers && os.Getenv("VERCEL") != "1" {
		enrichCtx := c.enrichCtx
		go func() {
			defer c.enrichDone()
			c.startPeriodicEnrichment(enrichCtx)
		}()
	}

	// Register media file serving routes is handled in cmd/api/main.go
	// (RegisterMediaRoutes registers GET/PUT on /uploads/*filepath).
}

// trustedProxies parses CIDR strings into []*net.IPNet. Invalid entries are skipped.
func trustedProxies(cidrs []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, ipnet, err := net.ParseCIDR(c)
		if err != nil {
			continue
		}
		out = append(out, ipnet)
	}
	return out
}

// startPeriodicEnrichment runs enrichment on a 6-hour loop until the context is cancelled.
func (c *Container) startPeriodicEnrichment(ctx context.Context) {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	// Run once at startup (non-blocking)
	c.EnrichHandler.EnrichAllBackground(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.EnrichHandler.EnrichAllBackground(ctx)
		}
	}
}
