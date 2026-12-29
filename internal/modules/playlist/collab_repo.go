package playlist

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

var (
	ErrNotCollaborator         = errors.New("user is not a collaborator")
	ErrAlreadyCollaborator     = errors.New("user is already a collaborator")
	ErrPlaylistVersionConflict = errors.New("playlist version conflict")
	ErrInvitationNotFound      = errors.New("invitation not found")
	ErrInvitationExpired       = errors.New("invitation expired or invalid")
	ErrAlreadyInvited          = errors.New("user already has a pending invitation")
	ErrCannotRemoveOwner       = errors.New("owner must transfer ownership before leaving")
	ErrInvalidRole             = errors.New("invalid collaborator role")
	ErrUserNotFound            = errors.New("user not found")
)

// CollabRepository defines extended collaborative playlist operations
// implemented by *Repository.
type CollabRepository interface {
	GetPlaylistVersion(ctx context.Context, playlistID uuid.UUID) (int, error)
	ListPlaylistTracksWithAttribution(ctx context.Context, playlistID uuid.UUID) ([]PlaylistTrackItem, error)
	ListPlaylistTracksForUser(ctx context.Context, playlistID uuid.UUID, userID *uuid.UUID) ([]PlaylistTrackItem, error)
	GetMemberRoleAndStatus(ctx context.Context, playlistID, userID uuid.UUID) (role string, status string, err error)
	SetCollaborativeWithAudit(ctx context.Context, playlistID, actorID uuid.UUID, collab bool) error
	AddTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID, expectedVersion *int) (int, error)
	RemoveTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID) (int, error)
	ReorderTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID, newPosition int, expectedVersion *int) (int, error)
	ListMembers(ctx context.Context, playlistID uuid.UUID) ([]PlaylistMember, error)
	ResolveUserIDByUsername(ctx context.Context, username string) (uuid.UUID, error)
	CreateInvitation(ctx context.Context, playlistID, inviterID, inviteeID uuid.UUID, role string) (PlaylistInvitation, error)
	ListUserInvitations(ctx context.Context, userID uuid.UUID) ([]PlaylistInvitation, error)
	RespondInvitation(ctx context.Context, invitationID, userID uuid.UUID, accept bool) (PlaylistInvitation, error)
	RevokeInvitation(ctx context.Context, playlistID, invitationID, actorID uuid.UUID) error
	ChangeMemberRole(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID, role string) error
	RemoveMember(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID, isSelfLeave bool) error
	TransferOwnership(ctx context.Context, playlistID, currentOwnerID, newOwnerID uuid.UUID) error
	ListActivities(ctx context.Context, playlistID uuid.UUID, limit, offset int) ([]PlaylistActivity, error)
}

func (r *Repository) IsCollaborator(ctx context.Context, playlistID, userID string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM playlist_collaborators
			WHERE playlist_id = $1 AND user_id = $2 AND COALESCE(status, 'ACTIVE') = 'ACTIVE'
		)`,
		playlistID, userID,
	).Scan(&exists)
	return exists, err
}

func (r *Repository) IsCollaborativePlaylist(ctx context.Context, playlistID string) (bool, error) {
	var collab bool
	err := r.db.QueryRowContext(ctx,
		`SELECT is_collaborative FROM playlists WHERE id = $1`,
		playlistID,
	).Scan(&collab)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrPlaylistNotFound
	}
	return collab, err
}

func (r *Repository) SetCollaborative(ctx context.Context, playlistID string, collab bool) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE playlists SET is_collaborative = $1, version = COALESCE(version, 1) + 1, updated_at = NOW() WHERE id = $2`,
		collab, playlistID,
	)
	return err
}

func (r *Repository) SetCollaborativeWithAudit(ctx context.Context, playlistID, actorID uuid.UUID, collab bool) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists SET is_collaborative = $1, version = COALESCE(version, 1) + 1, updated_at = NOW() WHERE id = $2`,
		collab, playlistID,
	); err != nil {
		return err
	}

	action := ActionCollaborationDisabled
	if collab {
		action = ActionCollaborationEnabled
	}
	if err := insertActivityTx(ctx, tx, playlistID, actorID, action, "playlist", playlistID.String(), map[string]any{"is_collaborative": collab}); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *Repository) AddCollaborator(ctx context.Context, playlistID, userID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO playlist_collaborators (playlist_id, user_id, added_by, role, status)
		 VALUES ($1, $2, $2, 'EDITOR', 'ACTIVE')
		 ON CONFLICT (playlist_id, user_id) DO UPDATE SET status = 'ACTIVE', updated_at = NOW()`,
		playlistID, userID,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrAlreadyCollaborator
		}
		return err
	}
	return nil
}

func (r *Repository) RemoveCollaborator(ctx context.Context, playlistID, userID string) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM playlist_collaborators WHERE playlist_id = $1 AND user_id = $2`,
		playlistID, userID,
	)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return ErrNotCollaborator
	}
	return nil
}

func (r *Repository) ListCollaborators(ctx context.Context, playlistID string) ([]CollaboratorResponse, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT pc.user_id, pc.created_at::text, false AS is_creator
		FROM playlist_collaborators pc
		WHERE pc.playlist_id = $1 AND COALESCE(pc.status, 'ACTIVE') = 'ACTIVE'
		ORDER BY pc.created_at ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]CollaboratorResponse, 0)
	for rows.Next() {
		var item CollaboratorResponse
		if err := rows.Scan(&item.UserID, &item.AddedAt, &item.IsCreator); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) GetPlaylistVersion(ctx context.Context, playlistID uuid.UUID) (int, error) {
	var version int
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(version, 1) FROM playlists WHERE id = $1`, playlistID).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPlaylistNotFound
	}
	return version, err
}

func (r *Repository) ListPlaylistTracksWithAttribution(ctx context.Context, playlistID uuid.UUID) ([]PlaylistTrackItem, error) {
	return r.ListPlaylistTracksForUser(ctx, playlistID, nil)
}

func (r *Repository) ListPlaylistTracksForUser(ctx context.Context, playlistID uuid.UUID, userID *uuid.UUID) ([]PlaylistTrackItem, error) {
	query := `
		SELECT
			pt.id,
			pt.track_id,
			pt.position,
			t.title,
			t.artist_id,
			ar.name,
			t.album_id,
			al.title,
			COALESCE(NULLIF(t.cover_url, ''), NULLIF(al.cover_url, '')) AS cover_url,
			COALESCE(NULLIF(t.cover_key, ''), NULLIF(al.cover_key, '')) AS cover_key,
			t.audio_url,
			t.duration_seconds,
			(
				SELECT g.name
				FROM track_genres tg
				JOIN genres g ON g.id = tg.genre_id
				WHERE tg.track_id = t.id
				ORDER BY g.name ASC
				LIMIT 1
			) AS genre,
			CASE
				WHEN $2::uuid IS NOT NULL THEN EXISTS(
					SELECT 1 FROM liked_tracks lt
					WHERE lt.user_id = $2::uuid AND lt.track_id = t.id
				)
				ELSE FALSE
			END AS is_liked,
			pt.added_by,
			u.username
		FROM playlist_tracks pt
		JOIN tracks t ON t.id = pt.track_id
		LEFT JOIN artists ar ON ar.id = t.artist_id
		LEFT JOIN albums al ON al.id = t.album_id
		LEFT JOIN users u ON u.id = pt.added_by
		WHERE pt.playlist_id = $1
		ORDER BY pt.position ASC
	`
	var uidArg any
	if userID != nil && *userID != uuid.Nil {
		uidArg = *userID
	}
	rows, err := r.db.QueryContext(ctx, query, playlistID, uidArg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]PlaylistTrackItem, 0)
	for rows.Next() {
		var item PlaylistTrackItem
		if err := rows.Scan(
			&item.PlaylistTrackID,
			&item.TrackID,
			&item.Position,
			&item.Title,
			&item.ArtistID,
			&item.ArtistName,
			&item.AlbumID,
			&item.AlbumTitle,
			&item.CoverURL,
			&item.CoverKey,
			&item.AudioURL,
			&item.DurationSeconds,
			&item.Genre,
			&item.IsLiked,
			&item.AddedBy,
			&item.AddedByUsername,
		); err != nil {
			return nil, err
		}
		item.ID = item.TrackID
		item.DurationSec = item.DurationSeconds
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) GetMemberRoleAndStatus(ctx context.Context, playlistID, userID uuid.UUID) (string, string, error) {
	var role, status string
	err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(role, 'EDITOR'), COALESCE(status, 'ACTIVE')
		 FROM playlist_collaborators
		 WHERE playlist_id = $1 AND user_id = $2`,
		playlistID, userID,
	).Scan(&role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotCollaborator
	}
	return role, status, err
}

func (r *Repository) AddTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID, expectedVersion *int) (int, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentVersion int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(version, 1) FROM playlists WHERE id = $1 FOR UPDATE`,
		playlistID,
	).Scan(&currentVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistNotFound
		}
		return 0, err
	}

	if expectedVersion != nil && *expectedVersion != currentVersion {
		return 0, ErrPlaylistVersionConflict
	}

	var trackTitle string
	var artistName sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT t.title, ar.name FROM tracks t LEFT JOIN artists ar ON ar.id = t.artist_id WHERE t.id = $1`,
		trackID,
	).Scan(&trackTitle, &artistName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrTrackNotFound
		}
		return 0, err
	}

	var position int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM playlist_tracks WHERE playlist_id = $1`,
		playlistID,
	).Scan(&position); err != nil {
		return 0, err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO playlist_tracks (playlist_id, track_id, position, added_by) VALUES ($1, $2, $3, $4)`,
		playlistID, trackID, position, actorID,
	); err != nil {
		if isUniqueViolation(err) {
			return 0, ErrTrackAlreadyInPlaylist
		}
		return 0, err
	}

	newVersion := currentVersion + 1
	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists SET version = $1, updated_at = NOW() WHERE id = $2`,
		newVersion, playlistID,
	); err != nil {
		return 0, err
	}

	if err := insertActivityTx(ctx, tx, playlistID, actorID, ActionTrackAdded, "track", trackID.String(), map[string]any{
		"track_title": trackTitle,
		"artist_name": artistName.String,
		"position":    position,
	}); err != nil {
		return 0, err
	}

	return newVersion, tx.Commit()
}

func (r *Repository) RemoveTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID) (int, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentVersion int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(version, 1) FROM playlists WHERE id = $1 FOR UPDATE`,
		playlistID,
	).Scan(&currentVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistNotFound
		}
		return 0, err
	}

	var oldPosition int
	if err := tx.QueryRowContext(ctx,
		`SELECT position FROM playlist_tracks WHERE playlist_id = $1 AND track_id = $2`,
		playlistID, trackID,
	).Scan(&oldPosition); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistTrackNotFound
		}
		return 0, err
	}

	var trackTitle string
	_ = tx.QueryRowContext(ctx, `SELECT title FROM tracks WHERE id = $1`, trackID).Scan(&trackTitle)

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM playlist_tracks WHERE playlist_id = $1 AND track_id = $2`,
		playlistID, trackID,
	); err != nil {
		return 0, err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE playlist_tracks SET position = position - 1 WHERE playlist_id = $1 AND position > $2`,
		playlistID, oldPosition,
	); err != nil {
		return 0, err
	}

	newVersion := currentVersion + 1
	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists SET version = $1, updated_at = NOW() WHERE id = $2`,
		newVersion, playlistID,
	); err != nil {
		return 0, err
	}

	if err := insertActivityTx(ctx, tx, playlistID, actorID, ActionTrackRemoved, "track", trackID.String(), map[string]any{
		"track_title": trackTitle,
	}); err != nil {
		return 0, err
	}

	return newVersion, tx.Commit()
}

func (r *Repository) ReorderTrackVersioned(ctx context.Context, playlistID, trackID, actorID uuid.UUID, newPosition int, expectedVersion *int) (int, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentVersion int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(version, 1) FROM playlists WHERE id = $1 FOR UPDATE`,
		playlistID,
	).Scan(&currentVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistNotFound
		}
		return 0, err
	}

	if expectedVersion != nil && *expectedVersion != currentVersion {
		return 0, ErrPlaylistVersionConflict
	}

	var oldPosition int
	if err := tx.QueryRowContext(ctx,
		`SELECT position FROM playlist_tracks WHERE playlist_id = $1 AND track_id = $2`,
		playlistID, trackID,
	).Scan(&oldPosition); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistTrackNotFound
		}
		return 0, err
	}

	var total int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM playlist_tracks WHERE playlist_id = $1`,
		playlistID,
	).Scan(&total); err != nil {
		return 0, err
	}

	if newPosition < 1 || newPosition > total {
		return 0, ErrInvalidTrackPosition
	}
	if newPosition == oldPosition {
		return currentVersion, tx.Commit()
	}

	if newPosition < oldPosition {
		_, err = tx.ExecContext(ctx, `
			UPDATE playlist_tracks SET position = position + 1
			WHERE playlist_id = $1 AND position >= $2 AND position < $3
		`, playlistID, newPosition, oldPosition)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE playlist_tracks SET position = position - 1
			WHERE playlist_id = $1 AND position <= $2 AND position > $3
		`, playlistID, newPosition, oldPosition)
	}
	if err != nil {
		return 0, err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE playlist_tracks SET position = $1 WHERE playlist_id = $2 AND track_id = $3`,
		newPosition, playlistID, trackID,
	); err != nil {
		return 0, err
	}

	newVersion := currentVersion + 1
	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists SET version = $1, updated_at = NOW() WHERE id = $2`,
		newVersion, playlistID,
	); err != nil {
		return 0, err
	}

	var trackTitle string
	_ = tx.QueryRowContext(ctx, `SELECT title FROM tracks WHERE id = $1`, trackID).Scan(&trackTitle)
	if err := insertActivityTx(ctx, tx, playlistID, actorID, ActionTrackReordered, "track", trackID.String(), map[string]any{
		"track_title":  trackTitle,
		"old_position": oldPosition,
		"new_position": newPosition,
	}); err != nil {
		return 0, err
	}

	return newVersion, tx.Commit()
}

func (r *Repository) ListMembers(ctx context.Context, playlistID uuid.UUID) ([]PlaylistMember, error) {
	items := make([]PlaylistMember, 0)

	var owner PlaylistMember
	err := r.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, COALESCE(u.avatar_url, ''), 'OWNER', 'ACTIVE', p.created_at::text
		FROM playlists p
		JOIN users u ON u.id = p.user_id
		WHERE p.id = $1
	`, playlistID).Scan(&owner.UserID, &owner.Username, &owner.AvatarURL, &owner.Role, &owner.Status, &owner.JoinedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPlaylistNotFound
	}
	if err != nil {
		return nil, err
	}
	items = append(items, owner)

	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id, u.username, COALESCE(u.avatar_url, ''), COALESCE(pc.role, 'EDITOR'), COALESCE(pc.status, 'ACTIVE'), pc.created_at::text
		FROM playlist_collaborators pc
		JOIN users u ON u.id = pc.user_id
		WHERE pc.playlist_id = $1 AND COALESCE(pc.status, 'ACTIVE') = 'ACTIVE'
		ORDER BY pc.created_at ASC
	`, playlistID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var m PlaylistMember
		if err := rows.Scan(&m.UserID, &m.Username, &m.AvatarURL, &m.Role, &m.Status, &m.JoinedAt); err != nil {
			return nil, err
		}
		if m.UserID != owner.UserID {
			items = append(items, m)
		}
	}
	return items, rows.Err()
}

func (r *Repository) ResolveUserIDByUsername(ctx context.Context, username string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM users WHERE LOWER(username) = LOWER($1) AND deleted_at IS NULL`,
		strings.TrimSpace(username),
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrUserNotFound
	}
	return id, err
}

func (r *Repository) CreateInvitation(ctx context.Context, playlistID, inviterID, inviteeID uuid.UUID, role string) (PlaylistInvitation, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return PlaylistInvitation{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var alreadyActive bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM playlist_collaborators
			WHERE playlist_id = $1 AND user_id = $2 AND COALESCE(status, 'ACTIVE') = 'ACTIVE'
		)`,
		playlistID, inviteeID,
	).Scan(&alreadyActive); err != nil {
		return PlaylistInvitation{}, err
	}
	if alreadyActive {
		return PlaylistInvitation{}, ErrAlreadyCollaborator
	}

	var inv PlaylistInvitation
	err = tx.QueryRowContext(ctx, `
		INSERT INTO playlist_invitations (playlist_id, inviter_id, invitee_id, role, status)
		VALUES ($1, $2, $3, $4, 'INVITED')
		RETURNING id::text, playlist_id::text, inviter_id::text, invitee_id::text, role, status, expires_at::text, created_at::text
	`, playlistID, inviterID, inviteeID, role).Scan(
		&inv.ID, &inv.PlaylistID, &inv.InviterID, &inv.InviteeID, &inv.Role, &inv.Status, &inv.ExpiresAt, &inv.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return PlaylistInvitation{}, ErrAlreadyInvited
		}
		return PlaylistInvitation{}, err
	}

	var inviteeName string
	_ = tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, inviteeID).Scan(&inviteeName)
	inv.InviteeName = inviteeName

	if err := insertActivityTx(ctx, tx, playlistID, inviterID, ActionMemberInvited, "user", inviteeID.String(), map[string]any{
		"invitee_username": inviteeName,
		"role":             role,
	}); err != nil {
		return PlaylistInvitation{}, err
	}

	return inv, tx.Commit()
}

func (r *Repository) ListUserInvitations(ctx context.Context, userID uuid.UUID) ([]PlaylistInvitation, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT pi.id::text, pi.playlist_id::text, p.name, pi.inviter_id::text, u.username,
		       pi.invitee_id::text, pi.role, pi.status, pi.expires_at::text, pi.created_at::text
		FROM playlist_invitations pi
		JOIN playlists p ON p.id = pi.playlist_id
		JOIN users u ON u.id = pi.inviter_id
		WHERE pi.invitee_id = $1 AND pi.status = 'INVITED' AND pi.expires_at > NOW()
		ORDER BY pi.created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]PlaylistInvitation, 0)
	for rows.Next() {
		var inv PlaylistInvitation
		if err := rows.Scan(
			&inv.ID, &inv.PlaylistID, &inv.PlaylistName, &inv.InviterID, &inv.InviterName,
			&inv.InviteeID, &inv.Role, &inv.Status, &inv.ExpiresAt, &inv.CreatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, inv)
	}
	return items, rows.Err()
}

func (r *Repository) RespondInvitation(ctx context.Context, invitationID, userID uuid.UUID, accept bool) (PlaylistInvitation, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return PlaylistInvitation{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var inv PlaylistInvitation
	var playlistID uuid.UUID
	var expiresAt sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT id::text, playlist_id, inviter_id::text, invitee_id::text, role, status, expires_at
		FROM playlist_invitations
		WHERE id = $1 AND invitee_id = $2
		FOR UPDATE
	`, invitationID, userID).Scan(
		&inv.ID, &playlistID, &inv.InviterID, &inv.InviteeID, &inv.Role, &inv.Status, &expiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaylistInvitation{}, ErrInvitationNotFound
	}
	if err != nil {
		return PlaylistInvitation{}, err
	}
	inv.PlaylistID = playlistID.String()

	if inv.Status != InviteStatusInvited {
		return PlaylistInvitation{}, ErrInvitationExpired
	}
	if expiresAt.Valid && expiresAt.Time.Before(time.Now().UTC()) {
		return PlaylistInvitation{}, ErrInvitationExpired
	}

	newStatus := InviteStatusDeclined
	if accept {
		newStatus = InviteStatusAccepted
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE playlist_invitations
		SET status = $1, accepted_at = CASE WHEN $1 = 'ACCEPTED' THEN NOW() ELSE NULL END
		WHERE id = $2
	`, newStatus, invitationID); err != nil {
		return PlaylistInvitation{}, err
	}
	inv.Status = newStatus

	if accept {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO playlist_collaborators (playlist_id, user_id, added_by, role, status)
			VALUES ($1, $2, $3, $4, 'ACTIVE')
			ON CONFLICT (playlist_id, user_id) DO UPDATE
			SET role = EXCLUDED.role, status = 'ACTIVE', updated_at = NOW()
		`, playlistID, userID, inv.InviterID, inv.Role); err != nil {
			return PlaylistInvitation{}, err
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE playlists SET is_collaborative = TRUE, version = COALESCE(version, 1) + 1, updated_at = NOW() WHERE id = $1`,
			playlistID,
		); err != nil {
			return PlaylistInvitation{}, err
		}

		if err := insertActivityTx(ctx, tx, playlistID, userID, ActionMemberJoined, "user", userID.String(), map[string]any{
			"role": inv.Role,
		}); err != nil {
			return PlaylistInvitation{}, err
		}
	}

	return inv, tx.Commit()
}

func (r *Repository) RevokeInvitation(ctx context.Context, playlistID, invitationID, actorID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE playlist_invitations
		SET status = 'REVOKED', revoked_at = NOW()
		WHERE id = $1 AND playlist_id = $2 AND status = 'INVITED'
	`, invitationID, playlistID)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return ErrInvitationNotFound
	}
	return nil
}

func (r *Repository) ChangeMemberRole(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID, role string) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE playlist_collaborators
		SET role = $1, updated_at = NOW()
		WHERE playlist_id = $2 AND user_id = $3 AND COALESCE(status, 'ACTIVE') = 'ACTIVE'
	`, role, playlistID, targetUserID)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return ErrNotCollaborator
	}

	if err := insertActivityTx(ctx, tx, playlistID, actorID, ActionMemberRoleChanged, "user", targetUserID.String(), map[string]any{
		"role": role,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) RemoveMember(ctx context.Context, playlistID, targetUserID, actorID uuid.UUID, isSelfLeave bool) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	newStatus := MemberStatusRevoked
	action := ActionMemberRemoved
	if isSelfLeave {
		newStatus = MemberStatusLeft
		action = ActionMemberLeft
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE playlist_collaborators
		SET status = $1, updated_at = NOW()
		WHERE playlist_id = $2 AND user_id = $3 AND COALESCE(status, 'ACTIVE') = 'ACTIVE'
	`, newStatus, playlistID, targetUserID)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return ErrNotCollaborator
	}

	if err := insertActivityTx(ctx, tx, playlistID, actorID, action, "user", targetUserID.String(), map[string]any{}); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) TransferOwnership(ctx context.Context, playlistID, currentOwnerID, newOwnerID uuid.UUID) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var isActiveMember bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM playlist_collaborators
			WHERE playlist_id = $1 AND user_id = $2 AND COALESCE(status, 'ACTIVE') = 'ACTIVE'
		)
	`, playlistID, newOwnerID).Scan(&isActiveMember); err != nil {
		return err
	}
	if !isActiveMember {
		return ErrNotCollaborator
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE playlists
		SET user_id = $1, owner_id = $1, version = COALESCE(version, 1) + 1, updated_at = NOW()
		WHERE id = $2 AND user_id = $3
	`, newOwnerID, playlistID, currentOwnerID); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM playlist_collaborators WHERE playlist_id = $1 AND user_id = $2
	`, playlistID, newOwnerID); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO playlist_collaborators (playlist_id, user_id, added_by, role, status)
		VALUES ($1, $2, $3, 'EDITOR', 'ACTIVE')
		ON CONFLICT (playlist_id, user_id) DO UPDATE SET role = 'EDITOR', status = 'ACTIVE', updated_at = NOW()
	`, playlistID, currentOwnerID, newOwnerID); err != nil {
		return err
	}

	if err := insertActivityTx(ctx, tx, playlistID, currentOwnerID, ActionOwnershipTransferred, "user", newOwnerID.String(), map[string]any{
		"previous_owner_id": currentOwnerID.String(),
		"new_owner_id":      newOwnerID.String(),
	}); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *Repository) ListActivities(ctx context.Context, playlistID uuid.UUID, limit, offset int) ([]PlaylistActivity, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT pa.id::text, pa.playlist_id::text, pa.actor_id::text, COALESCE(u.username, 'کاربر'),
		       pa.action, pa.target_type, pa.target_id, COALESCE(pa.metadata::text, '{}'), pa.created_at::text
		FROM playlist_activities pa
		LEFT JOIN users u ON u.id = pa.actor_id
		WHERE pa.playlist_id = $1
		ORDER BY pa.created_at DESC, pa.id DESC
		LIMIT $2 OFFSET $3
	`, playlistID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]PlaylistActivity, 0)
	for rows.Next() {
		var a PlaylistActivity
		if err := rows.Scan(&a.ID, &a.PlaylistID, &a.ActorID, &a.ActorName, &a.Action, &a.TargetType, &a.TargetID, &a.Metadata, &a.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func insertActivityTx(
	ctx context.Context,
	tx *sqlx.Tx,
	playlistID, actorID uuid.UUID,
	action, targetType, targetID string,
	metadata map[string]any,
) error {
	rawMeta, err := json.Marshal(metadata)
	if err != nil {
		rawMeta = []byte("{}")
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO playlist_activities (playlist_id, actor_id, action, target_type, target_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
	`, playlistID, actorID, action, targetType, targetID, string(rawMeta))
	return err
}
