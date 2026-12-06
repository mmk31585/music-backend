package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	ws "github.com/mmk31585/music-backend/internal/platform/ws"
	"go.uber.org/zap"
)

// WSHandler handles ticket-authenticated WebSocket connections for realtime.
// It wraps the platform ws.Hub and adds: ticket validation, session re-validation,
// device registration, presence heartbeats, and revocation handling.
type WSHandler struct {
	hub            *ws.Hub
	ticketSvc      *TicketService
	sessionRevoked func(sessionID string) (bool, error)
	deviceRepo     RepositoryInterface
	presence       *PresenceManager
	log            *zap.Logger

	connsMu sync.RWMutex
	conns   map[string]*wsConn // ticket -> connection state
}

// wsConn holds per-connection metadata.
type wsConn struct {
	userID    string
	sessionID string
	deviceID  string
}

// NewWSHandler creates a WS handler for realtime connections.
func NewWSHandler(hub *ws.Hub, ticketSvc *TicketService, sessionRevoked func(sessionID string) (bool, error), deviceRepo RepositoryInterface, presence *PresenceManager, log *zap.Logger) *WSHandler {
	return &WSHandler{
		hub:            hub,
		ticketSvc:      ticketSvc,
		sessionRevoked: sessionRevoked,
		deviceRepo:     deviceRepo,
		presence:       presence,
		log:            log,
		conns:          make(map[string]*wsConn),
	}
}

// HandleTicketWS upgrades a connection using a single-use ticket.
func (h *WSHandler) HandleTicketWS(w http.ResponseWriter, r *http.Request) {
	ticket := r.URL.Query().Get("ticket")
	if ticket == "" {
		h.log.Warn("realtime ws: missing ticket")
		http.Error(w, "missing ticket", http.StatusUnauthorized)
		return
	}

	userID, sessionID, err := h.ticketSvc.Consume(r.Context(), ticket)
	if err != nil {
		h.log.Warn("realtime ws: ticket consume failed",
			zap.String("ticket", ticket[:8]), zap.Error(err))
		http.Error(w, "invalid or expired ticket", http.StatusUnauthorized)
		return
	}

	// Validate session is still active and not revoked.
	revoked, err := h.sessionRevoked(sessionID)
	if err != nil {
		h.log.Warn("realtime ws: session check failed",
			zap.String("session_id", sessionID), zap.Error(err))
		http.Error(w, "session validation failed", http.StatusInternalServerError)
		return
	}
	if revoked {
		h.log.Warn("realtime ws: session revoked", zap.String("session_id", sessionID))
		http.Error(w, "session revoked", http.StatusForbidden)
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		h.log.Warn("realtime ws: invalid user id", zap.String("user_id", userID), zap.Error(err))
		http.Error(w, "invalid user id", http.StatusInternalServerError)
		return
	}

	sessionUUID, err := uuid.Parse(sessionID)
	if err != nil {
		h.log.Warn("realtime ws: invalid session id", zap.String("session_id", sessionID), zap.Error(err))
		http.Error(w, "invalid session id", http.StatusInternalServerError)
		return
	}

	deviceID := deviceIDFromSession(sessionUUID)

	// Upgrade to WebSocket.
	conn, err := h.hub.Upgrader().Upgrade(w, r, nil)
	if err != nil {
		h.log.Error("realtime ws: upgrade failed", zap.Error(err))
		return
	}

	// If a previous connection exists for this user, close it first.
	h.closeExistingForUser(userUUID)

	// Register connection state.
	wc := &wsConn{
		userID:    userID,
		sessionID: sessionID,
		deviceID:  deviceID,
	}
	h.connsMu.Lock()
	h.conns[ticket] = wc
	h.connsMu.Unlock()

	// Register with hub.
	client := &ws.Client{
		UserID: userUUID,
		Conn:   conn,
		Hub:    h.hub,
		Send:   make(chan []byte, 256),
	}
	h.hub.RegisterClient(client)

	// Mark device online.
	h.deviceRepo.SetDeviceOnline(r.Context(), deviceID, true)
	h.presence.Heartbeat(r.Context(), userID, deviceID, 45*time.Second)

	// Single context for all connection goroutines.
	ctx, cancel := context.WithCancel(r.Context())

	// Start heartbeat + session re-validation loops.
	// sessionRevalidateLoop cancels ctx when session is revoked.
	go h.heartbeatLoop(ctx, userID, deviceID)
	go h.sessionRevalidateLoop(ctx, cancel, sessionID)

	// Send connected message.
	h.hub.SendToUser(userUUID, ws.Message{
		Type:      "connected",
		Payload:   ConnectedPayload{SessionID: sessionID, DeviceID: deviceID, UserID: userID},
		Timestamp: time.Now().UTC(),
	})

	// readPump cancels ctx when it returns (connection closed).
	h.readPump(client, cancel)

	// Cleanup.
	cancel()
	h.connsMu.Lock()
	delete(h.conns, ticket)
	h.connsMu.Unlock()
	h.hub.UnregisterClient(client)
	h.presence.Remove(context.Background(), userID, deviceID)
	h.deviceRepo.SetDeviceOnline(context.Background(), deviceID, false)
}

// closeExistingForUser closes any existing WS connection for the given user.
func (h *WSHandler) closeExistingForUser(userID uuid.UUID) {
	h.hub.CloseClientForUser(userID)
}

// heartbeatLoop monitors client heartbeats and marks offline on timeout.
func (h *WSHandler) heartbeatLoop(ctx context.Context, userID, deviceID string) {
	interval := time.Duration(h.hub.Config().HeartbeatInterval) * time.Second
	timeout := time.Duration(h.hub.Config().HeartbeatTimeout) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	lastHeartbeat := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Since(lastHeartbeat) > timeout {
				h.log.Warn("realtime ws: heartbeat timeout",
					zap.String("user_id", userID), zap.String("device_id", deviceID))
				h.presence.Remove(ctx, userID, deviceID)
				h.deviceRepo.SetDeviceOnline(context.Background(), deviceID, false)
				return
			}
		}
	}
}

// sessionRevalidateLoop periodically checks if the session is still valid.
// If revoked, cancels the connection context to close the WS.
func (h *WSHandler) sessionRevalidateLoop(ctx context.Context, cancel context.CancelFunc, sessionID string) {
	defer cancel()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			revoked, err := h.sessionRevoked(sessionID)
			if err != nil {
				continue
			}
			if revoked {
				h.log.Warn("realtime ws: session revoked during connection",
					zap.String("session_id", sessionID))
				return
			}
		}
	}
}

// readPump reads messages from the WS connection.
// Handles heartbeat messages from the client.
// Cancels the context when the read loop ends.
func (h *WSHandler) readPump(client *ws.Client, cancel context.CancelFunc) {
	defer cancel()

	conn := client.Conn
	conn.SetReadLimit(65536) // 64KB max message size
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				h.log.Warn("realtime ws: read error", zap.String("user_id", client.UserID.String()), zap.Error(err))
			}
			return
		}

		var msg WSMessage
		if err := json.Unmarshal(message, &msg); err != nil {
			h.log.Warn("realtime ws: invalid message", zap.String("user_id", client.UserID.String()), zap.Error(err))
			continue
		}

		switch msg.Type {
		case "heartbeat":
			var hp HeartbeatPayload
			if data, err := json.Marshal(msg.Payload); err == nil {
				if err := json.Unmarshal(data, &hp); err == nil && hp.DeviceID != "" {
					h.presence.Heartbeat(context.Background(), client.UserID.String(), hp.DeviceID, 45*time.Second)
					h.deviceRepo.UpdateLastSeen(context.Background(), hp.DeviceID)
					h.deviceRepo.SetDeviceOnline(context.Background(), hp.DeviceID, true)
					// Echo heartbeat_ack.
					h.hub.SendToUser(client.UserID, ws.Message{
						Type:      "heartbeat_ack",
						Timestamp: time.Now().UTC(),
					})
				}
			}
		case "ping":
			h.hub.SendToUser(client.UserID, ws.Message{Type: "pong"})
		}
	}
}

// deviceIDFromSession derives a stable device ID from a session UUID.
func deviceIDFromSession(sessionID uuid.UUID) string {
	return "dev_" + sessionID.String()
}
