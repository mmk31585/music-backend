package auth

import (
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"music/internal/common/middleware"
)

func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc, rdb *redis.Client) {
	rg.GET("/users/:id/profile", handler.GetPublicProfile)

	auth := rg.Group("/auth")
	{
		// Per-IP + per-email rate limits on auth endpoints to prevent
		// brute-force and enumeration attacks.
		auth.POST("/register", middleware.RateLimitIP(rdb, 3, time.Minute), middleware.RateLimitEmail(rdb, 5, time.Minute), handler.Register)
		auth.POST("/login", middleware.RateLimitIP(rdb, 5, time.Minute), middleware.RateLimitEmail(rdb, 10, time.Minute), handler.Login)
		auth.POST("/forgot-password", middleware.RateLimitIP(rdb, 3, time.Minute), middleware.RateLimitEmail(rdb, 5, time.Minute), handler.ForgotPassword)
		auth.POST("/refresh", middleware.RateLimitIP(rdb, 5, time.Minute), middleware.RateLimitEmail(rdb, 5, time.Minute), handler.Refresh)
		auth.POST("/logout", authMW, handler.Logout)

		// Protected routes
		protected := auth.Group("/")
		protected.Use(authMW)
		protected.GET("/me", handler.Me)
	}

	// User profile (authenticated)
	users := rg.Group("/users")
	users.Use(authMW)
	{
		users.PUT("/me/profile", handler.UpdateProfile)
		users.PUT("/me/password", handler.ChangePassword)
	}

	// Session management (authenticated) — /sessions, not /auth/sessions
	sessions := rg.Group("/sessions")
	sessions.Use(authMW)
	{
		sessions.GET("", handler.ListSessionsHandler)
		sessions.DELETE("", handler.DeleteAllSessionsHandler)
		sessions.DELETE("/:id", handler.DeleteSessionHandler)
	}

	// Admin user management
	admin := rg.Group("/admin/users")
	admin.Use(authMW, adminMW)
	{
		admin.GET("", handler.AdminListUsers)
		admin.GET("/:id", handler.AdminGetUser)
		admin.PATCH("/:id", handler.AdminUpdateUser)
		admin.DELETE("/:id", handler.AdminDeleteUser)
	}
}

// RegisterOTPRoutes registers phone+OTP auth endpoints. They are only enabled
// when AUTH_PHONE_OTP_ENABLED=true (gated by the caller).
func RegisterOTPRoutes(rg *gin.RouterGroup, handler *Handler) {
	otp := rg.Group("/auth/otp")
	{
		otp.POST("/request", handler.RequestOTPHandler)
		otp.POST("/verify", handler.VerifyOTPHandler)
		otp.POST("/resend", handler.ResendOTPHandler)
	}
}

// PhoneOTPEnabled reports whether phone+OTP auth is enabled via env.
func PhoneOTPEnabled() bool {
	return os.Getenv("AUTH_PHONE_OTP_ENABLED") == "true"
}
