package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/mmk31585/music-backend/internal/config"
	"github.com/mmk31585/music-backend/internal/modules/ai"
	"github.com/mmk31585/music-backend/internal/modules/analytics"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/modules/auth/otp"
	"github.com/mmk31585/music-backend/internal/modules/browse"
	"github.com/mmk31585/music-backend/internal/modules/cacheadmin"
	"github.com/mmk31585/music-backend/internal/modules/catalog"
	"github.com/mmk31585/music-backend/internal/modules/catalog/album"
	"github.com/mmk31585/music-backend/internal/modules/catalog/artist"
	"github.com/mmk31585/music-backend/internal/modules/catalog/genre"
	"github.com/mmk31585/music-backend/internal/modules/catalog/stats"
	"github.com/mmk31585/music-backend/internal/modules/catalog/track"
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
	"github.com/mmk31585/music-backend/internal/modules/importcmd/acquisition"
	importsearch "github.com/mmk31585/music-backend/internal/modules/importcmd/search"
	importworker "github.com/mmk31585/music-backend/internal/modules/importcmd/worker"
	"github.com/mmk31585/music-backend/internal/modules/ingestion"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	"github.com/mmk31585/music-backend/internal/modules/ingestion/finalization"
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
	"github.com/mmk31585/music-backend/internal/platform/events"
	"github.com/mmk31585/music-backend/internal/platform/sms"
	smsfake "github.com/mmk31585/music-backend/internal/platform/sms/fake"
	smskavenegar "github.com/mmk31585/music-backend/internal/platform/sms/kavenegar"
	"github.com/mmk31585/music-backend/internal/platform/sms/limiter"
	"github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/mmk31585/music-backend/internal/platform/streaming"
	"github.com/mmk31585/music-backend/internal/platform/ws"
	opensearch "github.com/opensearch-project/opensearch-go"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type Container struct {
	SQLX  *sqlx.DB
	Bus   *events.Bus
	RDB   *redis.Client
	WSHub *ws.Hub

	Config *config.Config

	PresenceManager *ws.PresenceManager

	enrichCtx  context.Context
	enrichDone context.CancelFunc

	Storage storage.Storage

	AuthMW         gin.HandlerFunc
	OptionalAuthMW gin.HandlerFunc
	AdminMW        gin.HandlerFunc
	ModeratorMW    gin.HandlerFunc
	TokenManager   *auth.TokenManager

	StreamLimiter *streaming.Limiter

	HealthHandler   *health.Handler
	FeaturesHandler *features.Handler

	AuthService      *auth.Service
	AuthHandler      *auth.Handler
	LifecycleService *auth.LifecycleService
	OTPFlow          *otp.OTPFlowService

	// SMSProvider is the provider used by the OTP flow (fake in dev/tests,
	// kavenegar in production). Exposed for integration-test access to codes.
	SMSProvider sms.Provider

	PermissionService *permissions.Service
	PermissionHandler *permissions.Handler

	ReputationService *reputation.Service
	ReputationHandler *reputation.Handler

	UploadService *upload.Service
	UploadHandler *upload.Handler

	MediaService *media.Service
	MediaHandler *media.Handler

	PublicMediaService *publicmedia.Service
	PublicMediaHandler *publicmedia.Handler

	ArtistService *artist.Service
	ArtistHandler *artist.Handler

	AlbumService *album.Service
	AlbumHandler *album.Handler

	GenreService *genre.Service
	GenreHandler *genre.Handler

	StatsHandler *stats.Handler

	BrowseService *browse.Service
	BrowseHandler *browse.Handler

	TrackService *track.Service
	TrackHandler *track.Handler

	HomeService *home.Service
	HomeHandler *home.Handler

	FeaturedService *home.Service
	FeaturedHandler *home.Handler

	PlaybackService *home.Service
	PlaybackHandler *home.Handler

	LyricsService *lyrics.Service
	LyricsHandler *lyrics.Handler

	PlaylistService *playlist.Service
	PlaylistHandler *playlist.Handler

	LibraryService *library.Service
	LibraryHandler *library.Handler

	QueueService *queue.Service
	QueueHandler *queue.Handler

	FollowService *follow.Service
	FollowHandler *follow.Handler

	RecommendationService recommendation.Service
	RecommendationHandler *recommendation.Handler

	TasteProfileService       *recommendation.TasteProfileService
	ProfileEventHandler       *recommendation.ProfileEventHandler
	OnboardingHandler         *recommendation.OnboardingHandler
	HomeFeedService           *recommendation.HomeFeedService
	HomeRecommendationService *recommendation.HomeRecommendationService
	DiscoverWeeklyService     *recommendation.DiscoverWeeklyService
	ListeningStatsService     *recommendation.ListeningStatsService

	HistoryService *history.Service
	HistoryHandler *history.Handler

	AnalyticsService *analytics.Service
	AnalyticsHandler *analytics.Handler

	NotificationService *notification.Service
	NotificationHandler *notification.Handler

	ModerationService *moderation.Service
	ModerationHandler *moderation.Handler

	ReportingService *reporting.Service
	ReportingHandler *reporting.Handler

	SubscriptionService *subscription.Service
	SubscriptionHandler *subscription.Handler

	PlayerService *player.Service
	PlayerHandler *player.Handler

	IngestionService      *ingestion.Service
	IngestionHandler      *ingestion.Handler
	IngestionFinalization *finalization.Service

	SearchService *search.Service
	SearchHandler *search.Handler

	SocialService      *social.Service
	SocialHandler      *social.Handler
	SocialQueueEngine  *social.QueueEngine
	SocialStageManager *social.StageManager

	ReactionsService *reactions.Service
	ReactionsHandler *reactions.Handler

	GamificationService      *gamification.Service
	GamificationHandler      *gamification.Handler
	GamificationEventHandler *gamification.EventHandler

	CreatorService *creator.Service
	CreatorHandler *creator.Handler

	DashboardHandler *dashboard.Handler

	ContributionHandler *contribution.Handler

	ImportService      *importcmd.Service
	ImportHandler      *importcmd.Handler
	ImportSvc          *importcmd.ImportService
	ImportSearch       *importsearch.Service
	ImportAcquisition  *acquisition.Service
	ImportWorker       *importworker.ImportWorker
	ImportArtistSearch *importcmd.ArtistSearcher

	VideoService      *video.Service
	VideoHandler      *video.Handler
	VideoEventHandler *video.EventHandler

	AIHandler *ai.Handler

	RealtimeTicketSvc *realtime.TicketService
	RealtimePresence  *realtime.PresenceManager
	RealtimeService   *realtime.Service
	RealtimeHandler   *realtime.Handler
	RealtimeWSHandler *realtime.WSHandler

	CacheAdminHandler *cacheadmin.Handler

	MLServiceClient  *lyrics.MLServiceClient
	MLServiceHMACMW  gin.HandlerFunc
	OpenRouterClient *lyrics.OpenRouterClient

	CoverHandler *covers.Handler

	Enricher      *enrichment.Enricher
	LastFMClient  enrichment.LastFMClient
	SpotifyClient enrichment.SpotifyClient
	EnrichHandler *catalog.EnrichHandler
}

func NewContainer(a *App) *Container {
	sqlDB := stdlib.OpenDBFromPool(a.DB)
	sqlxDB := sqlx.NewDb(sqlDB, "pgx")

	logger := zap.L()
	bus := events.NewBus(logger)

	c := &Container{
		SQLX: sqlxDB,
		Bus:  bus,
		RDB:  a.Redis,
		// Lifecycle: derive from the app's cancellable context
		enrichCtx:  a.AddBackground(),
		enrichDone: a.BackgroundDone,

		Config: a.Config,
	}

	c.buildHealth(a)
	c.buildStorage(a)
	c.buildAuth(a)
	c.buildPermissions(a)
	c.buildReputation()
	c.buildUpload()
	c.buildMedia(a)
	c.buildPublicMedia(a)
	c.buildCatalog()
	c.buildBrowse()
	c.buildHome(a)
	c.buildFeatured(a)
	c.buildPlayback(a)
	c.buildLyrics(a)
	c.buildCovers(a)
	c.buildPlaylist()
	c.buildLibrary()
	c.buildQueue()
	c.buildFollow()
	c.buildRecommendation(a)
	c.buildRadio(a)
	c.buildHistory()
	c.buildTasteProfile(a)
	c.buildHomeFeed(a)
	c.buildAnalytics()
	c.buildNotification()
	c.buildSubscription()
	c.buildPlayer(a)
	c.buildIngestion(a)
	c.buildEnrich()
	c.buildSearch(a)
	c.buildSocial(a)
	c.buildModeration()
	c.buildReporting()
	c.buildReactions()
	c.buildGamification()
	c.buildCreator()
	c.buildDashboard()
	c.buildContribution()
	c.buildImport()
	c.buildAI(a)
	c.buildRealtime(a)
	c.buildCacheadmin()
	c.buildVideo()
	c.buildFeatures(a)
	c.subscribeEvents()

	// Wire the transactional outbox store into the event bus for durable,
	// at-least-once event delivery. The relay runs every 5 seconds, but only
	// outside of serverless (Vercel) — each function instance would otherwise
	// run its own relay and compete on the tiny connection pool.
	outboxStore := events.NewSQLOutboxStore(sqlxDB)
	if os.Getenv("VERCEL") != "1" {
		bus.SetOutboxStore(outboxStore, 5*time.Second)
	}

	return c
}

func (c *Container) buildHealth(a *App) {
	c.HealthHandler = health.NewHandler(a.DB, a.Redis)
}

func (c *Container) buildFeatures(a *App) {
	c.FeaturesHandler = features.NewHandler(a.Config.Features)
}

func (c *Container) buildStorage(a *App) {
	storageClient, err := storage.New(a.ctx, storage.Config{
		Driver: a.Config.Storage.Driver,
		Local: storage.LocalConfig{
			BaseDir: a.Config.Storage.Local.BaseDir,
			BaseURL: a.Config.Storage.Local.BaseURL,
		},
		S3: storage.S3Config{
			Bucket:          a.Config.Storage.S3.Bucket,
			Region:          a.Config.Storage.S3.Region,
			Endpoint:        a.Config.Storage.S3.Endpoint,
			AccessKeyID:     a.Config.Storage.S3.AccessKeyID,
			SecretAccessKey: a.Config.Storage.S3.SecretAccessKey,
			RoleARN:         a.Config.Storage.S3.RoleARN,
			AccountID:       a.Config.Storage.S3.AccountID,
			PublicBaseURL:   a.Config.Storage.S3.PublicBaseURL,
			UsePathStyle:    a.Config.Storage.S3.UsePathStyle,
			PresignURLs:     a.Config.Storage.S3.PresignURLs,
			PresignTTL:      a.Config.Storage.S3.PresignTTL,
		},
	})
	if err != nil {
		panic(err)
	}

	c.Storage = storageClient
}

func (c *Container) buildAuth(a *App) {
	tokenManager := auth.NewTokenManager(
		a.Config.Auth.JWTAccessSecret,
		a.Config.Auth.JWTRefreshSecret,
		a.Config.Auth.AccessTTL,
		a.Config.Auth.RefreshTTL,
	).WithRedis(a.Redis)

	auditRecorder := auth.DefaultAuditRecorder()
	if a.Config.Auth.AuditLogEnabled && a.DB != nil {
		auditRecorder = auth.NewAuditLogsRecorder(a.DB)
	}

	authRepo := auth.NewRepository(a.DB)
	c.AuthService = auth.NewServiceWithAudit(authRepo, tokenManager, c.Bus, a.Config.Auth.MaxActiveSessions, a.Config.Auth.RefreshReuseGraceSeconds, auditRecorder)
	c.AuthService.SetStorage(c.Storage)
	googleAuthSvc := auth.NewGoogleAuthService(c.AuthService, authRepo, authRepo, a.Config.Auth.GoogleWebClientID, c.Bus)
	c.AuthHandler = auth.NewHandler(c.AuthService, a.Validator).WithGoogleAuth(googleAuthSvc)

	permRepo := permissions.NewRepository(a.DB)

	// Redis-backed blocklist for revoked access token JTIs (uses request ctx).
	blocklist := func(ctx context.Context, jti string) (bool, error) {
		if a.Redis == nil {
			return false, nil
		}
		return tokenManager.IsBlocked(ctx, jti)
	}

	// Session revocation checker: Redis revoked-set first, DB fallback.
	// Never trust only the access token TTL for suspended/revoked sessions,
	// and never fail open on missing rows or database errors.
	sessionRevoked := func(ctx context.Context, sessionID string) (bool, error) {
		if a.Redis != nil {
			revoked, err := tokenManager.IsSessionRevoked(ctx, sessionID)
			if err == nil && revoked {
				return true, nil
			}
			// Redis error or miss → check DB (never fail open)
		}
		sess, serr := authRepo.FindSessionByID(ctx, sessionID)
		if serr != nil {
			if errors.Is(serr, pgx.ErrNoRows) {
				return true, nil // session no longer exists → treat as revoked
			}
			return false, serr // real DB error → fail closed in middleware
		}
		return sess.RevokedAt != nil, nil
	}

	// Map legacy "user" role slug to seeded RBAC "listener" role so existing
	// rows resolve cleanly against the roles table.
	fetchRoleHierarchy := func(ctx context.Context, roleSlug string) (int, error) {
		if roleSlug == "user" {
			roleSlug = auth.UserRoleListener
		}
		return permRepo.GetRoleHierarchyLevel(ctx, roleSlug)
	}

	c.AuthMW = auth.AuthMiddleware(tokenManager, authRepo, blocklist, sessionRevoked, fetchRoleHierarchy)
	c.OptionalAuthMW = auth.OptionalAuthMiddleware(tokenManager, authRepo, blocklist, sessionRevoked, fetchRoleHierarchy)
	c.AdminMW = auth.RequireRoleHierarchical(fetchRoleHierarchy, auth.UserRoleAdmin)
	c.ModeratorMW = auth.RequireRoleHierarchical(fetchRoleHierarchy, auth.UserRoleModerator, auth.UserRoleAdmin)
	c.TokenManager = tokenManager

	// --- Phone+OTP flow service (T-06, gated by AUTH_PHONE_OTP_ENABLED) ---
	otpLimiter := limiter.New(a.Redis, a.DB, limiter.LimiterConfig{
		Enabled:                  a.Config.Auth.LimiterEnabled,
		ResendCooldown:           time.Duration(a.Config.Auth.OTPResendCooldownSeconds) * time.Second,
		MaxSendsPerPhone:         a.Config.Auth.OTPMaxSendsPerPhonePerWindow,
		PerPhoneWindow:           time.Duration(a.Config.Auth.OTPMaxSendsPerPhoneWindowSeconds) * time.Second,
		LockoutEscalation:        a.Config.Auth.OTPLockoutEscalationDurations,
		MaxSendsPerDevicePerHour: a.Config.Auth.OTPMaxSendsPerDevicePerHour,
		MaxSendsPerIPPerHour:     a.Config.Auth.OTPMaxSendsPerIPPerHour,
		MaxDistinctPhonesPerIP:   a.Config.Auth.OTPMaxDistinctPhonesPerIPPerHour,
		GlobalMaxPerHour:         a.Config.Auth.OTPGlobalMaxSendsPerHour,
		GlobalMaxPerDay:          a.Config.Auth.OTPGlobalMaxSendsPerDay,
		VerifyMaxFailures:        a.Config.Auth.OTPVerifyMaxFailuresPerPhonePerHour,
		VerifyLockDuration:       time.Duration(a.Config.Auth.OTPVerifyLockDurationSeconds) * time.Second,
		TrustedProxies:           parseAuthCIDRs(a.Config.Auth.TrustedProxies),
	})

	var smsProvider sms.Provider = smsfake.New()
	if a.Config.Auth.SMSProvider == "kavenegar" {
		smsProvider = smskavenegar.New(
			a.Config.Auth.KavenegarAPIKey,
			a.Config.Auth.KavenegarTemplate,
			a.Config.Auth.KavenegarSender,
			a.Logger,
			nil,
		)
	}
	c.SMSProvider = smsProvider

	c.OTPFlow = otp.NewOTPFlowService(
		otp.NewService(a.DB, a.Config.Auth.OTPPepper, a.Config.Auth.OTPCodeTTL, a.Config.Auth.OTPResendMinInterval, a.Config.Auth.OTPMaxAttempts),
		authRepo,
		tokenManager,
		otpLimiter,
		smsProvider,
		auditRecorder,
		a.Config.Auth.OTPDevMode,
		a.DB,
	).WithPublisher(c.Bus).WithMaxActiveSessions(a.Config.Auth.MaxActiveSessions)

	c.LifecycleService = auth.NewLifecycleService(authRepo, c.AuthService, c.OTPFlow, auditRecorder)
	c.AuthHandler.WithLifecycle(c.LifecycleService)
}

func (c *Container) buildPermissions(a *App) {
	permRepo := permissions.NewRepository(a.DB)
	c.PermissionService = permissions.NewService(permRepo)
	c.PermissionHandler = permissions.NewHandler(c.PermissionService)
}

func (c *Container) buildReputation() {
	reputationRepo := reputation.NewRepository(c.SQLX)
	c.ReputationService = reputation.NewService(reputationRepo)
	c.ReputationHandler = reputation.NewHandler(c.ReputationService)
}

func (c *Container) buildUpload() {
	uploadRepo := upload.NewRepository(c.SQLX)
	c.UploadService = upload.NewService(uploadRepo, c.Bus)
	c.UploadHandler = upload.NewHandler(c.UploadService, c.Storage)
}

func (c *Container) buildMedia(a *App) {
	mediaRepo := media.NewRepository(c.SQLX)

	c.MediaService = media.NewService(c.Storage, mediaRepo, media.Config{
		MaxFileSizeBytes:  200 << 20, // 200 MB general limit
		MaxImageSizeBytes: 10 << 20,
		MaxAudioSizeBytes: 60 << 20,
		MaxVideoSizeBytes: 200 << 20,
		AllowedImageMime: []string{
			"image/jpeg",
			"image/png",
			"image/webp",
		},
		AllowedAudioMime: []string{
			"audio/mpeg",
			"audio/ogg",
			"audio/flac",
			"audio/wav",
			"audio/x-wav",
			"audio/wave",
			"audio/mp4",
			"audio/aac",
			"application/octet-stream",
		},
		AllowedVideoMime: []string{
			"video/mp4",
			"video/webm",
			"video/quicktime",
			"video/x-msvideo",
			"video/x-matroska",
		},
		StorageProviderName: a.Config.Storage.Driver,
	}, a.Logger)

	c.MediaHandler = media.NewHandler(c.MediaService)
}

func (c *Container) buildPublicMedia(_ *App) {
	publicMediaRepo := publicmedia.NewRepository(c.SQLX, c.Storage)
	c.PublicMediaService = publicmedia.NewService(publicMediaRepo)
	c.PublicMediaHandler = publicmedia.NewHandler(c.PublicMediaService, c.RDB)
}

func (c *Container) buildCatalog() {
	artistRepo := artist.NewRepository(c.SQLX)
	c.ArtistService = artist.NewService(artistRepo)
	c.ArtistService.SetRedis(c.RDB)
	c.ArtistHandler = artist.NewHandler(c.ArtistService)

	albumRepo := album.NewRepository(c.SQLX)
	c.AlbumService = album.NewService(albumRepo)
	c.AlbumHandler = album.NewHandler(c.AlbumService)

	genreRepo := genre.NewRepository(c.SQLX)
	c.GenreService = genre.NewService(genreRepo)
	c.GenreHandler = genre.NewHandler(c.GenreService)

	trackRepo := track.NewRepository(c.SQLX)
	c.TrackService = track.NewService(trackRepo)
	c.TrackService.SetStorage(c.Storage)
	c.TrackHandler = track.NewHandler(c.TrackService)

	statsRepo := stats.NewRepository(c.SQLX)
	c.StatsHandler = stats.NewHandler(stats.NewService(statsRepo))
}

func (c *Container) buildBrowse() {
	browseRepo := browse.NewRepository(c.SQLX)
	c.BrowseService = browse.NewService(browseRepo)
	c.BrowseHandler = browse.NewHandler(c.BrowseService)
	c.BrowseService.SetStorage(c.Storage)
}

func (c *Container) buildHome(a *App) {
	homeRepo := home.NewRepository(c.SQLX)
	c.HomeService = home.NewService(homeRepo, a.Config.Auth.HomeNewReleasesWindowDays, a.Config.Auth.HomeFeaturedLiveCap, c.Bus, a.Logger).WithStorage(c.Storage)
	c.HomeHandler = home.NewHandler(c.HomeService, a.Validator)
}

func (c *Container) buildFeatured(a *App) {
	featuredRepo := home.NewRepository(c.SQLX)
	c.FeaturedService = home.NewService(featuredRepo, a.Config.Auth.HomeNewReleasesWindowDays, a.Config.Auth.HomeFeaturedLiveCap, c.Bus, a.Logger).WithStorage(c.Storage)
	c.FeaturedHandler = home.NewHandler(c.FeaturedService, a.Validator)
}

func (c *Container) buildPlayback(a *App) {
	playbackRepo := home.NewRepository(c.SQLX)
	c.PlaybackService = home.NewService(playbackRepo, a.Config.Auth.HomeNewReleasesWindowDays, a.Config.Auth.HomeFeaturedLiveCap, c.Bus, a.Logger).WithStorage(c.Storage)
	c.PlaybackHandler = home.NewHandler(c.PlaybackService, a.Validator)
}

func (c *Container) buildEnrich() {
	deezerClient := enrichment.NewDeezerClient()
	coverArtClient := enrichment.NewCoverArtClient()

	c.EnrichHandler = catalog.NewEnrichHandler(
		c.Enricher,
		c.TrackService,
		c.ArtistService,
		c.AlbumService,
		c.LyricsService,
		deezerClient,
		coverArtClient,
		c.LastFMClient,
		c.SpotifyClient,
		zap.L(),
		c.RDB,
	)
	c.EnrichHandler.SetStorage(c.Storage)
}

func (c *Container) buildLyrics(a *App) {
	lyricsRepo := lyrics.NewRepository(c.SQLX)
	c.LyricsService = lyrics.NewService(lyricsRepo)
	c.LyricsHandler = lyrics.NewHandler(c.LyricsService)

	c.MLServiceClient = lyrics.NewMLServiceClient(a.Config.MLService)
	c.MLServiceHMACMW = middleware.VerifyMLServiceWebhook(a.Config.MLService.WebhookHMACSecret)

	c.LyricsHandler.SetMLClient(c.MLServiceClient)

	c.OpenRouterClient = lyrics.NewOpenRouterClient(a.Config.OpenRouter)
	c.LyricsHandler.SetOpenRouterClient(c.OpenRouterClient)
	c.LyricsHandler.SetStorage(c.Storage)
}

func (c *Container) buildCovers(a *App) {
	sqlDB := stdlib.OpenDBFromPool(a.DB)
	c.CoverHandler = covers.NewHandler(sqlDB)
}

func (c *Container) buildPlaylist() {
	playlistRepo := playlist.NewRepository(c.SQLX)
	c.PlaylistService = playlist.NewServiceWithPublisher(playlistRepo, c.Bus)
	c.PlaylistService.SetStorage(c.Storage)
	c.PlaylistHandler = playlist.NewHandler(c.PlaylistService)
}

func (c *Container) buildLibrary() {
	libraryRepo := library.NewRepository(c.SQLX)
	c.LibraryService = library.NewServiceWithPublisher(libraryRepo, c.Bus)
	c.LibraryService.SetStorage(c.Storage)
	c.LibraryHandler = library.NewHandler(c.LibraryService)
}

func (c *Container) buildQueue() {
	queueRepo := queue.NewRepository(c.SQLX)
	c.QueueService = queue.NewService(queueRepo)
	c.QueueHandler = queue.NewHandler(c.QueueService)
}

func (c *Container) buildFollow() {
	followRepo := follow.NewRepository(c.SQLX)
	c.FollowService = follow.NewService(followRepo)
	c.FollowHandler = follow.NewHandler(c.FollowService)
}

func (c *Container) buildRecommendation(a *App) {
	recommendationRepo := recommendation.NewRepository(c.SQLX)
	baseSvc := recommendation.NewService(recommendationRepo)
	baseSvc = recommendation.WithAIClient(baseSvc, recommendation.NewAIClient(a.Config.MLService))
	baseSvc = recommendation.WithSimilarityMLClient(baseSvc, recommendation.NewSimilarityMLClient(a.Config.MLService))
	c.RecommendationService = baseSvc
	c.RecommendationHandler = recommendation.NewHandler(c.RecommendationService)
	c.RecommendationHandler.SetStorage(c.Storage)
}

func (c *Container) buildRadio(a *App) {
	radioRepo := recommendation.NewRadioRepository(c.SQLX)
	mlClient := recommendation.NewSimilarityMLClient(a.Config.MLService)
	radioService := recommendation.NewRadioService(radioRepo, mlClient)
	c.RecommendationHandler.SetRadioService(radioService)
}

func (c *Container) buildHistory() {
	historyRepo := history.NewRepository(c.SQLX)
	c.HistoryService = history.NewServiceWithPublisher(historyRepo, c.Bus)
	c.HistoryHandler = history.NewHandler(c.HistoryService)
	c.HistoryService.SetStorage(c.Storage)
}

func (c *Container) buildTasteProfile(a *App) {
	tasteRepo := recommendation.NewTasteProfileRepository(c.SQLX)
	mlClient := recommendation.NewSimilarityMLClient(a.Config.MLService)
	c.TasteProfileService = recommendation.NewTasteProfileService(tasteRepo, c.HistoryService.GetRepo(), mlClient)
	c.TasteProfileService.SetRecommendationRepository(recommendation.NewRepository(c.SQLX))
	c.ProfileEventHandler = recommendation.NewProfileEventHandler(c.TasteProfileService, c.HistoryService)
	c.OnboardingHandler = recommendation.NewOnboardingHandler(c.TasteProfileService)
}

func (c *Container) buildHomeFeed(a *App) {
	mlClient := recommendation.NewSimilarityMLClient(a.Config.MLService)
	c.HomeFeedService = recommendation.NewHomeFeedService(
		recommendation.NewRepository(c.SQLX),
		c.TasteProfileService,
		mlClient,
		c.RecommendationService,
	)
	c.RecommendationHandler.SetHomeFeedService(c.HomeFeedService)

	c.HomeRecommendationService = recommendation.NewHomeRecommendationService(
		c.TasteProfileService,
		mlClient,
		recommendation.NewRepository(c.SQLX),
	)
	c.RecommendationHandler.SetHomeRecommendationService(c.HomeRecommendationService)

	dwRepo := recommendation.NewDiscoverWeeklyRepository(c.SQLX)
	c.DiscoverWeeklyService = recommendation.NewDiscoverWeeklyService(
		c.TasteProfileService,
		mlClient,
		recommendation.NewRepository(c.SQLX),
		dwRepo,
	)
	c.RecommendationHandler.SetDiscoverWeeklyService(c.DiscoverWeeklyService)

	c.ListeningStatsService = recommendation.NewListeningStatsService(c.SQLX)
	c.RecommendationHandler.SetListeningStatsService(c.ListeningStatsService)
}

func (c *Container) buildAnalytics() {
	analyticsRepo := analytics.NewRepository(c.SQLX)
	c.AnalyticsService = analytics.NewService(
		analyticsRepo,
		c.Config.Analytics.Enabled,
		c.Config.Analytics.SampleRate,
	)
	c.AnalyticsHandler = analytics.NewHandler(c.AnalyticsService)
}

func (c *Container) buildNotification() {
	notificationRepo := notification.NewRepository(c.SQLX)
	c.NotificationService = notification.NewService(notificationRepo)
	c.NotificationHandler = notification.NewHandler(c.NotificationService)
}

func (c *Container) buildSubscription() {
	subscriptionRepo := subscription.NewRepository(c.SQLX)
	c.SubscriptionService = subscription.NewService(subscriptionRepo, c.Bus)
	c.SubscriptionHandler = subscription.NewHandler(c.SubscriptionService)
}
func (c *Container) buildPlayer(a *App) {
	playerRepo := player.NewRepository(c.SQLX)
	c.PlayerService = player.NewService(playerRepo, c.Storage, c.Bus, a.Logger, a.Config.Storage.StreamMode)
	c.PlayerService.SetRedis(c.RDB)

	if c.StreamLimiter == nil {
		c.StreamLimiter = streaming.NewLimiter(100)
	}
	c.PlayerHandler = player.NewHandler(c.PlayerService, c.StreamLimiter)
}

func (c *Container) buildIngestion(a *App) {
	ingestionRepo := ingestion.NewRepository(c.SQLX)

	enrichCfg := enrichment.DefaultConfig()
	enrichCfg.LastFM.APIKey = a.Config.Enrichment.LastFmAPIKey
	enrichCfg.Spotify.ClientID = a.Config.Enrichment.SpotifyClientID
	enrichCfg.Spotify.ClientSecret = a.Config.Enrichment.SpotifyClientSecret

	mbClient := enrichment.NewMusicBrainzClient(enrichCfg.MusicBrainz)
	lfmClient := enrichment.NewLastFMClient(enrichCfg.LastFM)
	c.LastFMClient = lfmClient
	spotClient := enrichment.NewSpotifyClient(enrichCfg.Spotify, zap.L())
	c.SpotifyClient = spotClient
	lrcClient := enrichment.NewLRCLibClient()

	enricher := enrichment.NewEnricher(mbClient, lfmClient, spotClient, lrcClient, zap.L())
	c.Enricher = enricher

	c.IngestionFinalization = finalization.NewService(c.SQLX, c.Storage, zap.L())
	c.IngestionService = ingestion.NewService(c.Storage, ingestionRepo, enricher, c.TrackService, zap.L())
	c.IngestionHandler = ingestion.NewHandler(c.IngestionService)
	c.IngestionHandler.SetFinalizer(c.IngestionFinalization)

	cleanupSvc := ingestion.NewCleanupService(ingestionRepo, zap.L())
	c.IngestionHandler.SetCleanup(cleanupSvc)
	c.IngestionHandler.SetMLClient(c.MLServiceClient)
	c.IngestionHandler.SetStorage(c.Storage, a.Config.Storage.Driver)
	cleanupCtx := a.AddBackground()
	go func() {
		defer a.BackgroundDone()
		cleanupSvc.StartPeriodicCleanup(cleanupCtx, 1*time.Hour, 24*time.Hour)
	}()
}

func (c *Container) buildSearch(a *App) {
	var osClient *opensearch.Client

	if a.Config.OpenSearch.URL != "" {
		cfg := opensearch.Config{
			Addresses: []string{a.Config.OpenSearch.URL},
			Username:  a.Config.OpenSearch.Username,
			Password:  a.Config.OpenSearch.Password,
		}

		var err error
		osClient, err = opensearch.NewClient(cfg)
		if err != nil {
			zap.L().Warn("failed to initialize opensearch client, falling back to SQL search", zap.Error(err))
		}
	}

	searchRepo := search.NewRepository(c.SQLX)
	c.SearchService = search.NewService(osClient, searchRepo).WithStorage(c.Storage)
	c.SearchHandler = search.NewHandler(c.SearchService)
}

func (c *Container) buildModeration() {
	moderationRepo := moderation.NewRepository(c.SQLX)
	c.ModerationService = moderation.NewService(moderationRepo)
	c.ModerationHandler = moderation.NewHandler(c.ModerationService)
}

func (c *Container) buildReporting() {
	reportingRepo := reporting.NewRepository(c.SQLX)
	c.ReportingService = reporting.NewService(reportingRepo)
	c.ReportingHandler = reporting.NewHandler(c.ReportingService)
}

func (c *Container) buildSocial(a *App) {
	c.WSHub = ws.NewHub(a.Logger, a.Config.CORS.AllowedOrigins)

	// Wire up Redis pub/sub bridge for cross-instance WebSocket broadcasts.
	if c.RDB != nil {
		c.WSHub.SetRedisClient(c.RDB)
		c.WSHub.StartRedisSubscriber(a.AddBackground())
	}

	wsCtx := a.AddBackground()
	go func() {
		defer a.BackgroundDone()
		if err := c.WSHub.Run(wsCtx); err != nil && err != context.Canceled {
			a.Logger.Error("ws hub exited with error", zap.Error(err))
		}
	}()

	presenceManager := ws.NewPresenceManager(c.RDB, c.WSHub, a.Logger, 2*time.Minute)
	c.PresenceManager = presenceManager

	presenceCtx := a.AddBackground()
	go func() {
		defer a.BackgroundDone()
		presenceManager.StartPresenceCleanup(presenceCtx, 5*time.Minute)
	}()

	socialRepo := social.NewRepositoryWithStorage(c.SQLX, c.Storage)
	partyBroadcaster := social.NewPartyBroadcaster(c.WSHub)
	roomBroadcaster := social.NewRoomBroadcaster(c.WSHub)
	c.SocialService = social.NewServiceWithPlaylist(socialRepo, partyBroadcaster, roomBroadcaster, c.PlaylistService)

	c.SocialQueueEngine = social.NewQueueEngine(socialRepo, roomBroadcaster, a.Logger)
	c.SocialStageManager = social.NewStageManager(socialRepo, roomBroadcaster, c.Bus, a.Logger)
	c.SocialHandler = social.NewHandlerFull(c.SocialService, c.SocialQueueEngine, c.SocialStageManager)
}

func (c *Container) buildReactions() {
	reactionsRepo := reactions.NewRepository(c.SQLX)
	c.ReactionsService = reactions.NewService(reactionsRepo)
	c.ReactionsHandler = reactions.NewHandler(c.ReactionsService)
}

func (c *Container) buildGamification() {
	gamificationRepo := gamification.NewRepository(c.SQLX)
	c.GamificationService = gamification.NewService(gamificationRepo)
	c.GamificationHandler = gamification.NewHandler(c.GamificationService)
	c.GamificationEventHandler = gamification.NewEventHandler(c.GamificationService)
}

func (c *Container) buildCreator() {
	creatorRepo := creator.NewRepository(c.SQLX)
	c.CreatorService = creator.NewService(creatorRepo)
	c.CreatorHandler = creator.NewHandler(c.CreatorService)
}

func (c *Container) buildAI(a *App) {
	aiRepo := ai.NewRepository(c.SQLX)
	aiClient := ai.NewOpenAIClient(
		a.Config.AI.OpenAIEndpoint,
		a.Config.AI.OpenAIKey,
		a.Config.AI.EmbeddingModel,
	)
	c.AIHandler = ai.NewHandler(ai.NewService(aiRepo, aiClient, zap.L(), a.Config.AI.Enabled))
}

func (c *Container) buildRealtime(a *App) {
	deviceRepo := realtime.NewRepository(a.DB)
	presence := realtime.NewPresenceManager(c.RDB, a.Logger)
	relayStore := realtime.NewRelayStore(c.RDB)
	ticketSvc := realtime.NewTicketService(c.RDB,
		time.Duration(a.Config.Auth.RealtimeTicketTTLSeconds)*time.Second,
		a.Logger,
	)
	realtimeSvc := realtime.NewService(deviceRepo, presence, a.Logger)
	realtimeSvc.SetRelayStore(relayStore)
	realtimeHandler := realtime.NewHandler(realtimeSvc, a.Validator)
	realtimeHandler.SetRedisClient(c.RDB)
	realtimeHandler.SetRelayStore(relayStore)

	// Session revocation checker: reuse the same Redis-first + fail-closed DB
	// check as auth middleware with a bounded context timeout.
	authRepo := auth.NewRepository(a.DB)
	sessionRevoked := func(sessionID string) (bool, error) {
		ctx, cancel := context.WithTimeout(a.ctx, 3*time.Second)
		defer cancel()

		if c.RDB != nil {
			n, err := c.RDB.Exists(ctx, "session:revoked:"+sessionID).Result()
			if err == nil && n > 0 {
				return true, nil
			}
		}
		sess, serr := authRepo.FindSessionByID(ctx, sessionID)
		if serr != nil {
			if errors.Is(serr, pgx.ErrNoRows) {
				return true, nil
			}
			return false, serr
		}
		return sess.RevokedAt != nil, nil
	}

	wsHandler := realtime.NewWSHandler(c.WSHub, ticketSvc, sessionRevoked, deviceRepo, presence, a.Logger)
	wsHandler.SetRelayStore(relayStore)

	c.RealtimeTicketSvc = ticketSvc
	c.RealtimePresence = presence
	c.RealtimeService = realtimeSvc
	c.RealtimeHandler = realtimeHandler
	c.RealtimeWSHandler = wsHandler
}

func (c *Container) buildCacheadmin() {
	c.CacheAdminHandler = cacheadmin.NewHandler(c.RDB)
}

func (c *Container) buildVideo() {
	videoRepo := video.NewRepository(c.SQLX)
	c.VideoService = video.NewService(videoRepo, c.FollowService)
	commentRepo := video.NewCommentRepository(c.SQLX)
	c.VideoHandler = video.NewHandler(c.VideoService, commentRepo)
	c.VideoEventHandler = video.NewEventHandler(c.VideoService)
}

func (c *Container) buildDashboard() {
	c.DashboardHandler = dashboard.NewHandler(c.SQLX, c.RDB)
}

func (c *Container) buildContribution() {
	contributionRepo := contribution.NewRepository(c.SQLX)
	contributionSvc := contribution.NewService(contributionRepo, contribution.NewAIVerifier(), nil)
	c.ContributionHandler = contribution.NewHandler(contributionSvc)
}

func (c *Container) buildImport() {
	c.ImportService = importcmd.NewService(zap.L())
	downloadDir := os.Getenv("IMPORT_DOWNLOAD_DIR")
	if downloadDir == "" {
		downloadDir = filepath.Join(os.TempDir(), "music-imports")
	}

	proxy := os.Getenv("IMPORT_PROXY")

	// Build discovery providers
	discoveryProviders := []importsearch.Provider{
		importsearch.NewLocalProvider(c.SQLX),
		importsearch.NewiTunesProvider(),
		importsearch.NewDeezerProvider(),
	}

	lastfmKey := os.Getenv("LASTFM_API_KEY")
	if lastfmKey != "" {
		discoveryProviders = append(discoveryProviders, importsearch.NewLastFMProvider(lastfmKey))
	}

	spotifyID := os.Getenv("SPOTIFY_CLIENT_ID")
	spotifySecret := os.Getenv("SPOTIFY_CLIENT_SECRET")
	spotifyProvider := importsearch.NewSpotifyProvider(spotifyID, spotifySecret)
	if spotifyProvider.IsConfigured() {
		discoveryProviders = append(discoveryProviders, spotifyProvider)
	}

	discoveryProviders = append(discoveryProviders, importsearch.NewMusicBrainzProvider())

	c.ImportSearch = importsearch.NewService(zap.L(), c.RDB, discoveryProviders)

	// Build acquisition layer
	c.ImportAcquisition = acquisition.NewService(zap.L(), proxy)

	// Build import worker
	dlSvc := importworker.NewDownloadService(proxy)
	c.ImportWorker = importworker.NewImportWorker(
		zap.L(),
		c.RDB,
		dlSvc,
		c.IngestionService,
		c.ImportAcquisition,
		downloadDir,
	)

	c.ImportSvc = importcmd.NewImportService(
		zap.L(),
		c.ImportService,
		c.IngestionService,
		c.ImportAcquisition,
		c.ImportSearch,
		c.ImportWorker,
		downloadDir,
		c.RDB,
	)

	// Build artist searcher (Deezer + MusicBrainz, no keys needed)
	c.ImportArtistSearch = importcmd.NewArtistSearcher(zap.L())

	c.ImportHandler = importcmd.NewHandler(c.ImportSvc, c.ImportArtistSearch)
	c.ImportHandler.SetSpotifyMetadataImporter(
		importcmd.NewSpotifyMetadataImporter(
			zap.L(),
			spotifyProvider,
			importcmd.NewSQLSpotifyDraftStore(c.SQLX),
		),
	)
}

func (c *Container) subscribeEvents() {
	analyticsEvents := analytics.NewEventHandler(c.AnalyticsService)
	notificationEvents := notification.NewEventHandler(c.NotificationService)
	recommendationEvents := recommendation.NewEventHandler(c.RecommendationService)

	c.Bus.Subscribe(events.EventTrackPlayed, analyticsEvents.OnTrackPlayed)
	// Do NOT subscribe history.OnTrackPlayed here: player.RecordPlay already writes
	// the authoritative row to listening_history atomically with play_count.
	c.Bus.Subscribe(events.EventTrackPlayed, recommendationEvents.OnTrackPlayed)
	c.Bus.Subscribe(events.EventTrackPlayed, c.VideoEventHandler.OnTrackPlayed)
	c.Bus.Subscribe(events.EventTrackPlayed, c.GamificationEventHandler.OnTrackPlayed)

	c.Bus.Subscribe(events.EventPlaybackSignalRecorded, c.ProfileEventHandler.OnPlaybackSignalRecorded)
	c.Bus.Subscribe(events.EventTrackLiked, c.ProfileEventHandler.OnTrackLiked)
	c.Bus.Subscribe(events.EventTrackLiked, c.GamificationEventHandler.OnTrackLiked)

	c.Bus.Subscribe(events.EventTrackUploaded, c.GamificationEventHandler.OnTrackUploaded)
	c.Bus.Subscribe(events.EventUploadPublished, c.GamificationEventHandler.OnUploadPublished)
	c.Bus.Subscribe(events.EventContributionAccepted, c.GamificationEventHandler.OnContributionAccepted)

	c.Bus.Subscribe(events.EventPlaylistCreated, analyticsEvents.OnPlaylistCreated)
	c.Bus.Subscribe(events.EventPlaylistCreated, notificationEvents.OnPlaylistCreated)

	c.Bus.Subscribe(events.EventSubscriptionPurchased, analyticsEvents.OnSubscriptionPurchased)
	c.Bus.Subscribe(events.EventSubscriptionPurchased, notificationEvents.OnSubscriptionPurchased)

	c.Bus.Subscribe(events.EventUserRegistered, analyticsEvents.OnUserRegistered)
	c.Bus.Subscribe(events.EventUserRegistered, notificationEvents.OnUserRegistered)
	c.Bus.Subscribe(events.EventUploadPublished, notificationEvents.OnUploadPublished)

	if c.AlbumService != nil && c.NotificationService != nil {
		c.AlbumService.SetOnPublished(c.NotificationService.NotifyArtistFollowersForAlbum)
	}
}

// parseAuthCIDRs converts a list of CIDR strings to []*net.IPNet. Invalid
// entries are skipped (they were already validated at config load time).
func parseAuthCIDRs(cidrs []string) []*net.IPNet {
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
