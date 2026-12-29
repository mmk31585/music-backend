package playlist

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestService_CollabValidationAndDelegations(t *testing.T) {
	ownerID := uuid.New()
	otherID := uuid.New()
	stranger := uuid.New()
	playlistID := uuid.New()

	p := Playlist{
		ID:              playlistID,
		UserID:          ownerID,
		Name:            "Collab Mix",
		IsPublic:        false,
		IsCollaborative: true,
		Version:         3,
	}

	repo := new(mockRepo)
	svc := NewService(repo)
	ctx := context.Background()

	// SetCollaborativeByOwner
	repo.On("GetPlaylistByID", ctx, playlistID).Return(p, nil)
	repo.On("SetCollaborative", ctx, playlistID.String(), true).Return(nil)
	repo.On("IsCollaborator", ctx, playlistID.String(), stranger.String()).Return(false, nil)
	repo.On("IsCollaborator", ctx, playlistID.String(), otherID.String()).Return(true, nil)
	repo.On("IsCollaborativePlaylist", ctx, playlistID.String()).Return(true, nil)
	repo.On("AddCollaborator", ctx, playlistID.String(), otherID.String()).Return(nil)
	repo.On("RemoveCollaborator", ctx, playlistID.String(), otherID.String()).Return(nil)
	repo.On("ListCollaborators", ctx, playlistID.String()).Return([]CollaboratorResponse{}, nil)

	require.ErrorIs(t, svc.SetCollaborativeByOwner(ctx, playlistID, otherID, false), ErrForbiddenPlaylistAccess)
	require.NoError(t, svc.SetCollaborativeByOwner(ctx, playlistID, ownerID, true))

	// InviteMember guards (non-CollabRepository)
	_, err := svc.InviteMember(ctx, playlistID, otherID, InviteMemberRequest{Role: RoleEditor})
	require.ErrorIs(t, err, ErrForbiddenPlaylistAccess)
	_, err = svc.InviteMember(ctx, playlistID, ownerID, InviteMemberRequest{Role: "INVALID"})
	require.ErrorIs(t, err, ErrInvalidRole)
	_, err = svc.InviteMember(ctx, playlistID, ownerID, InviteMemberRequest{Role: RoleEditor})
	require.ErrorIs(t, err, ErrForbiddenPlaylistAccess)

	// ListMyInvitations / RespondInvitation / RevokeInvitation
	invs, err := svc.ListMyInvitations(ctx, ownerID)
	require.NoError(t, err)
	assert.Empty(t, invs)
	_, err = svc.RespondInvitation(ctx, uuid.New(), ownerID, true)
	require.ErrorIs(t, err, ErrInvitationNotFound)
	require.ErrorIs(t, svc.RevokeInvitation(ctx, playlistID, uuid.New(), otherID), ErrForbiddenPlaylistAccess)
	require.ErrorIs(t, svc.RevokeInvitation(ctx, playlistID, uuid.New(), ownerID), ErrInvitationNotFound)

	// ChangeMemberRole / RemoveMember / LeavePlaylist / TransferOwnership
	require.ErrorIs(t, svc.ChangeMemberRole(ctx, playlistID, otherID, otherID, RoleViewer), ErrForbiddenPlaylistAccess)
	require.ErrorIs(t, svc.ChangeMemberRole(ctx, playlistID, otherID, ownerID, "BAD"), ErrInvalidRole)
	require.ErrorIs(t, svc.ChangeMemberRole(ctx, playlistID, ownerID, ownerID, RoleViewer), ErrCannotRemoveOwner)
	require.ErrorIs(t, svc.ChangeMemberRole(ctx, playlistID, otherID, ownerID, RoleViewer), ErrNotCollaborator)

	require.ErrorIs(t, svc.RemoveMember(ctx, playlistID, otherID, otherID), ErrForbiddenPlaylistAccess)
	require.ErrorIs(t, svc.RemoveMember(ctx, playlistID, ownerID, ownerID), ErrCannotRemoveOwner)
	require.ErrorIs(t, svc.RemoveMember(ctx, playlistID, otherID, ownerID), ErrNotCollaborator)

	require.ErrorIs(t, svc.LeavePlaylist(ctx, playlistID, ownerID), ErrCannotRemoveOwner)
	require.ErrorIs(t, svc.LeavePlaylist(ctx, playlistID, otherID), ErrNotCollaborator)

	require.ErrorIs(t, svc.TransferOwnership(ctx, playlistID, otherID, stranger), ErrForbiddenPlaylistAccess)
	require.NoError(t, svc.TransferOwnership(ctx, playlistID, ownerID, ownerID))
	require.ErrorIs(t, svc.TransferOwnership(ctx, playlistID, ownerID, otherID), ErrNotCollaborator)

	// ListMembers / ListActivities
	_, err = svc.ListMembers(ctx, playlistID, stranger)
	require.ErrorIs(t, err, ErrForbiddenPlaylistAccess)
	members, err := svc.ListMembers(ctx, playlistID, ownerID)
	require.NoError(t, err)
	assert.Empty(t, members)

	_, err = svc.ListActivities(ctx, playlistID, stranger, 10, 0)
	require.ErrorIs(t, err, ErrForbiddenPlaylistAccess)
	acts, err := svc.ListActivities(ctx, playlistID, otherID, 10, 0)
	require.NoError(t, err)
	assert.Empty(t, acts)

	// Collaborator delegations
	ok, err := svc.IsCollaborator(ctx, playlistID.String(), otherID.String())
	require.NoError(t, err)
	assert.True(t, ok)
	collab, err := svc.IsCollaborativePlaylist(ctx, playlistID.String())
	require.NoError(t, err)
	assert.True(t, collab)
	require.NoError(t, svc.SetCollaborative(ctx, playlistID.String(), true))
	require.NoError(t, svc.AddCollaborator(ctx, playlistID.String(), otherID.String()))
	require.NoError(t, svc.RemoveCollaborator(ctx, playlistID.String(), otherID.String()))
	collabs, err := svc.ListCollaborators(ctx, playlistID.String())
	require.NoError(t, err)
	assert.Empty(t, collabs)

	// ListPlaylistTracks invalid UUID
	_, err = svc.ListPlaylistTracks(ctx, "not-a-uuid")
	require.Error(t, err)

	// ResolveAccess nil requester
	mem, perms, ver := svc.ResolveAccess(ctx, p, nil)
	assert.Nil(t, mem)
	assert.False(t, perms.CanEditTracks)
	assert.Equal(t, 3, ver)

	// ResolveAccess non-collab repo owner
	mem, perms, ver = svc.ResolveAccess(ctx, p, &ownerID)
	require.NotNil(t, mem)
	assert.Equal(t, RoleOwner, mem.Role)
	assert.True(t, perms.CanEditTracks)
	assert.Equal(t, 3, ver)

	repo.AssertExpectations(t)
}

func TestService_ResolvePlaylistTracks_NormalizesIDsAndDuration(t *testing.T) {
	svc := NewService(nil)
	tid := uuid.New()
	dur := 180
	presigned := "https://s3.example.com/file.mp3?X-Amz-Signature=abc"
	tracks := svc.resolvePlaylistTracks(context.Background(), []PlaylistTrackItem{
		{ID: tid, DurationSeconds: &dur, AudioURL: &presigned},
		{TrackID: tid, DurationSec: &dur},
	})
	require.Len(t, tracks, 2)
	assert.Equal(t, tid, tracks[0].TrackID)
	require.NotNil(t, tracks[0].DurationSec)
	assert.Equal(t, 180, *tracks[0].DurationSec)
	require.NotNil(t, tracks[0].AudioURL)
	assert.Contains(t, *tracks[0].AudioURL, "/api/v1/player/tracks/"+tid.String()+"/stream")
	assert.Equal(t, tid, tracks[1].ID)
	require.NotNil(t, tracks[1].DurationSeconds)
	assert.Equal(t, 180, *tracks[1].DurationSeconds)
}
