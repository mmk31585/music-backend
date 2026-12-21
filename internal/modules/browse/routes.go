package browse

import "github.com/gin-gonic/gin"

// RegisterRoutes mounts the browse and music exploration routes under /browse.
func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, mw ...gin.HandlerFunc) {
	bg := rg.Group("/browse")
	if len(mw) > 0 {
		bg.Use(mw...)
	}
	{
		bg.GET("", handler.Overview)
		bg.GET("/genres", handler.Genres)
		bg.GET("/years", handler.Years)
		bg.GET("/albums", handler.Albums)
		bg.GET("/artists", handler.Artists)
	}
}
