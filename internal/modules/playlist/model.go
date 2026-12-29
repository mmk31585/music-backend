package playlist

import (
	"time"

	"github.com/google/uuid"
)

const (
	RoleOwner  = "OWNER"
	RoleEditor = "EDITOR"
	RoleViewer = "VIEWER"

	MemberStatusActive  = "ACTIVE"
	MemberStatusLeft    = "LEFT"
	MemberStatusRevoked = "REVOKED"

	InviteStatusInvited  = "INVITED"
	InviteStatusAccepted = "ACCEPTED"
	InviteStatusDeclined = "DECLINED"
	InviteStatusRevoked  = "REVOKED"

	ActionPlaylistCreated       = "playlist.created"
	ActionPlaylistUpdated       = "playlist.updated"
	ActionCollaborationEnabled  = "collaboration.enabled"
	ActionCollaborationDisabled = "collaboration.disabled"
	ActionMemberInvited         = "member.invited"
	ActionMemberJoined          = "member.joined"
	ActionMemberLeft            = "member.left"
	ActionMemberRemoved         = "member.removed"
	ActionMemberRoleChanged     = "member.role_changed"
	ActionTrackAdded            = "track.added"
	ActionTrackRemoved          = "track.removed"
	ActionTrackReordered        = "track.reordered"
	ActionOwnershipTransferred  = "ownership.transferred"
)

type Playlist struct {
	ID              uuid.UUID `json:"id"`
	UserID          uuid.UUID `json:"user_id"`
	OwnerID         uuid.UUID `json:"owner_id"`
	Name            string    `json:"name"`
	Description     *string   `json:"description,omitempty"`
	CoverURL        *string   `json:"cover_url,omitempty"`
	IsPublic        bool      `json:"is_public"`
	IsCollaborative bool      `json:"is_collaborative"`
	Version         int       `json:"version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type PlaylistTrack struct {
	ID         uuid.UUID  `json:"id"`
	PlaylistID uuid.UUID  `json:"playlist_id"`
	TrackID    uuid.UUID  `json:"track_id"`
	AddedBy    *uuid.UUID `json:"added_by,omitempty"`
	Position   int        `json:"position"`
	AddedAt    time.Time  `json:"added_at"`
}

type PlaylistTrackItem struct {
	ID              uuid.UUID  `json:"id"`
	PlaylistTrackID uuid.UUID  `json:"playlist_track_id"`
	TrackID         uuid.UUID  `json:"track_id"`
	Position        int        `json:"position"`
	Title           string     `json:"title"`
	ArtistID        *uuid.UUID `json:"artist_id,omitempty"`
	ArtistName      *string    `json:"artist_name,omitempty"`
	AlbumID         *uuid.UUID `json:"album_id,omitempty"`
	AlbumTitle      *string    `json:"album_title,omitempty"`
	CoverURL        *string    `json:"cover_url,omitempty"`
	CoverKey        *string    `json:"-"`
	AudioURL        *string    `json:"audio_url,omitempty"`
	DurationSeconds *int       `json:"duration_seconds,omitempty"`
	DurationSec     *int       `json:"duration_sec,omitempty"`
	Genre           *string    `json:"genre,omitempty"`
	IsLiked         bool       `json:"is_liked"`
	AddedBy         *uuid.UUID `json:"added_by,omitempty"`
	AddedByUsername *string    `json:"added_by_username,omitempty"`
}

type PlaylistPermissions struct {
	CanEditTracks    bool `json:"can_edit_tracks"`
	CanEditDetails   bool `json:"can_edit_details"`
	CanInviteMembers bool `json:"can_invite_members"`
	CanManageMembers bool `json:"can_manage_members"`
	CanViewHistory   bool `json:"can_view_history"`
}

type CurrentUserMembership struct {
	Role   string `json:"role"`
	Status string `json:"status"`
}

type PlaylistMember struct {
	UserID    string  `json:"user_id"`
	Username  string  `json:"username"`
	AvatarURL string  `json:"avatar_url"`
	Role      string  `json:"role"`
	Status    string  `json:"status"`
	JoinedAt  string  `json:"joined_at"`
}

type PlaylistInvitation struct {
	ID           string  `json:"id"`
	PlaylistID   string  `json:"playlist_id"`
	PlaylistName string  `json:"playlist_name,omitempty"`
	InviterID    string  `json:"inviter_id"`
	InviterName  string  `json:"inviter_name,omitempty"`
	InviteeID    *string `json:"invitee_id,omitempty"`
	InviteeName  string  `json:"invitee_name,omitempty"`
	Role         string  `json:"role"`
	Status       string  `json:"status"`
	ExpiresAt    string  `json:"expires_at"`
	CreatedAt    string  `json:"created_at"`
}

type PlaylistActivity struct {
	ID         string  `json:"id"`
	PlaylistID string  `json:"playlist_id"`
	ActorID    *string `json:"actor_id,omitempty"`
	ActorName  string  `json:"actor_name"`
	Action     string  `json:"action"`
	TargetType *string `json:"target_type,omitempty"`
	TargetID   *string `json:"target_id,omitempty"`
	Metadata   string  `json:"metadata"`
	CreatedAt  string  `json:"created_at"`
}
