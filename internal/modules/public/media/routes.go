package media

import (
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"music/internal/common/middleware"
)

func RegisterPublicRoutes(rg *gin.RouterGroup, h *Handler, rdb *redis.Client) {
	public := rg.Group("/public/media")
	public.Use(middleware.RateLimitOptional(rdb, 60))
	{
		public.GET("/cover/:trackID", h.ServeCover)
		public.GET("/audio/:trackID", h.ServeAudio)
	}
}
