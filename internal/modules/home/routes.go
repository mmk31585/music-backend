package home

import (
	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/validator"
)

// RegisterRoutes registers track lookup and new-releases routes.
func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, validator *validator.Validator) {
	tracks := rg.Group("/tracks")
	{
		tracks.POST("/lookup", handler.LookupTracksHandler)
		tracks.GET("/new-releases", handler.NewReleasesHandler)
	}
}
