package realtime

import "time"

// DeviceType values for client device categorization.
const (
	DeviceTypePhone   = "phone"
	DeviceTypeTablet  = "tablet"
	DeviceTypeWeb     = "web"
	DeviceTypeDesktop = "desktop"
	DeviceTypeTV      = "tv"
	DeviceTypeSpeaker = "speaker"
)

// DeviceOnlineWindow defines how long after last_seen_at a device is considered
// online when no active Redis presence key is present (e.g., Vercel serverless).
const DeviceOnlineWindow = 2 * time.Minute

// ValidDeviceType returns true if t is a known device type.
func ValidDeviceType(t string) bool {
	switch t {
	case DeviceTypePhone, DeviceTypeTablet, DeviceTypeWeb, DeviceTypeDesktop, DeviceTypeTV, DeviceTypeSpeaker:
		return true
	default:
		return false
	}
}

// Device represents a registered client device derived from an auth session.
type Device struct {
	ID           string
	UserID       string
	DeviceID     string
	SessionID    string
	DeviceName   *string
	DeviceType   string
	Capabilities *string
	LastSeenAt   *time.Time
	Online       bool
	RevokedAt    *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// SessionInfo is the minimal session data needed to derive a device.
type SessionInfo struct {
	ID         string
	UserID     string
	UserAgent  *string
	IPAddress  *string
	DeviceID   *string
	DeviceName *string
	Platform   *string
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// DeviceEvent is sent over WS for device lifecycle changes.
type DeviceEvent struct {
	Type       string    `json:"type"`
	DeviceID   string    `json:"deviceId"`
	UserID     string    `json:"userId"`
	DeviceType string    `json:"deviceType,omitempty"`
	Online     bool      `json:"online,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// WSMessage is the envelope for all WS messages.
type WSMessage struct {
	Type      string      `json:"type"`
	Payload   interface{} `json:"payload"`
	Timestamp time.Time   `json:"timestamp"`
}

// HeartbeatPayload is sent by the client to indicate liveness.
type HeartbeatPayload struct {
	DeviceID string `json:"deviceId"`
}

// ConnectedPayload is sent to the client on successful WS connection.
type ConnectedPayload struct {
	SessionID string `json:"sessionId"`
	DeviceID  string `json:"deviceId"`
	UserID    string `json:"userId"`
}

// TicketPayload is the response from the ticket endpoint.
type TicketPayload struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int64  `json:"expiresIn"`
}

// SubscribePayload is sent by the client to subscribe to a channel.
type SubscribePayload struct {
	Channel string `json:"channel"`
}

// UnsubscribePayload is sent by the client to unsubscribe from a channel.
type UnsubscribePayload struct {
	Channel string `json:"channel"`
}

// DeviceChannel is the per-user channel for device lifecycle events.
func DeviceChannel(userID string) string {
	return "realtime:user:" + userID
}
