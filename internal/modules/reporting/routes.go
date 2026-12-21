package reporting

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/middleware"
	"github.com/redis/go-redis/v9"
)

func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, adminMW gin.HandlerFunc, rdb *redis.Client) {
	rg.POST("/reports/content", authMW, middleware.RateLimitIP(rdb, 10, time.Minute), handler.CreateContentReport)
	rg.POST("/feedback", authMW, middleware.RateLimitIP(rdb, 10, time.Minute), handler.CreateFeedback)

	me := rg.Group("/me/reports")
	me.Use(authMW)
	{
		me.GET("", handler.ListMyReports)
		me.GET("/:id", handler.GetMyReport)
	}

	admin := rg.Group("/admin/reports")
	admin.Use(authMW, adminMW)
	{
		admin.GET("", handler.AdminListReports)
		admin.GET("/:id", handler.AdminGetReport)
		admin.PATCH("/:id/status", handler.AdminUpdateReportStatus)
	}
}
