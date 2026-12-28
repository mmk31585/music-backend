package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

// GoogleLoginHandler handles POST /api/v1/auth/google.
func (h *Handler) GoogleLoginHandler(c *gin.Context) {
	if h.googleAuth == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google login is not available", nil))
		return
	}

	var req GoogleLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body", nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	result, err := h.googleAuth.LoginWithGoogle(c.Request.Context(), req.IDToken, c.Request.UserAgent(), h.extractIP(c))
	if err != nil {
		response.Error(c, err)
		return
	}

	status := http.StatusOK
	if result.IsNewUser {
		status = http.StatusCreated
	}
	response.Success(c, status, "google login successful", result)
}

// ListAuthProvidersHandler handles GET /api/v1/auth/providers.
func (h *Handler) ListAuthProvidersHandler(c *gin.Context) {
	if h.googleAuth == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "auth providers not available", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	providers, err := h.googleAuth.ListProviders(c.Request.Context(), userID)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "auth providers", gin.H{"providers": providers})
}

// LinkGoogleHandler handles POST /api/v1/auth/providers/google/link.
func (h *Handler) LinkGoogleHandler(c *gin.Context) {
	if h.googleAuth == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google linking is not available", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	var req GoogleLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body", nil))
		return
	}
	if err := h.validator.Struct(req); err != nil {
		response.Error(c, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "validation failed: "+err.Error(), nil))
		return
	}

	if err := h.googleAuth.LinkGoogle(c.Request.Context(), userID, req.IDToken); err != nil {
		response.Error(c, err)
		return
	}
	response.Success[any](c, http.StatusOK, "google account linked", nil)
}

// UnlinkGoogleHandler handles DELETE /api/v1/auth/providers/google.
func (h *Handler) UnlinkGoogleHandler(c *gin.Context) {
	if h.googleAuth == nil {
		response.Error(c, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google unlinking is not available", nil))
		return
	}
	userID := UserIDFromContext(c)
	if userID == "" {
		response.Error(c, ErrUnauthorized())
		return
	}

	if err := h.googleAuth.UnlinkGoogle(c.Request.Context(), userID); err != nil {
		response.Error(c, err)
		return
	}
	response.Success[any](c, http.StatusOK, "google account unlinked", nil)
}
