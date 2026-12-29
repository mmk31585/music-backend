package playlist

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type CreatePlaylistRequest struct {
	Name        string  `json:"name" binding:"required,min=1,max=255"`
	Description *string `json:"description"`
	CoverURL    *string `json:"cover_url"`
	IsPublic    bool    `json:"is_public"`
}

type UpdatePlaylistRequest struct {
	Name        string  `json:"name" binding:"required,min=1,max=255"`
	Description *string `json:"description"`
	CoverURL    *string `json:"cover_url"`
	IsPublic    bool    `json:"is_public"`
}

type AddTrackRequest struct {
	TrackID         uuid.UUID `json:"track_id"`
	ExpectedVersion *int      `json:"expected_version,omitempty"`
}

// UnmarshalJSON accepts track_id, trackId, or id so Web and Android clients
// can use either naming convention seamlessly.
func (r *AddTrackRequest) UnmarshalJSON(data []byte) error {
	var raw struct {
		TrackID         *uuid.UUID `json:"track_id"`
		TrackIDCamel    *uuid.UUID `json:"trackId"`
		ID              *uuid.UUID `json:"id"`
		ExpectedVersion *int       `json:"expected_version"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	switch {
	case raw.TrackID != nil && *raw.TrackID != uuid.Nil:
		r.TrackID = *raw.TrackID
	case raw.TrackIDCamel != nil && *raw.TrackIDCamel != uuid.Nil:
		r.TrackID = *raw.TrackIDCamel
	case raw.ID != nil && *raw.ID != uuid.Nil:
		r.TrackID = *raw.ID
	default:
		r.TrackID = uuid.Nil
	}
	r.ExpectedVersion = raw.ExpectedVersion
	return nil
}

type ReorderTrackRequest struct {
	TrackID         uuid.UUID `json:"track_id" binding:"required"`
	NewPosition     int       `json:"new_position" binding:"required"`
	ExpectedVersion *int      `json:"expected_version,omitempty"`
}

type PlaylistResponse struct {
	ID              uuid.UUID              `json:"id"`
	UserID          uuid.UUID              `json:"user_id"`
	Name            string                 `json:"name"`
	Description     *string                `json:"description,omitempty"`
	CoverURL        *string                `json:"cover_url,omitempty"`
	IsPublic        bool                   `json:"is_public"`
	IsCollaborative bool                   `json:"is_collaborative"`
	Version         int                    `json:"version"`
	CurrentUser     *CurrentUserMembership `json:"current_user,omitempty"`
	Permissions     *PlaylistPermissions   `json:"permissions,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
	Tracks          []PlaylistTrackItem    `json:"tracks"`
}

type SetCollaborativeRequest struct {
	Collaborative bool `json:"collaborative"`
}

type PlaylistListItemResponse struct {
	ID              uuid.UUID `json:"id"`
	UserID          uuid.UUID `json:"user_id"`
	Name            string    `json:"name"`
	Description     *string   `json:"description,omitempty"`
	CoverURL        *string   `json:"cover_url,omitempty"`
	IsPublic        bool      `json:"is_public"`
	IsCollaborative bool      `json:"is_collaborative"`
	TrackCount      int       `json:"track_count"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func normalizePlaylistTracks(tracks []PlaylistTrackItem) []PlaylistTrackItem {
	if tracks == nil {
		return []PlaylistTrackItem{}
	}
	out := make([]PlaylistTrackItem, len(tracks))
	for i, t := range tracks {
		if t.ID == uuid.Nil {
			t.ID = t.TrackID
		}
		if t.TrackID == uuid.Nil {
			t.TrackID = t.ID
		}
		if t.DurationSec == nil && t.DurationSeconds != nil {
			v := *t.DurationSeconds
			t.DurationSec = &v
		} else if t.DurationSeconds == nil && t.DurationSec != nil {
			v := *t.DurationSec
			t.DurationSeconds = &v
		}
		out[i] = t
	}
	return out
}

func ToPlaylistResponse(p Playlist, tracks []PlaylistTrackItem) PlaylistResponse {
	version := p.Version
	if version <= 0 {
		version = 1
	}
	return PlaylistResponse{
		ID:              p.ID,
		UserID:          p.UserID,
		Name:            p.Name,
		Description:     p.Description,
		CoverURL:        p.CoverURL,
		IsPublic:        p.IsPublic,
		IsCollaborative: p.IsCollaborative,
		Version:         version,
		CreatedAt:       p.CreatedAt,
		UpdatedAt:       p.UpdatedAt,
		Tracks:          normalizePlaylistTracks(tracks),
	}
}

func ToPlaylistResponseWithAccess(
	p Playlist,
	tracks []PlaylistTrackItem,
	member *CurrentUserMembership,
	perms *PlaylistPermissions,
) PlaylistResponse {
	resp := ToPlaylistResponse(p, tracks)
	resp.CurrentUser = member
	resp.Permissions = perms
	return resp
}
