package importcmd

import (
	"github.com/gin-gonic/gin"
)

func RegisterAdminRoutes(rg *gin.RouterGroup, h *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc) {
	admin := rg.Group("/admin/import")
	admin.Use(authMW, adminMW)
	{
		admin.GET("/search", h.Search)
		admin.POST("/import", h.Import)
		admin.POST("/spotify-metadata", h.ImportSpotifyMetadata)

		// Artist discography search
		admin.GET("/artist", h.SearchArtist)

		// Batch import
		admin.POST("/batch", h.BatchImport)
		admin.GET("/batch/:batchId/progress", h.GetBatchProgress)

		// Per-job progress (must be last due to :jobId catch-all)
		admin.GET("/:jobId/progress", h.GetProgress)
	}
}
