package auth

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

// RequestPhoneChangeHandler initiates a multi-step phone change by verifying
// uniqueness of new_phone and sending an OTP to the user's current phone.
func (h *Handler) RequestPhoneChangeHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req RequestPhoneChangeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	res, err := h.lifecycle.RequestPhoneChange(c.Request.Context(), userID, req.NewPhone, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusCreated, "verification code sent to current phone", res)
}

// VerifyCurrentPhoneChangeHandler verifies the OTP sent to the current phone
// and triggers sending an OTP to the requested new phone.
func (h *Handler) VerifyCurrentPhoneChangeHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req VerifyPhoneChangeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	res, err := h.lifecycle.VerifyCurrentPhoneChange(c.Request.Context(), userID, req.RequestID, req.Code, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "current phone verified; verification code sent to new phone", res)
}

// VerifyNewPhoneChangeHandler verifies the OTP sent to the new phone and
// atomically updates users.phone and marks the request COMPLETED.
func (h *Handler) VerifyNewPhoneChangeHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req VerifyPhoneChangeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	res, err := h.lifecycle.VerifyNewPhoneChange(c.Request.Context(), userID, req.RequestID, req.Code, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "phone number updated", res)
}

// CancelPhoneChangeHandler cancels any pending phone change request for the user.
func (h *Handler) CancelPhoneChangeHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	res, err := h.lifecycle.CancelPhoneChange(c.Request.Context(), userID, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "phone change cancelled", res)
}

// CreateDeletionRequestHandler schedules account deletion (+7 days) and
// revokes all active sessions for the user.
func (h *Handler) CreateDeletionRequestHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req CreateDeletionRequestInput
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}
	if h.validator != nil {
		if err := h.validator.Struct(req); err != nil {
			response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
			return
		}
	}

	res, err := h.lifecycle.RequestAccountDeletion(c.Request.Context(), userID, req.Reason, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusCreated, "account deletion scheduled", res)
}

// GetDeletionRequestHandler returns the user's active or latest deletion request.
func (h *Handler) GetDeletionRequestHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	res, err := h.lifecycle.GetAccountDeletionRequest(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "deletion request retrieved", res)
}

// CancelDeletionRequestHandler cancels a pending account deletion request.
func (h *Handler) CancelDeletionRequestHandler(c *gin.Context) {
	if h.lifecycle == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "account lifecycle service is not configured", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	res, err := h.lifecycle.CancelAccountDeletionRequest(c.Request.Context(), userID, h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "account deletion cancelled", res)
}
