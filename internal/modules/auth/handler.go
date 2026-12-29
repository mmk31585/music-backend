package auth

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"go.uber.org/zap"
)

// ServiceInterface defines the service methods needed by the HTTP handler.
type ServiceInterface interface {
	Register(ctx context.Context, req RegisterRequest, userAgent, ipAddress string) (AuthResponse, error)
	Refresh(ctx context.Context, req RefreshRequest, userAgent, ipAddress string) (AuthResponse, error)
	Logout(ctx context.Context, req LogoutRequest) error
	BlockAccessToken(ctx context.Context, tokenString string) error
	Me(ctx context.Context, userID string) (MeResponse, error)
	AdminListUsers(ctx context.Context, params ListUsersParams) (AdminListUsersResponse, error)
	AdminGetUser(ctx context.Context, id string) (AdminUserItem, error)
	AdminUpdateUser(ctx context.Context, actorID, id string, req AdminUpdateUserRequest) (AdminUserItem, error)
	AdminDeleteUser(ctx context.Context, id string) error
	UpdateProfile(ctx context.Context, userID string, req UpdateProfileRequest) error
	GetPublicProfile(ctx context.Context, id string) (*User, error)
	ListSessions(ctx context.Context, userID string) ([]AuthSession, error)
	DeleteSession(ctx context.Context, sessionID string) error
	DeleteAllSessions(ctx context.Context, userID string, currentSessionID string, includeCurrent bool) (int64, error)
	AdminRevokeAllSessionsForUser(ctx context.Context, userID string, reason string) (int64, error)
	AdminUpdateUserStatus(ctx context.Context, actorID, targetID, status, reason string) (AdminUserItem, error)
	AdminChangeUserRole(ctx context.Context, actorID, targetID, role string) (AdminUserItem, error)
	ListAuditLogs(ctx context.Context, userID, actorID, eventType string, offset, pageSize int) ([]AuditLogEntry, int, error)
}

type Handler struct {
	service        ServiceInterface
	validator      *validator.Validator
	logger         *zap.Logger
	otpFlow        OTPFlowServiceInterface
	lifecycle      LifecycleServiceInterface
	googleAuth     GoogleAuthServiceInterface
	trustedProxies []*net.IPNet
}

// OTPFlowServiceInterface is implemented by otp.OTPFlowService (in the otp
// package). Defined here in auth so the handler can depend on it without
// importing otp (which imports auth — would be a cycle).
type OTPFlowServiceInterface interface {
	RequestOTP(ctx context.Context, phone, deviceID, ip, purpose string) (*OtpRequestResult, error)
	ResendOTP(ctx context.Context, requestID, deviceID, ip, purpose string) (*OtpRequestResult, error)
	VerifyOTP(ctx context.Context, requestID, rawCode, username, userAgent, ip string) (*OtpVerifyResponse, error)
	CompleteOTP(ctx context.Context, completionToken, username, displayName, userAgent, ip string) (*OtpVerifyResponse, error)
	LinkPhone(ctx context.Context, userID, phone, code, deviceID, ip string) error
}

func NewHandler(service ServiceInterface, validator *validator.Validator) *Handler {
	return &Handler{
		service:   service,
		validator: validator,
		logger:    zap.L(),
	}
}

func (h *Handler) WithOTPFlow(otpFlow OTPFlowServiceInterface, trustedProxies []*net.IPNet) *Handler {
	h.otpFlow = otpFlow
	h.trustedProxies = trustedProxies
	return h
}

func (h *Handler) WithLifecycle(lifecycle LifecycleServiceInterface) *Handler {
	h.lifecycle = lifecycle
	return h
}

func (h *Handler) WithGoogleAuth(googleAuth GoogleAuthServiceInterface) *Handler {
	h.googleAuth = googleAuth
	return h
}

// Register handles legacy registration (not mounted; new accounts register via /auth/otp/*).
func (h *Handler) Register(c *gin.Context) {
	var req RegisterRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.service.Register(c.Request.Context(), req, c.Request.UserAgent(), h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusCreated, "registered successfully", result)
}

// Refresh godoc
// @Summary Refresh access token
// @Description Refreshes authentication tokens using a valid refresh token.
// @Tags auth
// @Accept json
// @Produce json
// @Param request body RefreshRequest true "Refresh token payload"
// @Success 200 {object} response.SuccessResponseData[AuthResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /auth/refresh [post]
func (h *Handler) Refresh(c *gin.Context) {
	var req RefreshRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body", nil))
		return
	}

	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.service.Refresh(c.Request.Context(), req, c.Request.UserAgent(), h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "token refreshed successfully", result)
}

// Logout godoc
// @Summary Log out user
// @Description Invalidates the provided session or refresh token and logs the user out.
// @Tags auth
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body LogoutRequest true "Logout payload"
// @Success 200 {object} response.SuccessResponse
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /auth/logout [post]
func (h *Handler) Logout(c *gin.Context) {
	var req LogoutRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	if err := h.service.Logout(c.Request.Context(), req); err != nil {
		response.Error(c, err)
		return
	}

	// Blocklist the caller's access token JTI only after service.Logout succeeds.
	if rawToken, present, validFormat := extractBearerToken(c); present && validFormat && rawToken != req.AccessToken {
		if err := h.service.BlockAccessToken(c.Request.Context(), rawToken); err != nil {
			zap.L().Warn("failed to blocklist access token JTI", zap.Error(err))
		}
	}

	response.Success[any](c, http.StatusOK, "logged out successfully", nil)
}

// Me godoc
// @Summary Get current user
// @Description Returns the currently authenticated user's profile.
// @Tags auth
// @Produce json
// @Security Bearer
// @Success 200 {object} response.SuccessResponseData[MeResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /auth/me [get]
func (h *Handler) Me(c *gin.Context) {
	userID := UserIDFromContext(c) // uses the Gin context getter from middleware.go
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	result, err := h.service.Me(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "current user", result)
}

// AdminListUsers godoc
// @Summary List all users (admin)
// @Description Returns a paginated list of all users.
// @Tags admin
// @Produce json
// @Security Bearer
// @Param page query int false "Page number" default(1)
// @Param page_size query int false "Items per page" default(20)
// @Param sort_by query string false "Sort field" Enums(created_at,email,username,display_name,role,is_active)
// @Param sort_order query string false "Sort order" Enums(asc,desc)
// @Param search query string false "Search query"
// @Success 200 {object} response.SuccessResponseData[AdminListUsersResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users [get]
func (h *Handler) AdminListUsers(c *gin.Context) {
	params := ListUsersParams{
		Page:      1,
		PageSize:  20,
		SortBy:    "created_at",
		SortOrder: "desc",
	}

	if page := c.Query("page"); page != "" {
		if p, err := strconv.Atoi(page); err == nil && p > 0 {
			params.Page = p
		}
	}
	if pageSize := c.Query("page_size"); pageSize != "" {
		if ps, err := strconv.Atoi(pageSize); err == nil && ps > 0 && ps <= 100 {
			params.PageSize = ps
		}
	}
	if sortBy := c.Query("sort_by"); sortBy != "" {
		params.SortBy = sortBy
	}
	if sortOrder := c.Query("sort_order"); sortOrder != "" {
		params.SortOrder = sortOrder
	}
	if search := c.Query("search"); search != "" {
		params.Search = search
	}
	if role := strings.TrimSpace(c.Query("role")); role != "" {
		params.Role = role
	}
	if isActiveStr := strings.TrimSpace(c.Query("is_active")); isActiveStr != "" {
		if active, err := strconv.ParseBool(isActiveStr); err == nil {
			params.IsActive = &active
		}
	}

	result, err := h.service.AdminListUsers(c.Request.Context(), params)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "users retrieved", result)
}

// AdminGetUser godoc
// @Summary Get user by ID (admin)
// @Description Returns a single user's details including sensitive fields.
// @Tags admin
// @Produce json
// @Security Bearer
// @Param id path string true "User ID"
// @Success 200 {object} response.SuccessResponseData[AdminUserItem]
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users/{id} [get]
func (h *Handler) AdminGetUser(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "user id is required", nil))
		return
	}

	result, err := h.service.AdminGetUser(c.Request.Context(), id)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "user retrieved", result)
}

// AdminUpdateUser godoc
// @Summary Update user (admin)
// @Description Updates a user's role, active status, or email verification status.
// @Tags admin
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "User ID"
// @Param request body AdminUpdateUserRequest true "Update payload"
// @Success 200 {object} response.SuccessResponseData[AdminUserItem]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users/{id} [patch]
func (h *Handler) AdminUpdateUser(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "user id is required", nil))
		return
	}

	var req AdminUpdateUserRequest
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

	actorID := UserIDFromContext(c)
	result, err := h.service.AdminUpdateUser(c.Request.Context(), actorID, id, req)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "user updated", result)
}

// AdminDeleteUser godoc
// @Summary Delete user (admin)
// @Description Permanently deletes a user account.
// @Tags admin
// @Produce json
// @Security Bearer
// @Param id path string true "User ID"
// @Success 200 {object} response.SuccessResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users/{id} [delete]
func (h *Handler) AdminDeleteUser(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "user id is required", nil))
		return
	}

	if actorID := UserIDFromContext(c); actorID != "" && actorID == id {
		response.Error(c, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "cannot delete your own account", nil))
		return
	}

	if err := h.service.AdminDeleteUser(c.Request.Context(), id); err != nil {
		response.Error(c, err)
		return
	}

	response.Success[any](c, http.StatusOK, "user deleted", nil)
}

// AdminUpdateStatusHandler godoc
// @Summary Suspend/disable/reactivate a user (admin)
// @Description Changes account status. Suspend/disable revokes all sessions immediately.
// @Tags admin
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "User ID"
// @Param request body AdminUpdateStatusRequest true "Status update payload"
// @Success 200 {object} response.SuccessResponseData[AdminUserItem]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users/{id}/status [patch]
func (h *Handler) AdminUpdateStatusHandler(c *gin.Context) {
	actorID := UserIDFromContext(c)
	if actorID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "user id is required", nil))
		return
	}

	var req AdminUpdateStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.service.AdminUpdateUserStatus(c.Request.Context(), actorID, id, req.Status, req.Reason)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "user status updated", result)
}

// AdminChangeRoleHandler godoc
// @Summary Change user role (admin)
// @Description Changes a user's role. Effective on the next request.
// @Tags admin
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "User ID"
// @Param request body AdminChangeRoleRequest true "Role change payload"
// @Success 200 {object} response.SuccessResponseData[AdminUserItem]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/users/{id}/role [patch]
func (h *Handler) AdminChangeRoleHandler(c *gin.Context) {
	actorID := UserIDFromContext(c)
	if actorID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "user id is required", nil))
		return
	}

	var req AdminChangeRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.service.AdminChangeUserRole(c.Request.Context(), actorID, id, req.Role)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "user role updated", result)
}

// AdminAuditLogsHandler godoc
// @Summary List audit log entries (admin)
// @Description Paginated audit log with optional filters on user_id, actor_id, event_type.
// @Tags admin
// @Produce json
// @Security Bearer
// @Param user_id query string false "Filter by user ID"
// @Param actor_id query string false "Filter by actor ID"
// @Param event_type query string false "Filter by event type"
// @Param page query int false "Page number (default 1)"
// @Param page_size query int false "Page size (default 20, max 100)"
// @Success 200 {object} response.SuccessResponseData[AuditLogsResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /admin/audit-logs [get]
func (h *Handler) AdminAuditLogsHandler(c *gin.Context) {
	actorID := UserIDFromContext(c)
	if actorID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	userID := c.Query("user_id")
	actor := c.Query("actor_id")
	eventType := c.Query("event_type")

	items, total, err := h.service.ListAuditLogs(c.Request.Context(), userID, actor, eventType, offset, pageSize)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "audit logs retrieved", AuditLogsResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	})
}

// LinkPhoneHandler godoc
// @Summary Link phone to authenticated account
// @Description Requires an authenticated session. Verifies OTP and links the phone to the current account. Never auto-merges by guessing.
// @Tags auth
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body LinkPhoneRequest true "Link phone payload"
// @Success 200 {object} response.SuccessResponse
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 409 {object} response.ErrorResponse
// @Failure 410 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 503 {object} response.ErrorResponse
// @Router /auth/phone/link [post]
func (h *Handler) LinkPhoneHandler(c *gin.Context) {
	if h.otpFlow == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil))
		return
	}

	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req LinkPhoneRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	if err := h.otpFlow.LinkPhone(c.Request.Context(), userID, req.Phone, req.Code, req.DeviceID, h.extractIP(c)); err != nil {
		response.Error(c, err)
		return
	}
	response.Success[any](c, http.StatusOK, "phone linked", nil)
}

// ListSessionsHandler godoc
// @Summary List active sessions for current user
// @Description Returns the user's active sessions with device info and last used.
// @Tags sessions
// @Produce json
// @Security Bearer
// @Success 200 {object} response.SuccessResponseData[[]SessionView]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /sessions [get]
func (h *Handler) ListSessionsHandler(c *gin.Context) {
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}
	sessions, err := h.service.ListSessions(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}
	currentSessionID := c.GetString("current_session_id")
	views := make([]SessionView, 0, len(sessions))
	for _, s := range sessions {
		views = append(views, SessionView{
			ID:         s.ID,
			DeviceID:   s.DeviceID,
			DeviceName: s.DeviceName,
			Platform:   s.Platform,
			IPAddress:  s.MaskedIP,
			LastUsedAt: s.LastUsedAt,
			CreatedAt:  s.CreatedAt,
			IsCurrent:  s.ID == currentSessionID,
		})
	}
	response.Success(c, http.StatusOK, "sessions retrieved", views)
}

// DeleteSessionHandler godoc
// @Summary Revoke a session
// @Description Revokes the session with the given ID. Returns 404 if the session does not belong to the current user.
// @Tags sessions
// @Produce json
// @Security Bearer
// @Param id path string true "Session ID"
// @Success 200 {object} response.SuccessResponse
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /sessions/{id} [delete]
func (h *Handler) DeleteSessionHandler(c *gin.Context) {
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}
	sessionID := c.Param("id")
	if sessionID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "session id is required", nil))
		return
	}

	// Verify ownership before revoking.
	sess, err := h.service.ListSessions(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}
	owned := false
	for _, s := range sess {
		if s.ID == sessionID {
			owned = true
			break
		}
	}
	if !owned {
		response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "session not found", nil))
		return
	}

	if err := h.service.DeleteSession(c.Request.Context(), sessionID); err != nil {
		response.Error(c, err)
		return
	}
	response.Success[any](c, http.StatusOK, "session revoked", nil)
}

// DeleteAllSessionsHandler godoc
// @Summary Revoke all sessions
// @Description Revokes all active sessions for the current user except the current one (use ?include_current=true to revoke all).
// @Tags sessions
// @Produce json
// @Security Bearer
// @Param include_current query bool false "Also revoke the current session"
// @Success 200 {object} response.SuccessResponseData[RevokedSessionsResponse]
// @Failure 401 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /sessions [delete]
func (h *Handler) DeleteAllSessionsHandler(c *gin.Context) {
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}
	includeCurrent := c.Query("include_current") == "true"
	currentSessionID := c.GetString("current_session_id")

	count, err := h.service.DeleteAllSessions(c.Request.Context(), userID, currentSessionID, includeCurrent)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, fmt.Sprintf("%d session(s) revoked", count), RevokedSessionsResponse{Revoked: count})
}

// UpdateProfile godoc
// @Summary Update current user's profile
// @Description Updates profile fields (displayName, username, bio, preferences) for the authenticated user.
// @Tags users
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body UpdateProfileRequest true "Profile update payload"
// @Success 200 {object} response.SuccessResponseData[MeResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 409 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /users/me/profile [put]
func (h *Handler) UpdateProfile(c *gin.Context) {
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}

	var req UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.Error("update profile bind error", zap.Error(err))
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	if err := h.service.UpdateProfile(c.Request.Context(), userID, req); err != nil {
		response.Error(c, err)
		return
	}

	result, err := h.service.Me(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "profile updated", result)
}

// GetPublicProfile godoc
// @Summary Get public user profile
// @Description Returns public profile fields for an active user by ID.
// @Tags users
// @Produce json
// @Param id path string true "User ID"
// @Success 200 {object} response.SuccessResponseData[PublicProfileResponse]
// @Failure 404 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Router /users/{id}/profile [get]
type publicProfileWithStatsService interface {
	GetPublicProfileResponse(ctx context.Context, id, viewerID string) (PublicProfileResponse, error)
}

func (h *Handler) GetPublicProfile(c *gin.Context) {
	targetID := c.Param("id")
	if svc, ok := h.service.(publicProfileWithStatsService); ok {
		profile, err := svc.GetPublicProfileResponse(c.Request.Context(), targetID, UserIDFromContext(c))
		if err != nil {
			response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "user not found", nil))
			return
		}
		response.Success(c, http.StatusOK, "ok", profile)
		return
	}

	user, err := h.service.GetPublicProfile(c.Request.Context(), targetID)
	if err != nil {
		response.Error(c, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "user not found", nil))
		return
	}

	response.Success(c, http.StatusOK, "ok", PublicProfileResponse{
		ID:          user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		FullName:    user.DisplayName,
		AvatarURL:   user.AvatarURL,
		CreatedAt:   user.CreatedAt,
		UpdatedAt:   user.UpdatedAt,
	})
}

// extractIP returns the client IP, honoring X-Forwarded-For only when the
// immediate connection comes from a trusted proxy (mitigates IP spoofing under
// CGNAT and VPNs). Otherwise uses RemoteAddr.
func (h *Handler) extractIP(c *gin.Context) string {
	remote := c.Request.RemoteAddr
	remoteHost, _, err := net.SplitHostPort(remote)
	if err != nil {
		remoteHost = remote
	}
	remoteIP := net.ParseIP(remoteHost)
	if remoteIP != nil && h.isTrustedProxy(remoteIP) {
		if forwarded := c.GetHeader("X-Forwarded-For"); forwarded != "" {
			parts := strings.Split(forwarded, ",")
			if len(parts) > 0 {
				return strings.TrimSpace(parts[0])
			}
		}
	}
	return remoteHost
}

func (h *Handler) isTrustedProxy(ip net.IP) bool {
	for _, p := range h.trustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// RequestOTPHandler godoc
// @Summary Request OTP
// @Description Requests a one-time code sent to the user's phone number.
// @Tags auth
// @Accept json
// @Produce json
// @Param request body OtpRequestRequest true "OTP request payload"
// @Success 200 {object} response.SuccessResponseData[OtpRequestResult]
// @Failure 400 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Failure 503 {object} response.ErrorResponse
// @Router /auth/otp/request [post]
func (h *Handler) RequestOTPHandler(c *gin.Context) {
	if h.otpFlow == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil))
		return
	}

	var req OtpRequestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	purpose := req.Purpose
	if purpose == "" {
		purpose = "login"
	}

	result, err := h.otpFlow.RequestOTP(c.Request.Context(), req.Phone, req.DeviceID, h.extractIP(c), purpose)
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "verification code sent", result)
}

// VerifyOTPHandler godoc
// @Summary Verify OTP
// @Description Verifies a one-time code and either returns tokens for an existing user or a short-lived completionToken for a new user.
// @Tags auth
// @Accept json
// @Produce json
// @Param request body OtpVerifyRequest true "OTP verify payload"
// @Success 200 {object} response.SuccessResponseData[OtpVerifyResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 403 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 410 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 503 {object} response.ErrorResponse
// @Router /auth/otp/verify [post]
func (h *Handler) VerifyOTPHandler(c *gin.Context) {
	if h.otpFlow == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil))
		return
	}

	var req OtpVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	resp, err := h.otpFlow.VerifyOTP(c.Request.Context(), req.RequestID, req.Code, "", c.Request.UserAgent(), h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "verified successfully", resp)
}

// CompleteAuthHandler godoc
// @Summary Complete new-user registration after OTP verification
// @Description Completes registration for a new phone-OTP user by validating the signed completionToken, setting their username (and optional displayName), creating the account and session, and returning access + refresh tokens.
// @Tags auth
// @Accept json
// @Produce json
// @Param request body OtpCompleteRequest true "Username completion payload"
// @Success 201 {object} response.SuccessResponseData[OtpVerifyResponse]
// @Failure 400 {object} response.ErrorResponse
// @Failure 401 {object} response.ErrorResponse
// @Failure 409 {object} response.ErrorResponse
// @Failure 410 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 500 {object} response.ErrorResponse
// @Failure 503 {object} response.ErrorResponse
// @Router /auth/otp/complete [post]
func (h *Handler) CompleteAuthHandler(c *gin.Context) {
	if h.otpFlow == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil))
		return
	}

	var req OtpCompleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	resp, err := h.otpFlow.CompleteOTP(c.Request.Context(), req.CompletionToken, req.Username, req.DisplayName, c.Request.UserAgent(), h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusCreated, "registration completed successfully", resp)
}

// ResendOTPHandler godoc
// @Summary Resend OTP
// @Description Resends a one-time code (invalidates the previous request and preserves its original purpose).
// @Tags auth
// @Accept json
// @Produce json
// @Param request body OtpResendRequest true "OTP resend payload"
// @Success 200 {object} response.SuccessResponseData[OtpRequestResult]
// @Failure 400 {object} response.ErrorResponse
// @Failure 404 {object} response.ErrorResponse
// @Failure 422 {object} response.ErrorResponse
// @Failure 429 {object} response.ErrorResponse
// @Failure 503 {object} response.ErrorResponse
// @Router /auth/otp/resend [post]
func (h *Handler) ResendOTPHandler(c *gin.Context) {
	if h.otpFlow == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil))
		return
	}

	var req OtpResendRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.otpFlow.ResendOTP(c.Request.Context(), req.RequestID, req.DeviceID, h.extractIP(c), "")
	if err != nil {
		response.Error(c, err)
		return
	}

	response.Success(c, http.StatusOK, "verification code resent", result)
}
