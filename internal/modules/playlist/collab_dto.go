package playlist

import "github.com/google/uuid"

type CollaboratorRequest struct {
	UserID string `json:"user_id" binding:"required"`
}

type CollaboratorResponse struct {
	UserID    string `json:"user_id"`
	AddedAt   string `json:"added_at"`
	IsCreator bool   `json:"is_creator"`
}

type CollaboratorsListResponse struct {
	Collaborators []CollaboratorResponse `json:"collaborators"`
}

type InviteMemberRequest struct {
	Username string     `json:"username"`
	UserID   *uuid.UUID `json:"user_id"`
	Role     string     `json:"role"`
}

type ChangeMemberRoleRequest struct {
	Role string `json:"role" binding:"required"`
}

type TransferOwnershipRequest struct {
	NewOwnerID uuid.UUID `json:"new_owner_id" binding:"required"`
}
