package realtime

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Handler handles device and ticket HTTP requests.
type Handler struct {
	service   ServiceInterface
	validator *validator.Validator
	log       *zap.Logger
	rdb       *redis.Client
	relay     *RelayStore
}

// SetRedisClient enables Redis-backed cross-instance REST relay storage.
func (h *Handler) SetRedisClient(rdb *redis.Client) {
	h.rdb = rdb
}

// SetRelayStore attaches a shared RelayStore used by both HTTP and WebSocket handlers.
func (h *Handler) SetRelayStore(relay *RelayStore) {
	h.relay = relay
}

// NewHandler creates a new device handler.
func NewHandler(service ServiceInterface, validator *validator.Validator) *Handler {
	return &Handler{
		service:   service,
		validator: validator,
		log:       zap.L(),
	}
}

// RegisterTicketHandler issues a single-use WS ticket.
// @Summary Issue WebSocket ticket
// @Description Create a single-use ticket for authenticated WebSocket connections
// @Tags realtime
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.SuccessResponseData[TicketResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /realtime/ticket [post]
func (h *Handler) RegisterTicketHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	// Session ID is extracted from JWT context by middleware.
	sessionID := c.GetString("current_session_id")
	if sessionID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "no active session", nil))
		return
	}

	ticketSvc, ok := GetTicketService(c)
	if !ok || ticketSvc == nil {
		response.Error(c, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "ticket service unavailable", nil))
		return
	}
	ticket, ttl, err := ticketSvc.Issue(c.Request.Context(), userID, sessionID)
	if err != nil {
		response.Error(c, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not issue ticket", nil))
		return
	}

	response.Success(c, http.StatusOK, "ticket issued", TicketResponse{
		Ticket:    ticket,
		ExpiresIn: int64(ttl.Seconds()),
	})
}

// RegisterDeviceHandler registers a new device.
// @Summary Register device
// @Description Register a client device for the current user
// @Tags devices
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body DeviceRegisterRequest true "device registration payload"
// @Success 201 {object} response.SuccessResponseData[DeviceResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /devices [post]
func (h *Handler) RegisterDeviceHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	var req DeviceRegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if h.validator != nil {
		if err := h.validator.Struct(req); err != nil {
			response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
			return
		}
	}
	// Always take session ID from auth context, never trust client-supplied sessionId.
	sessionID := c.GetString("current_session_id")
	if _, err := uuid.Parse(sessionID); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "no valid active session", nil))
		return
	}
	req.SessionID = sessionID

	resp, err := h.service.RegisterDevice(c.Request.Context(), userID, req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusCreated, "device registered", resp)
}

// ListDevicesHandler returns the user's devices.
// @Summary List devices
// @Description Return all registered devices for the current user
// @Tags devices
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.SuccessResponseData[DevicesListResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /devices [get]
func (h *Handler) ListDevicesHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	currentSessionID := c.GetString("current_session_id")
	currentDeviceID := callerDeviceID(c)

	resp, err := h.service.ListDevicesForCaller(c.Request.Context(), userID, currentSessionID, currentDeviceID)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "devices listed", resp)
}

// HeartbeatDeviceHandler updates a device's liveness timestamp and presence TTL.
func (h *Handler) HeartbeatDeviceHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	var req DeviceHeartbeatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if h.validator != nil {
		if err := h.validator.Struct(req); err != nil {
			response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
			return
		}
	}

	resp, err := h.service.HeartbeatDevice(c.Request.Context(), userID, c.GetString("current_session_id"), req.DeviceID)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "heartbeat recorded", resp)
}

// UpdateDeviceHandler renames or updates a device's metadata.
func (h *Handler) UpdateDeviceHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	deviceID := strings.TrimSpace(c.Param("id"))
	if deviceID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "device id is required", nil))
		return
	}

	var req DeviceUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if h.validator != nil {
		if err := h.validator.Struct(req); err != nil {
			response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
			return
		}
	}

	resp, err := h.service.UpdateDevice(c.Request.Context(), userID, deviceID, req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "device updated", resp)
}

// DeleteDeviceHandler disconnects and revokes a device by DB id or client deviceId.
func (h *Handler) DeleteDeviceHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	deviceID := strings.TrimSpace(c.Param("id"))
	if deviceID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "device id is required", nil))
		return
	}

	if err := h.service.RevokeDevice(c.Request.Context(), userID, deviceID); err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "device disconnected", struct{}{})
}

// RevokeDeviceHandler revokes a specific device.
// @Summary Revoke device
// @Description Revoke (deauthorize) a specific device
// @Tags devices
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body RevokeDeviceRequest true "device revocation payload"
// @Success 200 {object} response.SuccessResponse
// @Failure 400 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /devices/revoke [post]
func (h *Handler) RevokeDeviceHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	var req RevokeDeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	target := strings.TrimSpace(req.DeviceID)
	if target == "" {
		target = strings.TrimSpace(req.ID)
	}
	if target == "" {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: deviceId is required", nil))
		return
	}

	if err := h.service.RevokeDevice(c.Request.Context(), userID, target); err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "device revoked", struct{}{})
}

// RevokeAllDevicesHandler revokes all devices except the current one.
// @Summary Revoke all devices
// @Description Revoke all devices except the current connection
// @Tags devices
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.SuccessResponseData[RevokeAllDevicesResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /devices/revoke-all [post]
func (h *Handler) RevokeAllDevicesHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	currentDeviceID := callerDeviceID(c)
	if currentDeviceID == "" {
		var body RevokeAllDevicesRequest
		if c.Request.Body != nil && c.Request.ContentLength > 0 {
			_ = c.ShouldBindJSON(&body)
			currentDeviceID = strings.TrimSpace(body.CurrentDeviceID)
		}
	}
	currentSessionID := c.GetString("current_session_id")

	resp, err := h.service.RevokeAllDevicesForCaller(c.Request.Context(), userID, currentDeviceID, currentSessionID)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "devices revoked", resp)
}

func callerDeviceID(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetString("current_device_id")); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.Query("deviceId")); v != "" {
		return v
	}
	return strings.TrimSpace(c.GetHeader("X-Device-Id"))
}

// authUserID extracts the authenticated user ID from the Gin context.
func authUserID(c *gin.Context) string {
	if v, ok := c.Get("auth_user_id"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// SetTicketService stores the ticket service in the context for handler access.
// This is used by the ticket handler route.
func SetTicketService(c *gin.Context, svc *TicketService) {
	c.Set("realtime_ticket_svc", svc)
}

// GetTicketService retrieves the ticket service from context.
func GetTicketService(c *gin.Context) (*TicketService, bool) {
	v, ok := c.Get("realtime_ticket_svc")
	if !ok {
		return nil, false
	}
	svc, ok := v.(*TicketService)
	return svc, ok
}
