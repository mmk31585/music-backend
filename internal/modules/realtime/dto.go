package realtime

import (
	"time"
)

// TicketRequest is the request body for the ticket endpoint.
type TicketRequest struct {
	SessionID string `json:"sessionId,omitempty"`
}

// TicketResponse is the response from the ticket endpoint.
type TicketResponse struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int64  `json:"expiresIn"`
}

// DeviceRegisterRequest is the request body for device registration.
type DeviceRegisterRequest struct {
	DeviceID   string `json:"deviceId" validate:"required,min=1,max=128"`
	DeviceName string `json:"deviceName,omitempty" validate:"max=100"`
	DeviceType string `json:"deviceType,omitempty" validate:"omitempty,oneof=phone tablet web desktop tv speaker"`
	SessionID  string `json:"sessionId,omitempty"`
}

// DevicePlaybackState is a compact snapshot of what a device is currently playing.
type DevicePlaybackState struct {
	ActiveDeviceID string `json:"activeDeviceId,omitempty"`
	TrackID        string `json:"trackId,omitempty"`
	Title          string `json:"title,omitempty"`
	Artist         string `json:"artist,omitempty"`
	CoverURL       string `json:"coverUrl,omitempty"`
	IsPlaying      bool   `json:"isPlaying"`
	PositionMs     int64  `json:"positionMs"`
	DurationMs     int64  `json:"durationMs"`
	Shuffle        *bool  `json:"shuffle,omitempty"`
	ShuffleMode    string `json:"shuffleMode,omitempty"`
	RepeatMode     string `json:"repeatMode,omitempty"`
	UpdatedAt      int64  `json:"updatedAt,omitempty"`
}

// DeviceUpdateRequest is the request body for renaming or updating a device.
type DeviceUpdateRequest struct {
	DeviceName *string `json:"deviceName,omitempty" validate:"omitempty,min=1,max=100"`
	DeviceType *string `json:"deviceType,omitempty" validate:"omitempty,oneof=phone tablet web desktop tv speaker"`
}

// DeviceHeartbeatRequest is the request body for keeping a device online on serverless.
type DeviceHeartbeatRequest struct {
	DeviceID string `json:"deviceId" validate:"required,min=1,max=128"`
}

// DeviceResponse is the API representation of a device.
type DeviceResponse struct {
	ID         string               `json:"id"`
	DeviceID   string               `json:"deviceId"`
	DeviceName *string              `json:"deviceName,omitempty"`
	DeviceType string               `json:"deviceType"`
	Online     bool                 `json:"online"`
	IsOnline   bool                 `json:"isOnline"`
	IsCurrent  bool                 `json:"isCurrent"`
	IsActive   bool                 `json:"isActive"`
	Playback   *DevicePlaybackState `json:"playback,omitempty"`
	LastSeenAt *time.Time           `json:"lastSeenAt,omitempty"`
	RevokedAt  *time.Time           `json:"revokedAt,omitempty"`
	CreatedAt  time.Time            `json:"createdAt"`
	UpdatedAt  time.Time            `json:"updatedAt"`
}

// DevicesListResponse is the response for listing devices.
type DevicesListResponse struct {
	Devices []DeviceResponse `json:"devices"`
	Total   int              `json:"total"`
}

// RevokeDeviceRequest is the request body for revoking a device.
type RevokeDeviceRequest struct {
	DeviceID string `json:"deviceId,omitempty"`
	ID       string `json:"id,omitempty"`
}

// RevokeAllDevicesRequest is the optional request body for revoking all other devices.
type RevokeAllDevicesRequest struct {
	CurrentDeviceID string `json:"currentDeviceId,omitempty"`
}

// RevokeAllDevicesResponse is the response for revoking all devices.
type RevokeAllDevicesResponse struct {
	Revoked int `json:"revoked"`
}

// CommandAckRequest acknowledges execution of a remote command or playback transfer.
type CommandAckRequest struct {
	CommandID      string `json:"commandId,omitempty"`
	TransferID     string `json:"transferId,omitempty"`
	DeviceID       string `json:"deviceId,omitempty"`
	OK             *bool  `json:"ok,omitempty"`
	Error          string `json:"error,omitempty"`
	ActiveDeviceID string `json:"activeDeviceId,omitempty"`
}

// TransferPlaybackRequest requests playback transfer to a target device via REST.
type TransferPlaybackRequest struct {
	SourceDeviceID string         `json:"sourceDeviceId,omitempty"`
	TargetDeviceID string         `json:"targetDeviceId" validate:"required,min=1,max=128"`
	TransferID     string         `json:"transferId,omitempty"`
	Snapshot       map[string]any `json:"snapshot,omitempty"`
	Payload        map[string]any `json:"payload,omitempty"`
}
