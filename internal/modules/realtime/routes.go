package realtime

import (
	"github.com/gin-gonic/gin"
)

// RegisterRoutes registers realtime device and ticket routes.
func RegisterRoutes(rg *gin.RouterGroup, handler *Handler, authMW gin.HandlerFunc, ticketSvc *TicketService, wsHandler *WSHandler) {
	realtime := rg.Group("/realtime")
	{
		realtime.POST("/ticket", authMW, func(c *gin.Context) {
			SetTicketService(c, ticketSvc)
			handler.RegisterTicketHandler(c)
		})

		realtime.GET("/ws", func(c *gin.Context) {
			wsHandler.HandleTicketWS(c.Writer, c.Request)
		})
	}

	devices := rg.Group("/devices")
	devices.Use(authMW)
	{
		devices.POST("", handler.RegisterDeviceHandler)
		devices.GET("", handler.ListDevicesHandler)
		devices.POST("/heartbeat", handler.HeartbeatDeviceHandler)
		devices.POST("/revoke", handler.RevokeDeviceHandler)
		devices.POST("/revoke-all", handler.RevokeAllDevicesHandler)
		devices.POST("/state", handler.PostPlaybackStateHandler)
		devices.GET("/state", handler.GetPlaybackStateHandler)
		devices.POST("/commands", handler.PostDeviceCommandHandler)
		devices.GET("/commands", handler.GetDeviceCommandsHandler)
		devices.POST("/commands/ack", handler.AckDeviceCommandHandler)
		devices.GET("/commands/ack", handler.GetCommandAckHandler)
		devices.POST("/transfer", handler.TransferPlaybackHandler)
		devices.PATCH("/:id", handler.UpdateDeviceHandler)
		devices.DELETE("/:id", handler.DeleteDeviceHandler)
		devices.POST("/:id/command", handler.PostDeviceCommandByIDHandler)
		devices.GET("/:id/commands", handler.GetDeviceCommandsByIDHandler)
		devices.POST("/:id/commands/ack", handler.AckDeviceCommandByIDHandler)
	}
}
