package player

import (
	"github.com/gin-gonic/gin"
)

func RegisterPublicRoutes(router *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, optionalAuthMW gin.HandlerFunc) {
	playerGroup := router.Group("/player")
	{
		playerGroup.GET("/tracks/:id", handler.GetPlaybackTrack)
		playerGroup.GET("/tracks/:id/stream", optionalAuthMW, handler.StreamTrack)
		playerGroup.GET("/tracks/:id/cover", authMW, handler.StreamCoverTrack)
	}
}

func RegisterPrivateRoutes(router *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc) {
	playerGroup := router.Group("/admin/player")
	playerGroup.Use(authMW)
	{
		playerGroup.GET("/tracks/:id", handler.GetAdminPlaybackTrack)
		playerGroup.GET("/tracks/:id/stream", handler.StreamAdminTrack)
	}
}

func RegisterAdminRoutes(router *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc) {
	playerGroup := router.Group("/admin/player")
	playerGroup.Use(authMW, adminMW)
	{
		playerGroup.GET("/tracks/:id", handler.GetAdminPlaybackTrack)
		playerGroup.GET("/tracks/:id/stream", handler.StreamAdminTrack)
	}
}
