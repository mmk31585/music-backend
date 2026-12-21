package reporting

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/mmk31585/music-backend/internal/modules/auth"
)

type Handler struct {
	service ServiceInterface
}

func NewHandler(service ServiceInterface) *Handler {
	return &Handler{service: service}
}

func (h *Handler) CreateContentReport(c *gin.Context) {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		response.Error(c, auth.ErrUnauthorized())
		return
	}

	var req CreateContentReportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	detail, err := h.service.CreateContentReport(c.Request.Context(), userID, req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusCreated, "report submitted", detail)
}

func (h *Handler) CreateFeedback(c *gin.Context) {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		response.Error(c, auth.ErrUnauthorized())
		return
	}

	var req CreateFeedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	detail, err := h.service.CreateFeedback(c.Request.Context(), userID, req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusCreated, "feedback submitted", detail)
}

func (h *Handler) ListMyReports(c *gin.Context) {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		response.Error(c, auth.ErrUnauthorized())
		return
	}

	page, pageSize := parsePagination(c)
	res, err := h.service.ListUserReports(c.Request.Context(), userID, page, pageSize)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "reports retrieved", res)
}

func (h *Handler) GetMyReport(c *gin.Context) {
	userID := auth.UserIDFromContext(c)
	if userID == "" {
		response.Error(c, auth.ErrUnauthorized())
		return
	}

	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "report id is required", nil))
		return
	}

	detail, err := h.service.GetUserReport(c.Request.Context(), userID, id)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "report retrieved", detail)
}

func (h *Handler) AdminListReports(c *gin.Context) {
	page, pageSize := parsePagination(c)
	filter := ListReportsFilter{
		Status:     c.Query("status"),
		ReportType: c.Query("report_type"),
		Category:   c.Query("category"),
		Page:       page,
		PageSize:   pageSize,
	}

	res, err := h.service.AdminListReports(c.Request.Context(), filter)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "reports retrieved", res)
}

func (h *Handler) AdminGetReport(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "report id is required", nil))
		return
	}

	detail, err := h.service.AdminGetReport(c.Request.Context(), id)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "report retrieved", detail)
}

func (h *Handler) AdminUpdateReportStatus(c *gin.Context) {
	adminID := auth.UserIDFromContext(c)
	if adminID == "" {
		response.Error(c, auth.ErrUnauthorized())
		return
	}

	id := c.Param("id")
	if id == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "report id is required", nil))
		return
	}

	var req UpdateReportStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid request body: "+err.Error(), nil))
		return
	}

	detail, err := h.service.AdminUpdateStatus(c.Request.Context(), adminID, id, req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, http.StatusOK, "report status updated", detail)
}

func parsePagination(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	return page, pageSize
}
