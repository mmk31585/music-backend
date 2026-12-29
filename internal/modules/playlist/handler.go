package playlist

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/mmk31585/music-backend/internal/platform/web"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// CreatePlaylist godoc
// @Summary Create playlist
// @Description Creates a new playlist for the authenticated user.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param request body CreatePlaylistRequest true "Create playlist request"
// @Success 201 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists [post]
func (h *Handler) CreatePlaylist(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	var req CreatePlaylistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	p, err := h.service.CreatePlaylist(c.Request.Context(), req, userID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    ToPlaylistResponse(p, nil),
	})
}

// UpdatePlaylist godoc
// @Summary Update playlist
// @Description Updates an existing playlist owned by the authenticated user.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Param request body UpdatePlaylistRequest true "Update playlist request"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id} [put]
func (h *Handler) UpdatePlaylist(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	var req UpdatePlaylistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	p, err := h.service.UpdatePlaylist(c.Request.Context(), playlistID, userID, req)
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    ToPlaylistResponse(p, nil),
	})
}

// DeletePlaylist godoc
// @Summary Delete playlist
// @Description Deletes an existing playlist owned by the authenticated user.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id} [delete]
func (h *Handler) DeletePlaylist(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	if err := h.service.DeletePlaylist(c.Request.Context(), playlistID, userID); err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "playlist deleted",
	})
}

// GetPlaylist godoc
// @Summary Get playlist
// @Description Returns playlist details and tracks. Private playlists require owner access.
// @Tags playlists
// @Accept json
// @Produce json
// @Param id path string true "Playlist ID"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id} [get]
func (h *Handler) GetPlaylist(c *gin.Context) {
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	var requesterID *uuid.UUID
	if userID, ok := web.GetRequiredUserUUID(c); ok {
		requesterID = &userID
	}

	p, tracks, err := h.service.GetPlaylist(c.Request.Context(), playlistID, requesterID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	member, perms, version := h.service.ResolveAccess(c.Request.Context(), p, requesterID)
	p.Version = version

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    ToPlaylistResponseWithAccess(p, tracks, member, perms),
	})
}

// ListPublicPlaylists godoc
// @Summary List public playlists
// @Description Returns all public playlists.
// @Tags playlists
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/public [get]
func (h *Handler) ListPublicPlaylists(c *gin.Context) {
	items, err := h.service.ListPublicPlaylists(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// ListMyPlaylists godoc
// @Summary List my playlists
// @Description Returns playlists owned by the authenticated user.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/me [get]
func (h *Handler) ListMyPlaylists(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	items, err := h.service.ListMyPlaylists(c.Request.Context(), userID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// AddTrack godoc
// @Summary Add track to playlist
// @Description Adds a track to an authenticated user's playlist.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Param request body AddTrackRequest true "Add track request"
// @Success 201 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id}/tracks [post]
func (h *Handler) AddTrack(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	var req AddTrackRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TrackID == uuid.Nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	if err := h.service.AddTrackWithVersion(c.Request.Context(), playlistID, userID, req.TrackID, req.ExpectedVersion); err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"message": "track added to playlist",
	})
}

// RemoveTrack godoc
// @Summary Remove track from playlist
// @Description Removes a track from an authenticated user's playlist.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Param trackId path string true "Track ID"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id}/tracks/{trackId} [delete]
func (h *Handler) RemoveTrack(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	trackID, err := uuid.Parse(c.Param("trackId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid track id"})
		return
	}

	if err := h.service.RemoveTrack(c.Request.Context(), playlistID, userID, trackID); err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "track removed from playlist",
	})
}

// ReorderTrack godoc
// @Summary Reorder playlist track
// @Description Updates the position of a track inside an authenticated user's playlist.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Param request body ReorderTrackRequest true "Reorder track request"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id}/tracks/reorder [put]
func (h *Handler) ReorderTrack(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	var req ReorderTrackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	if err := h.service.ReorderTrackWithVersion(c.Request.Context(), playlistID, userID, req.TrackID, req.NewPosition, req.ExpectedVersion); err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "track reordered",
	})
}

// ListCollaborators godoc
// @Summary List playlist collaborators
// @Description Returns all collaborators for a playlist.
// @Tags playlists
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path string true "Playlist ID"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /playlists/{id}/collaborators [get]
func (h *Handler) ListCollaborators(c *gin.Context) {
	if _, ok := web.GetRequiredUserUUID(c); !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID := c.Param("id")

	collaborators, err := h.service.ListCollaborators(c.Request.Context(), playlistID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    collaborators,
	})
}

func (h *Handler) SetCollaborative(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}

	var req SetCollaborativeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}

	if err := h.service.SetCollaborativeByOwner(c.Request.Context(), playlistID, userID, req.Collaborative); err != nil {
		h.handleError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "playlist updated"})
}

func (h *Handler) InviteMember(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	var req InviteMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	inv, err := h.service.InviteMember(c.Request.Context(), playlistID, userID, req)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": inv})
}

func (h *Handler) ListMyInvitations(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	items, err := h.service.ListMyInvitations(c.Request.Context(), userID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

func (h *Handler) AcceptInvitation(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	invitationID, err := uuid.Parse(c.Param("invitationId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid invitation id"})
		return
	}
	inv, err := h.service.RespondInvitation(c.Request.Context(), invitationID, userID, true)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": inv})
}

func (h *Handler) DeclineInvitation(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	invitationID, err := uuid.Parse(c.Param("invitationId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid invitation id"})
		return
	}
	inv, err := h.service.RespondInvitation(c.Request.Context(), invitationID, userID, false)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": inv})
}

func (h *Handler) RevokeInvitation(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	invitationID, err := uuid.Parse(c.Param("invitationId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid invitation id"})
		return
	}
	if err := h.service.RevokeInvitation(c.Request.Context(), playlistID, invitationID, userID); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "invitation revoked"})
}

func (h *Handler) ListMembers(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	items, err := h.service.ListMembers(c.Request.Context(), playlistID, userID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

func (h *Handler) ChangeMemberRole(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	targetID, err := uuid.Parse(c.Param("userId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid user id"})
		return
	}
	var req ChangeMemberRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if err := h.service.ChangeMemberRole(c.Request.Context(), playlistID, targetID, userID, req.Role); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "member role updated"})
}

func (h *Handler) RemoveMember(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	targetID, err := uuid.Parse(c.Param("userId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid user id"})
		return
	}
	if err := h.service.RemoveMember(c.Request.Context(), playlistID, targetID, userID); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "member removed"})
}

func (h *Handler) LeavePlaylist(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	if err := h.service.LeavePlaylist(c.Request.Context(), playlistID, userID); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "left playlist"})
}

func (h *Handler) TransferOwnership(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	var req TransferOwnershipRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if err := h.service.TransferOwnership(c.Request.Context(), playlistID, userID, req.NewOwnerID); err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "ownership transferred"})
}

func (h *Handler) ListActivities(c *gin.Context) {
	userID, ok := web.GetRequiredUserUUID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}
	playlistID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid playlist id"})
		return
	}
	limit := 20
	if l, err := strconv.Atoi(c.DefaultQuery("limit", "20")); err == nil && l > 0 && l <= 100 {
		limit = l
	}
	offset := 0
	if o, err := strconv.Atoi(c.DefaultQuery("offset", "0")); err == nil && o >= 0 {
		offset = o
	}
	items, err := h.service.ListActivities(c.Request.Context(), playlistID, userID, limit, offset)
	if err != nil {
		h.handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

func (h *Handler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidPlaylistName), errors.Is(err, ErrInvalidTrackPosition), errors.Is(err, ErrInvalidRole), errors.Is(err, ErrCannotRemoveOwner):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, ErrPlaylistNotFound), errors.Is(err, ErrPlaylistTrackNotFound), errors.Is(err, ErrTrackNotFound), errors.Is(err, ErrInvitationNotFound), errors.Is(err, ErrUserNotFound), errors.Is(err, ErrNotCollaborator):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, ErrTrackAlreadyInPlaylist), errors.Is(err, ErrPlaylistVersionConflict), errors.Is(err, ErrAlreadyCollaborator), errors.Is(err, ErrAlreadyInvited):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, ErrInvitationExpired):
		c.JSON(http.StatusGone, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, ErrForbiddenPlaylistAccess):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	default:
		zap.L().Error("playlist handler error",
			zap.String("method", c.Request.Method),
			zap.String("path", c.Request.URL.Path),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "internal server error"})
	}
}
