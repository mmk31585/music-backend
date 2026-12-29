package auth

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/redis/go-redis/v9"
)

func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc, rdb *redis.Client, optionalAuthMW ...gin.HandlerFunc) {
	if len(optionalAuthMW) > 0 && optionalAuthMW[0] != nil {
		rg.GET("/users/:id/profile", optionalAuthMW[0], handler.GetPublicProfile)
	} else {
		rg.GET("/users/:id/profile", handler.GetPublicProfile)
	}

	authGroup := rg.Group("/auth")
	{
		authGroup.POST("/google", middleware.RateLimitIP(rdb, 30, time.Minute), handler.GoogleLoginHandler)
		authGroup.POST("/refresh", middleware.RateLimitIP(rdb, 60, time.Minute), middleware.RateLimitPhone(rdb, 5, time.Minute), handler.Refresh)
		authGroup.POST("/logout", authMW, handler.Logout)
		authGroup.POST("/phone/link", authMW, middleware.RateLimitIP(rdb, 10, time.Minute), handler.LinkPhoneHandler)

		// Protected routes
		protected := authGroup.Group("/")
		protected.Use(authMW)
		protected.GET("/me", handler.Me)
		protected.GET("/providers", handler.ListAuthProvidersHandler)
		protected.POST("/providers/google/link", middleware.RateLimitIP(rdb, 10, time.Minute), handler.LinkGoogleHandler)
		protected.DELETE("/providers/google", handler.UnlinkGoogleHandler)
	}

	// User profile (authenticated)
	users := rg.Group("/users")
	users.Use(authMW)
	{
		users.GET("/me", handler.Me)
		users.PUT("/me/profile", handler.UpdateProfile)
	}

	// Session management (authenticated) — /sessions, not /auth/sessions
	sessions := rg.Group("/sessions")
	sessions.Use(authMW)
	{
		sessions.GET("", handler.ListSessionsHandler)
		sessions.DELETE("", handler.DeleteAllSessionsHandler)
		sessions.DELETE("/:id", handler.DeleteSessionHandler)
	}

	// Account lifecycle (authenticated)
	me := rg.Group("/me")
	me.Use(authMW)
	{
		me.POST("/phone-change", middleware.RateLimitIP(rdb, 5, time.Minute), handler.RequestPhoneChangeHandler)
		me.POST("/phone-change/verify-current", middleware.RateLimitIP(rdb, 10, time.Minute), handler.VerifyCurrentPhoneChangeHandler)
		me.POST("/phone-change/verify-new", middleware.RateLimitIP(rdb, 10, time.Minute), handler.VerifyNewPhoneChangeHandler)
		me.DELETE("/phone-change", handler.CancelPhoneChangeHandler)

		me.POST("/deletion-request", handler.CreateDeletionRequestHandler)
		me.GET("/deletion-request", handler.GetDeletionRequestHandler)
		me.POST("/deletion-request/cancel", handler.CancelDeletionRequestHandler)
	}

	// Admin user management
	admin := rg.Group("/admin/users")
	admin.Use(authMW, adminMW)
	{
		admin.GET("", handler.AdminListUsers)
		admin.GET("/:id", handler.AdminGetUser)
		admin.PATCH("/:id", handler.AdminUpdateUser)
		admin.PATCH("/:id/status", handler.AdminUpdateStatusHandler)
		admin.PATCH("/:id/role", handler.AdminChangeRoleHandler)
		admin.DELETE("/:id", handler.AdminDeleteUser)
	}

	// Admin audit logs
	adminAudit := rg.Group("/admin/audit-logs")
	adminAudit.Use(authMW, adminMW)
	{
		adminAudit.GET("", handler.AdminAuditLogsHandler)
	}
}

// RegisterOTPRoutes registers phone+OTP auth endpoints with per-IP HTTP rate
// limiting.
func RegisterOTPRoutes(rg *gin.RouterGroup, handler *Handler, rdb *redis.Client) {
	otp := rg.Group("/auth/otp")
	{
		otp.POST("/request", middleware.RateLimitIP(rdb, 20, time.Minute), handler.RequestOTPHandler)
		otp.POST("/verify", middleware.RateLimitIP(rdb, 30, time.Minute), handler.VerifyOTPHandler)
		otp.POST("/resend", middleware.RateLimitIP(rdb, 20, time.Minute), handler.ResendOTPHandler)
		otp.POST("/complete", middleware.RateLimitIP(rdb, 20, time.Minute), handler.CompleteAuthHandler)
	}
}
