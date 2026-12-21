package playlist

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCollabTestDB(t *testing.T) (*Repository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return NewRepository(sqlx.NewDb(db, "pgx")), mock
}

func TestResolveAccess_PermissionMatrix(t *testing.T) {
	repo, mock := setupCollabTestDB(t)
	svc := NewService(repo)

	ownerID := uuid.New()
	editorID := uuid.New()
	viewerID := uuid.New()
	strangerID := uuid.New()
	playlistID := uuid.New()

	p := Playlist{
		ID:              playlistID,
		UserID:          ownerID,
		OwnerID:         ownerID,
		Name:            "Collab Mix",
		IsCollaborative: true,
		Version:         3,
	}

	// Owner
	mock.ExpectQuery("SELECT COALESCE\\(version, 1\\) FROM playlists WHERE id = \\$1").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	member, perms, v := svc.ResolveAccess(context.Background(), p, &ownerID)
	assert.Equal(t, 3, v)
	require.NotNil(t, member)
	assert.Equal(t, RoleOwner, member.Role)
	assert.True(t, perms.CanEditTracks)
	assert.True(t, perms.CanManageMembers)
	assert.True(t, perms.CanInviteMembers)

	// Active Editor
	mock.ExpectQuery("SELECT COALESCE\\(version, 1\\) FROM playlists WHERE id = \\$1").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	mock.ExpectQuery("SELECT COALESCE\\(role, 'EDITOR'\\), COALESCE\\(status, 'ACTIVE'\\) FROM playlist_collaborators").
		WithArgs(playlistID, editorID).
		WillReturnRows(sqlmock.NewRows([]string{"role", "status"}).AddRow(RoleEditor, MemberStatusActive))
	member, perms, _ = svc.ResolveAccess(context.Background(), p, &editorID)
	require.NotNil(t, member)
	assert.Equal(t, RoleEditor, member.Role)
	assert.True(t, perms.CanEditTracks)
	assert.False(t, perms.CanManageMembers)
	assert.True(t, perms.CanViewHistory)

	// Active Viewer
	mock.ExpectQuery("SELECT COALESCE\\(version, 1\\) FROM playlists WHERE id = \\$1").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	mock.ExpectQuery("SELECT COALESCE\\(role, 'EDITOR'\\), COALESCE\\(status, 'ACTIVE'\\) FROM playlist_collaborators").
		WithArgs(playlistID, viewerID).
		WillReturnRows(sqlmock.NewRows([]string{"role", "status"}).AddRow(RoleViewer, MemberStatusActive))
	member, perms, _ = svc.ResolveAccess(context.Background(), p, &viewerID)
	require.NotNil(t, member)
	assert.Equal(t, RoleViewer, member.Role)
	assert.False(t, perms.CanEditTracks)
	assert.True(t, perms.CanViewHistory)

	// Stranger
	mock.ExpectQuery("SELECT COALESCE\\(version, 1\\) FROM playlists WHERE id = \\$1").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(3))
	mock.ExpectQuery("SELECT COALESCE\\(role, 'EDITOR'\\), COALESCE\\(status, 'ACTIVE'\\) FROM playlist_collaborators").
		WithArgs(playlistID, strangerID).
		WillReturnRows(sqlmock.NewRows([]string{"role", "status"}))
	member, perms, _ = svc.ResolveAccess(context.Background(), p, &strangerID)
	assert.Nil(t, member)
	assert.False(t, perms.CanEditTracks)
	assert.False(t, perms.CanViewHistory)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAddTrackVersioned_Conflict(t *testing.T) {
	repo, mock := setupCollabTestDB(t)
	playlistID := uuid.New()
	trackID := uuid.New()
	actorID := uuid.New()
	expected := 2

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT COALESCE\\(version, 1\\) FROM playlists WHERE id = \\$1 FOR UPDATE").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(5))
	mock.ExpectRollback()

	_, err := repo.AddTrackVersioned(context.Background(), playlistID, trackID, actorID, &expected)
	require.ErrorIs(t, err, ErrPlaylistVersionConflict)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_SetCollaborative_OwnerOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo, mock := setupCollabTestDB(t)
	svc := NewService(repo)
	h := NewHandler(svc)

	ownerID := uuid.New()
	otherID := uuid.New()
	playlistID := uuid.New()
	now := time.Now()

	mock.ExpectQuery("SELECT id, user_id, owner_id, name, description, cover_url, is_public, is_collaborative, created_at, updated_at").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "user_id", "owner_id", "name", "description", "cover_url", "is_public", "is_collaborative", "created_at", "updated_at",
		}).AddRow(playlistID, ownerID, ownerID, "Mix", nil, nil, false, false, now, now))

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", otherID)
		c.Next()
	})
	r.PUT("/playlists/:id/collaborative", h.SetCollaborative)

	req := httptest.NewRequest(http.MethodPut, "/playlists/"+playlistID.String()+"/collaborative", bytes.NewBufferString(`{"collaborative":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestService_LeavePlaylist_OwnerCannotLeave(t *testing.T) {
	repo, mock := setupCollabTestDB(t)
	svc := NewService(repo)

	ownerID := uuid.New()
	playlistID := uuid.New()
	now := time.Now()

	mock.ExpectQuery("SELECT id, user_id, owner_id, name, description, cover_url, is_public, is_collaborative, created_at, updated_at").
		WithArgs(playlistID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "user_id", "owner_id", "name", "description", "cover_url", "is_public", "is_collaborative", "created_at", "updated_at",
		}).AddRow(playlistID, ownerID, ownerID, "Mix", nil, nil, false, true, now, now))

	err := svc.LeavePlaylist(context.Background(), playlistID, ownerID)
	require.ErrorIs(t, err, ErrCannotRemoveOwner)
	require.NoError(t, mock.ExpectationsWereMet())
}
