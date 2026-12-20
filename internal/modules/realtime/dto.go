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

// DeviceResponse is the API representation of a device.
type DeviceResponse struct {
	ID         string     `json:"id"`
	DeviceID   string     `json:"deviceId"`
	DeviceName *string    `json:"deviceName,omitempty"`
	DeviceType string     `json:"deviceType"`
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	RevokedAt  *time.Time `json:"revokedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// DevicesListResponse is the response for listing devices.
type DevicesListResponse struct {
	Devices []DeviceResponse `json:"devices"`
	Total   int              `json:"total"`
}

// RevokeDeviceRequest is the request body for revoking a device.
type RevokeDeviceRequest struct {
	DeviceID string `json:"deviceId" validate:"required"`
}

// RevokeAllDevicesResponse is the response for revoking all devices.
type RevokeAllDevicesResponse struct {
	Revoked int `json:"revoked"`
}
