package media

import (
	"github.com/gin-gonic/gin"
)

func RegisterPublicRoutes(rg *gin.RouterGroup, h *Handler) {
	public := rg.Group("/public/media")
	{
		public.GET("/cover/:trackID", h.ServeCover)
		public.GET("/audio/:trackID", h.ServeAudio)
	}
}
