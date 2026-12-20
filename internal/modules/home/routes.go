package home

import (
	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/validator"
)

// RegisterRoutes registers public track lookup and new-releases/featured routes.
func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, validator *validator.Validator) {
	rg.POST("/lookup", handler.LookupTracksHandler)
	rg.GET("/new-releases", handler.NewReleasesHandler)
	rg.GET("/featured", handler.GetFeaturedHandler)
	rg.GET("/popular", handler.GetPopularHandler)
}

// RegisterHomeRoutes registers home feed routes.
func RegisterHomeRoutes(rg *gin.RouterGroup, handler *Handler, optionalAuthMW gin.HandlerFunc) {
	h := rg.Group("/home")
	h.Use(optionalAuthMW)
	h.GET("/recently-played", handler.RecentlyPlayedHandler)
}

// RegisterAdminRoutes registers admin featured track routes.
func RegisterAdminRoutes(rg *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc) {
	admin := rg.Group("/admin/featured")
	admin.Use(authMW, adminMW)
	{
		admin.POST("", handler.CreateFeaturedHandler)
		admin.GET("", handler.ListFeaturedAdminHandler)
		admin.GET("/:id", handler.GetFeaturedAdminHandler)
		admin.PATCH("/:id", handler.UpdateFeaturedHandler)
		admin.DELETE("/:id", handler.DeleteFeaturedHandler)
	}
}

// RegisterPlaybackRoutes registers playback event routes.
func RegisterPlaybackRoutes(rg *gin.RouterGroup, handler *Handler, optionalAuthMW gin.HandlerFunc) {
	rg.POST("/events", optionalAuthMW, handler.PlaybackEventsHandler)
}
