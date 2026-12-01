package app

import (
	"context"
	"music/internal/common/middleware"
	ai "music/internal/modules/ai"
	"music/internal/modules/analytics"
	"music/internal/modules/auth"
	"music/internal/modules/cacheadmin"
	"music/internal/modules/catalog"
	"music/internal/modules/contribution"
	"music/internal/modules/covers"
	"music/internal/modules/creator"
	"music/internal/modules/dashboard"
	"music/internal/modules/features"
	"music/internal/modules/follow"
	"music/internal/modules/gamification"
	"music/internal/modules/health"
	"music/internal/modules/history"
	"music/internal/modules/importcmd"
	"music/internal/modules/ingestion"
	"music/internal/modules/library"
	"music/internal/modules/lyrics"
	"music/internal/modules/media"
	"music/internal/modules/moderation"
	"music/internal/modules/notification"
	"music/internal/modules/permissions"
	"music/internal/modules/player"
	"music/internal/modules/playlist"
	publicmedia "music/internal/modules/public/media"
	"music/internal/modules/queue"
	"music/internal/modules/reactions"
	"music/internal/modules/recommendation"
	"music/internal/modules/reputation"
	"music/internal/modules/search"
	"music/internal/modules/social"
	"music/internal/modules/subscription"
	"music/internal/modules/upload"
	"music/internal/modules/video"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func (a *App) RegisterRoutes(r *gin.Engine) {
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
	auth.RegisterRoutes(api, c.AuthHandler, c.AuthMW, c.AdminMW, c.RDB)

	// Phone+OTP auth endpoints (gated by AUTH_PHONE_OTP_ENABLED).
	if a.Config.Auth.PhoneOTPEnabled {
		auth.RegisterOTPRoutes(api, c.AuthHandler.WithOTPFlow(c.OTPFlow, trustedProxies(a.Config.Auth.TrustedProxies)))
	}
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

	catalog.RegisterPublicRoutes(api, catalogHandlers, c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 60))

	// Alias for frontend compatibility: /tracks → /catalog/tracks
	tracks := api.Group("/tracks")
	tracks.Use(c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 60))
	tracks.GET("", catalogHandlers.Track.ListPublic)
	tracks.GET("/random", catalogHandlers.Track.Random)
	tracks.GET("/:trackId", catalogHandlers.Track.Get)
	tracks.GET("/:trackId/credits", catalogHandlers.Track.Credits)
	tracks.GET("/:trackId/artists", catalogHandlers.Track.Artists)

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

	analytics.RegisterRoutes(api, c.AnalyticsHandler)
	analytics.RegisterAdminRoutes(api, c.AnalyticsHandler, c.AuthMW, c.AdminMW)
	notification.RegisterRoutes(api, c.NotificationHandler, c.AuthMW)
	moderation.RegisterRoutes(api, c.ModerationHandler, c.AuthMW, c.ModeratorMW)
	dashboard.RegisterAdminRoutes(api, c.DashboardHandler, c.AuthMW, c.AdminMW)
	contribution.RegisterRoutes(api, c.ContributionHandler, c.AuthMW, c.ModeratorMW, c.AdminMW)
	importcmd.RegisterAdminRoutes(api, c.ImportHandler, c.AuthMW, c.AdminMW)
	subscription.RegisterRoutes(api, c.SubscriptionHandler, c.AuthMW)

	player.RegisterPublicRoutes(api, c.PlayerHandler, c.AuthMW, c.OptionalAuthMW)
	player.RegisterAdminRoutes(api, c.PlayerHandler, c.AuthMW, c.AdminMW)

	if c.SearchHandler != nil {
		search.RegisterRoutes(api, c.SearchHandler, c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 60))

		// Alias for frontend compatibility: /catalog/search → /search
		catalogSearch := api.Group("/catalog")
		catalogSearch.Use(c.OptionalAuthMW, middleware.RateLimitOptional(c.RDB, 60))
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
	social.RegisterRoutes(api, c.SocialHandler, c.AuthMW)
	ai.RegisterRoutes(api, c.AIHandler, c.AuthMW)

	cacheadmin.RegisterAdminRoutes(api, c.CacheAdminHandler, c.AuthMW, c.AdminMW)

	video.RegisterRoutes(api, c.VideoHandler, c.AuthMW, c.AdminMW)
	video.RegisterInternalRoutes(api, c.VideoHandler, c.MLServiceHMACMW)

	// Start periodic enrichment for all tracks (runs every 6 hours)
	if c.EnrichHandler != nil {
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
