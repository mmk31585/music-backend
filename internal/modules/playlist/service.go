package playlist

import (
	"context"
	"errors"
	"strings"

	"github.com/mmk31585/music-backend/internal/platform/events"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"

	"github.com/google/uuid"
)

var (
	ErrForbiddenPlaylistAccess = errors.New("forbidden playlist access")
	ErrInvalidTrackPosition    = errors.New("invalid track position")
	ErrInvalidPlaylistName     = errors.New("invalid playlist name")
)

type RepositoryInterface interface {
	CreatePlaylist(ctx context.Context, req CreatePlaylistRequest, userID uuid.UUID) (Playlist, error)
	UpdatePlaylist(ctx context.Context, playlistID, userID uuid.UUID, req UpdatePlaylistRequest) (Playlist, error)
	DeletePlaylist(ctx context.Context, playlistID, userID uuid.UUID) error
	GetPlaylistByID(ctx context.Context, playlistID uuid.UUID) (Playlist, error)
	ListPlaylistTracks(ctx context.Context, playlistID uuid.UUID) ([]PlaylistTrackItem, error)
	ListPublicPlaylists(ctx context.Context) ([]PlaylistListItemResponse, error)
	ListUserPlaylists(ctx context.Context, userID uuid.UUID) ([]PlaylistListItemResponse, error)
	AddTrack(ctx context.Context, playlistID, trackID, userID uuid.UUID) error
	RemoveTrack(ctx context.Context, playlistID, trackID, userID uuid.UUID) error
	ReorderTrack(ctx context.Context, playlistID, trackID uuid.UUID, newPosition int, userID uuid.UUID) error
	IsCollaborator(ctx context.Context, playlistID, userID string) (bool, error)
	IsCollaborativePlaylist(ctx context.Context, playlistID string) (bool, error)
	SetCollaborative(ctx context.Context, playlistID string, collab bool) error
	AddCollaborator(ctx context.Context, playlistID, userID string) error
	RemoveCollaborator(ctx context.Context, playlistID, userID string) error
	ListCollaborators(ctx context.Context, playlistID string) ([]CollaboratorResponse, error)
}

type enrichedTracksRepo interface {
	ListPlaylistTracksForUser(ctx context.Context, playlistID uuid.UUID, userID *uuid.UUID) ([]PlaylistTrackItem, error)
}

type Service struct {
	repo      RepositoryInterface
	publisher events.Publisher
	storage   platformstorage.Storage
}

func NewService(repo RepositoryInterface) *Service {
	return &Service{repo: repo}
}

// NewServiceWithPublisher wires an event publisher so playlist.created is
// emitted to the bus/outbox (analytics + notifications).
func NewServiceWithPublisher(repo RepositoryInterface, publisher events.Publisher) *Service {
	return &Service{repo: repo, publisher: publisher}
}

// SetStorage wires object storage so cover keys and legacy presigned URLs are
// resolved into fresh loadable URLs at read time.
func (s *Service) SetStorage(st platformstorage.Storage) {
	s.storage = st
}

func (s *Service) resolvePlaylistTracks(ctx context.Context, tracks []PlaylistTrackItem) []PlaylistTrackItem {
	for i := range tracks {
		if tracks[i].ID == uuid.Nil {
			tracks[i].ID = tracks[i].TrackID
		}
		if tracks[i].TrackID == uuid.Nil {
			tracks[i].TrackID = tracks[i].ID
		}
		if tracks[i].DurationSec == nil && tracks[i].DurationSeconds != nil {
			v := *tracks[i].DurationSeconds
			tracks[i].DurationSec = &v
		} else if tracks[i].DurationSeconds == nil && tracks[i].DurationSec != nil {
			v := *tracks[i].DurationSec
			tracks[i].DurationSeconds = &v
		}
		if s.storage != nil {
			tracks[i].CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, tracks[i].CoverKey, tracks[i].CoverURL)
		}
		if tracks[i].AudioURL != nil && platformstorage.IsPresignedURL(*tracks[i].AudioURL) {
			streamPath := "/api/v1/player/tracks/" + tracks[i].TrackID.String() + "/stream"
			tracks[i].AudioURL = &streamPath
		}
	}
	return tracks
}

func (s *Service) CreatePlaylist(ctx context.Context, req CreatePlaylistRequest, userID uuid.UUID) (Playlist, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return Playlist{}, ErrInvalidPlaylistName
	}

	playlist, err := s.repo.CreatePlaylist(ctx, req, userID)
	if err != nil {
		return Playlist{}, err
	}

	// Best-effort: playlist creation must not fail because the bus is down.
	if s.publisher != nil {
		if err := s.publisher.Publish(ctx, events.PlaylistCreatedEvent{
			BaseEvent:  events.NewBaseEvent(),
			UserID:     userID,
			PlaylistID: playlist.ID,
			Name:       playlist.Name,
			IsPublic:   playlist.IsPublic,
		}); err != nil {
			// swallow: the playlist was already created
		}
	}

	return playlist, nil
}

func (s *Service) UpdatePlaylist(ctx context.Context, playlistID, userID uuid.UUID, req UpdatePlaylistRequest) (Playlist, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return Playlist{}, ErrInvalidPlaylistName
	}

	return s.repo.UpdatePlaylist(ctx, playlistID, userID, req)
}

func (s *Service) DeletePlaylist(ctx context.Context, playlistID, userID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != userID {
		return ErrForbiddenPlaylistAccess
	}
	return s.repo.DeletePlaylist(ctx, playlistID, userID)
}

func (s *Service) GetPlaylist(ctx context.Context, playlistID uuid.UUID, requesterID *uuid.UUID) (Playlist, []PlaylistTrackItem, error) {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return Playlist{}, nil, err
	}

	if !p.IsPublic {
		if requesterID == nil || *requesterID != p.UserID {
			// Check if the requester is a collaborator on a collaborative playlist
			if requesterID != nil {
				isCollab, checkErr := s.repo.IsCollaborator(ctx, playlistID.String(), requesterID.String())
				if checkErr == nil && isCollab {
					// Collaborator gets access
				} else {
					return Playlist{}, nil, ErrForbiddenPlaylistAccess
				}
			} else {
				return Playlist{}, nil, ErrForbiddenPlaylistAccess
			}
		}
	}

	var tracks []PlaylistTrackItem
	if er, ok := s.repo.(enrichedTracksRepo); ok {
		tracks, err = er.ListPlaylistTracksForUser(ctx, playlistID, requesterID)
	} else if cr, ok := s.repo.(CollabRepository); ok {
		tracks, err = cr.ListPlaylistTracksWithAttribution(ctx, playlistID)
	} else {
		tracks, err = s.repo.ListPlaylistTracks(ctx, playlistID)
	}
	if err != nil {
		return Playlist{}, nil, err
	}

	if s.storage != nil {
		p.CoverURL = platformstorage.ResolveCoverURLPtr(ctx, s.storage, nil, p.CoverURL)
	}
	tracks = s.resolvePlaylistTracks(ctx, tracks)

	return p, tracks, nil
}

func (s *Service) ListPublicPlaylists(ctx context.Context) ([]PlaylistListItemResponse, error) {
	return s.repo.ListPublicPlaylists(ctx)
}

func (s *Service) ListMyPlaylists(ctx context.Context, userID uuid.UUID) ([]PlaylistListItemResponse, error) {
	return s.repo.ListUserPlaylists(ctx, userID)
}

func (s *Service) AddTrack(ctx context.Context, playlistID, userID, trackID uuid.UUID) error {
	return s.AddTrackWithVersion(ctx, playlistID, userID, trackID, nil)
}

func (s *Service) AddTrackWithVersion(ctx context.Context, playlistID, userID, trackID uuid.UUID, expectedVersion *int) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if !s.canEditTracks(ctx, p, userID) {
		return ErrForbiddenPlaylistAccess
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		_, err := cr.AddTrackVersioned(ctx, playlistID, trackID, userID, expectedVersion)
		return err
	}
	return s.repo.AddTrack(ctx, playlistID, trackID, userID)
}

func (s *Service) RemoveTrack(ctx context.Context, playlistID, userID, trackID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if !s.canEditTracks(ctx, p, userID) {
		return ErrForbiddenPlaylistAccess
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		_, err := cr.RemoveTrackVersioned(ctx, playlistID, trackID, userID)
		return err
	}
	return s.repo.RemoveTrack(ctx, playlistID, trackID, userID)
}

func (s *Service) ReorderTrack(ctx context.Context, playlistID, userID, trackID uuid.UUID, newPosition int) error {
	return s.ReorderTrackWithVersion(ctx, playlistID, userID, trackID, newPosition, nil)
}

func (s *Service) ReorderTrackWithVersion(ctx context.Context, playlistID, userID, trackID uuid.UUID, newPosition int, expectedVersion *int) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if !s.canEditTracks(ctx, p, userID) {
		return ErrForbiddenPlaylistAccess
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		_, err := cr.ReorderTrackVersioned(ctx, playlistID, trackID, userID, newPosition, expectedVersion)
		return err
	}
	return s.repo.ReorderTrack(ctx, playlistID, trackID, newPosition, userID)
}

func (s *Service) canEditTracks(ctx context.Context, p Playlist, userID uuid.UUID) bool {
	if p.UserID == userID {
		return true
	}
	if !p.IsCollaborative {
		return false
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		role, status, err := cr.GetMemberRoleAndStatus(ctx, p.ID, userID)
		return err == nil && status == MemberStatusActive && (role == RoleEditor || role == RoleOwner)
	}
	isCollab, err := s.repo.IsCollaborator(ctx, p.ID.String(), userID.String())
	return err == nil && isCollab
}

func (s *Service) ResolveAccess(ctx context.Context, p Playlist, requesterID *uuid.UUID) (*CurrentUserMembership, *PlaylistPermissions, int) {
	version := p.Version
	if version <= 0 {
		version = 1
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		if v, err := cr.GetPlaylistVersion(ctx, p.ID); err == nil && v > 0 {
			version = v
		}
	}

	if requesterID == nil {
		return nil, &PlaylistPermissions{}, version
	}
	if *requesterID == p.UserID {
		return &CurrentUserMembership{Role: RoleOwner, Status: MemberStatusActive}, &PlaylistPermissions{
			CanEditTracks:    true,
			CanEditDetails:   true,
			CanInviteMembers: true,
			CanManageMembers: true,
			CanViewHistory:   true,
		}, version
	}

	if cr, ok := s.repo.(CollabRepository); ok {
		role, status, err := cr.GetMemberRoleAndStatus(ctx, p.ID, *requesterID)
		if err == nil && status == MemberStatusActive {
			canEdit := p.IsCollaborative && (role == RoleEditor || role == RoleOwner)
			return &CurrentUserMembership{Role: role, Status: status}, &PlaylistPermissions{
				CanEditTracks:  canEdit,
				CanViewHistory: true,
			}, version
		}
	}

	return nil, &PlaylistPermissions{}, version
}

func (s *Service) SetCollaborativeByOwner(ctx context.Context, playlistID, actorID uuid.UUID, collab bool) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != actorID {
		return ErrForbiddenPlaylistAccess
	}
	if cr, ok := s.repo.(CollabRepository); ok {
		return cr.SetCollaborativeWithAudit(ctx, playlistID, actorID, collab)
	}
	return s.repo.SetCollaborative(ctx, playlistID.String(), collab)
}

func (s *Service) InviteMember(ctx context.Context, playlistID, actorID uuid.UUID, req InviteMemberRequest) (PlaylistInvitation, error) {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return PlaylistInvitation{}, err
	}
	if p.UserID != actorID {
		return PlaylistInvitation{}, ErrForbiddenPlaylistAccess
	}
	role := strings.ToUpper(strings.TrimSpace(req.Role))
	if role == "" {
		role = RoleEditor
	}
	if role != RoleEditor && role != RoleViewer {
		return PlaylistInvitation{}, ErrInvalidRole
	}

	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return PlaylistInvitation{}, ErrForbiddenPlaylistAccess
	}

	var inviteeID uuid.UUID
	if req.UserID != nil && *req.UserID != uuid.Nil {
		inviteeID = *req.UserID
	} else if strings.TrimSpace(req.Username) != "" {
		id, err := cr.ResolveUserIDByUsername(ctx, req.Username)
		if err != nil {
			return PlaylistInvitation{}, err
		}
		inviteeID = id
	} else {
		return PlaylistInvitation{}, ErrUserNotFound
	}

	if inviteeID == p.UserID {
		return PlaylistInvitation{}, ErrAlreadyCollaborator
	}

	return cr.CreateInvitation(ctx, playlistID, actorID, inviteeID, role)
}

func (s *Service) ListMyInvitations(ctx context.Context, userID uuid.UUID) ([]PlaylistInvitation, error) {
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return []PlaylistInvitation{}, nil
	}
	return cr.ListUserInvitations(ctx, userID)
}

func (s *Service) RespondInvitation(ctx context.Context, invitationID, userID uuid.UUID, accept bool) (PlaylistInvitation, error) {
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return PlaylistInvitation{}, ErrInvitationNotFound
	}
	return cr.RespondInvitation(ctx, invitationID, userID, accept)
}

func (s *Service) RevokeInvitation(ctx context.Context, playlistID, invitationID, actorID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != actorID {
		return ErrForbiddenPlaylistAccess
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return ErrInvitationNotFound
	}
	return cr.RevokeInvitation(ctx, playlistID, invitationID, actorID)
}

func (s *Service) ListMembers(ctx context.Context, playlistID, requesterID uuid.UUID) ([]PlaylistMember, error) {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	if !p.IsPublic && p.UserID != requesterID {
		isCollab, _ := s.repo.IsCollaborator(ctx, playlistID.String(), requesterID.String())
		if !isCollab {
			return nil, ErrForbiddenPlaylistAccess
		}
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return []PlaylistMember{}, nil
	}
	return cr.ListMembers(ctx, playlistID)
}

func (s *Service) ChangeMemberRole(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID, role string) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != actorID {
		return ErrForbiddenPlaylistAccess
	}
	role = strings.ToUpper(strings.TrimSpace(role))
	if role != RoleEditor && role != RoleViewer {
		return ErrInvalidRole
	}
	if targetUserID == p.UserID {
		return ErrCannotRemoveOwner
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return ErrNotCollaborator
	}
	return cr.ChangeMemberRole(ctx, playlistID, targetUserID, actorID, role)
}

func (s *Service) RemoveMember(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != actorID {
		return ErrForbiddenPlaylistAccess
	}
	if targetUserID == p.UserID {
		return ErrCannotRemoveOwner
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return ErrNotCollaborator
	}
	return cr.RemoveMember(ctx, playlistID, targetUserID, actorID, false)
}

func (s *Service) LeavePlaylist(ctx context.Context, playlistID, userID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID == userID {
		return ErrCannotRemoveOwner
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return ErrNotCollaborator
	}
	return cr.RemoveMember(ctx, playlistID, userID, userID, true)
}

func (s *Service) TransferOwnership(ctx context.Context, playlistID, actorID, newOwnerID uuid.UUID) error {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return err
	}
	if p.UserID != actorID {
		return ErrForbiddenPlaylistAccess
	}
	if newOwnerID == actorID {
		return nil
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return ErrNotCollaborator
	}
	return cr.TransferOwnership(ctx, playlistID, actorID, newOwnerID)
}

func (s *Service) ListActivities(ctx context.Context, playlistID, requesterID uuid.UUID, limit, offset int) ([]PlaylistActivity, error) {
	p, err := s.repo.GetPlaylistByID(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	if p.UserID != requesterID {
		isCollab, _ := s.repo.IsCollaborator(ctx, playlistID.String(), requesterID.String())
		if !isCollab {
			return nil, ErrForbiddenPlaylistAccess
		}
	}
	cr, ok := s.repo.(CollabRepository)
	if !ok {
		return []PlaylistActivity{}, nil
	}
	return cr.ListActivities(ctx, playlistID, limit, offset)
}

// Collaborator delegation methods
func (s *Service) IsCollaborator(ctx context.Context, playlistID, userID string) (bool, error) {
	return s.repo.IsCollaborator(ctx, playlistID, userID)
}

func (s *Service) IsCollaborativePlaylist(ctx context.Context, playlistID string) (bool, error) {
	return s.repo.IsCollaborativePlaylist(ctx, playlistID)
}

func (s *Service) SetCollaborative(ctx context.Context, playlistID string, collab bool) error {
	return s.repo.SetCollaborative(ctx, playlistID, collab)
}

func (s *Service) AddCollaborator(ctx context.Context, playlistID, userID string) error {
	return s.repo.AddCollaborator(ctx, playlistID, userID)
}

func (s *Service) RemoveCollaborator(ctx context.Context, playlistID, userID string) error {
	return s.repo.RemoveCollaborator(ctx, playlistID, userID)
}

func (s *Service) ListCollaborators(ctx context.Context, playlistID string) ([]CollaboratorResponse, error) {
	return s.repo.ListCollaborators(ctx, playlistID)
}

func (s *Service) ListPlaylistTracks(ctx context.Context, playlistID string) ([]PlaylistTrackItem, error) {
	pid, err := uuid.Parse(playlistID)
	if err != nil {
		return nil, err
	}
	tracks, err := s.repo.ListPlaylistTracks(ctx, pid)
	if err != nil {
		return nil, err
	}
	return s.resolvePlaylistTracks(ctx, tracks), nil
}
