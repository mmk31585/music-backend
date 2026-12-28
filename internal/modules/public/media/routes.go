package media

import (
	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/redis/go-redis/v9"
)

func RegisterPublicRoutes(rg *gin.RouterGroup, h *Handler, rdb *redis.Client) {
	public := rg.Group("/public/media")
	public.Use(middleware.RateLimitOptional(rdb, 180))
	{
		public.GET("/cover/:trackID", h.ServeCover)
		public.GET("/audio/:trackID", h.ServeAudio)
	}
}
