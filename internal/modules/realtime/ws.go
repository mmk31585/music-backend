package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	ws "github.com/mmk31585/music-backend/internal/platform/ws"
	"go.uber.org/zap"
)

// WSHandler handles ticket-authenticated WebSocket connections for realtime.
// It wraps the platform ws.Hub and adds: ticket validation, session re-validation,
// device registration, presence heartbeats, durable relay fallback, and revocation handling.
type WSHandler struct {
	hub            *ws.Hub
	ticketSvc      *TicketService
	sessionRevoked func(sessionID string) (bool, error)
	deviceRepo     RepositoryInterface
	presence       *PresenceManager
	relay          *RelayStore
	log            *zap.Logger

	connsMu sync.RWMutex
	conns   map[string]*wsConn // ticket -> connection state
}

// SetRelayStore wires the shared durable relay store so commands targeting devices
// not connected to this WS hub are persisted for REST polling, and playback state
// updates are visible to GET /devices.
func (h *WSHandler) SetRelayStore(relay *RelayStore) {
	h.relay = relay
}

// wsConn holds per-connection metadata for multi-device fan-out.
type wsConn struct {
	userID        string
	sessionID     string
	deviceID      string
	clientDevID   atomic.Value // string (registered client deviceId sent via heartbeat)
	lastHeartbeat atomic.Int64 // unix nanos updated on every heartbeat/ping
	ticket        string
	conn          *websocket.Conn
	writeMu       sync.Mutex
}

func (wc *wsConn) matchesTarget(targetDeviceID string) bool {
	if targetDeviceID == "" {
		return true
	}
	if wc.deviceID == targetDeviceID {
		return true
	}
	if cid, ok := wc.clientDevID.Load().(string); ok && cid != "" && cid == targetDeviceID {
		return true
	}
	return false
}

func (wc *wsConn) writeJSON(msg ws.Message) error {
	wc.writeMu.Lock()
	defer wc.writeMu.Unlock()
	if wc.conn == nil {
		return nil
	}
	_ = wc.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return wc.conn.WriteJSON(msg)
}

// relayToUserDevices sends a message to active device connections of the same user.
// When excludeTicket is non-empty, the sender connection is skipped.
// When targetDeviceID is non-empty, only connections matching that device receive the message.
func (h *WSHandler) relayToUserDevices(userID, excludeTicket, targetDeviceID string, msg ws.Message) int {
	h.connsMu.RLock()
	targets := make([]*wsConn, 0, len(h.conns))
	for t, wc := range h.conns {
		if wc.userID == userID && (excludeTicket == "" || t != excludeTicket) && wc.matchesTarget(targetDeviceID) {
			targets = append(targets, wc)
		}
	}
	h.connsMu.RUnlock()

	delivered := 0
	for _, wc := range targets {
		if err := wc.writeJSON(msg); err != nil {
			h.log.Warn("realtime ws: relay write failed",
				zap.String("user_id", userID),
				zap.String("device_id", wc.deviceID),
				zap.String("type", msg.Type),
				zap.Error(err),
			)
			continue
		}
		delivered++
	}
	return delivered
}

// NewWSHandler creates a WS handler for realtime connections.
func NewWSHandler(hub *ws.Hub, ticketSvc *TicketService, sessionRevoked func(sessionID string) (bool, error), deviceRepo RepositoryInterface, presence *PresenceManager, log *zap.Logger) *WSHandler {
	if log == nil {
		log = zap.NewNop()
	}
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
		ticketPreview := ticket
		if len(ticketPreview) > 8 {
			ticketPreview = ticketPreview[:8]
		}
		h.log.Warn("realtime ws: ticket consume failed",
			zap.String("ticket", ticketPreview), zap.Error(err))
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

	// Close only a stale connection for the same session/device,
	// allowing multiple distinct devices (phone + laptop + tablet) to stay online together.
	h.closeExistingForSession(sessionID)

	// Register connection state.
	wc := &wsConn{
		userID:    userID,
		sessionID: sessionID,
		deviceID:  deviceID,
		ticket:    ticket,
		conn:      conn,
	}
	wc.lastHeartbeat.Store(time.Now().UnixNano())
	wc.clientDevID.Store("")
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

	// Mark device online (best-effort; session-backed device rows match on heartbeat).
	_, _ = h.deviceRepo.TouchSessionDevice(r.Context(), userID, sessionID)
	_ = h.deviceRepo.SetDeviceOnlineByDeviceID(r.Context(), userID, deviceID, true)
	if h.presence != nil {
		_ = h.presence.Heartbeat(r.Context(), userID, deviceID, DeviceOnlineWindow)
	}

	// Single context for all connection goroutines.
	ctx, cancel := context.WithCancel(r.Context())

	// Start heartbeat + session re-validation loops.
	// sessionRevalidateLoop cancels ctx when session is revoked.
	go h.heartbeatLoop(ctx, wc, userID, deviceID)
	go h.sessionRevalidateLoop(ctx, cancel, sessionID)

	// Send connected message to this device and announce presence to sibling devices.
	_ = wc.writeJSON(ws.Message{
		Type:      "connected",
		Payload:   ConnectedPayload{SessionID: sessionID, DeviceID: deviceID, UserID: userID},
		Timestamp: time.Now().UTC(),
	})
	h.relayToUserDevices(userID, ticket, "", ws.Message{
		Type:      "device.connected",
		Payload:   map[string]any{"deviceId": deviceID, "sessionId": sessionID},
		Timestamp: time.Now().UTC(),
	})

	// readPump cancels ctx when it returns (connection closed).
	h.readPump(client, wc, cancel)

	// Cleanup.
	cancel()
	h.connsMu.Lock()
	delete(h.conns, ticket)
	h.connsMu.Unlock()
	h.hub.UnregisterClient(client)
	if h.presence != nil {
		_ = h.presence.Remove(context.Background(), userID, deviceID)
	}
	_ = h.deviceRepo.SetDeviceOnlineByDeviceID(context.Background(), userID, deviceID, false)
	if cid, ok := wc.clientDevID.Load().(string); ok && cid != "" && cid != deviceID {
		if h.presence != nil {
			_ = h.presence.Remove(context.Background(), userID, cid)
		}
		_ = h.deviceRepo.SetDeviceOnlineByDeviceID(context.Background(), userID, cid, false)
	}
	h.relayToUserDevices(userID, ticket, "", ws.Message{
		Type:      "device.disconnected",
		Payload:   map[string]any{"deviceId": deviceID, "sessionId": sessionID},
		Timestamp: time.Now().UTC(),
	})
}

// closeExistingForSession closes a previous connection for the exact same session ID.
func (h *WSHandler) closeExistingForSession(sessionID string) {
	h.connsMu.RLock()
	var stale []*wsConn
	for _, wc := range h.conns {
		if wc.sessionID == sessionID && wc.conn != nil {
			stale = append(stale, wc)
		}
	}
	h.connsMu.RUnlock()

	for _, wc := range stale {
		_ = wc.conn.Close()
	}
}

// heartbeatLoop monitors client heartbeats and marks offline on timeout.
func (h *WSHandler) heartbeatLoop(ctx context.Context, wc *wsConn, userID, deviceID string) {
	interval := time.Duration(h.hub.Config().HeartbeatInterval) * time.Second
	timeout := time.Duration(h.hub.Config().HeartbeatTimeout) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			last := time.Unix(0, wc.lastHeartbeat.Load())
			if time.Since(last) > timeout {
				h.log.Warn("realtime ws: heartbeat timeout",
					zap.String("user_id", userID), zap.String("device_id", deviceID))
				if h.presence != nil {
					_ = h.presence.Remove(ctx, userID, deviceID)
				}
				_ = h.deviceRepo.SetDeviceOnlineByDeviceID(context.Background(), userID, deviceID, false)
				if cid, ok := wc.clientDevID.Load().(string); ok && cid != "" && cid != deviceID {
					if h.presence != nil {
						_ = h.presence.Remove(ctx, userID, cid)
					}
					_ = h.deviceRepo.SetDeviceOnlineByDeviceID(context.Background(), userID, cid, false)
				}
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
func (h *WSHandler) readPump(client *ws.Client, wc *wsConn, cancel context.CancelFunc) {
	defer cancel()

	conn := client.Conn
	conn.SetReadLimit(65536) // 64KB max message size
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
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
			wc.lastHeartbeat.Store(time.Now().UnixNano())
			var hp HeartbeatPayload
			if data, err := json.Marshal(msg.Payload); err == nil {
				if err := json.Unmarshal(data, &hp); err == nil && hp.DeviceID != "" {
					wc.clientDevID.Store(hp.DeviceID)
					if h.presence != nil {
						_ = h.presence.Heartbeat(context.Background(), wc.userID, hp.DeviceID, DeviceOnlineWindow)
					}
					_ = h.deviceRepo.UpdateDeviceLastSeenByDeviceID(context.Background(), wc.userID, hp.DeviceID)
					_ = h.deviceRepo.SetDeviceOnlineByDeviceID(context.Background(), wc.userID, hp.DeviceID, true)
					// Echo heartbeat_ack back to sender.
					_ = wc.writeJSON(ws.Message{
						Type:      "heartbeat_ack",
						Timestamp: time.Now().UTC(),
					})
				}
			}
		case "ping":
			wc.lastHeartbeat.Store(time.Now().UnixNano())
			_ = wc.writeJSON(ws.Message{Type: "pong", Timestamp: time.Now().UTC()})
		case "playback.state":
			if h.relay != nil {
				if payloadMap, ok := msg.Payload.(map[string]any); ok {
					h.relay.SetState(context.Background(), wc.userID, payloadMap)
				}
			}
			h.relayToUserDevices(wc.userID, wc.ticket, "", ws.Message{
				Type:      msg.Type,
				Payload:   msg.Payload,
				Timestamp: time.Now().UTC(),
			})
		case "device.transfer_ack":
			if h.relay != nil {
				if payloadMap, ok := msg.Payload.(map[string]any); ok {
					okVal, _ := extractBool(payloadMap, "ok")
					h.relay.AckCommand(context.Background(), wc.userID, CommandAck{
						CommandID:      extractString(payloadMap, "commandId"),
						TransferID:     extractString(payloadMap, "transferId"),
						DeviceID:       extractString(payloadMap, "activeDeviceId"),
						OK:             okVal,
						Error:          extractString(payloadMap, "error"),
						ActiveDeviceID: extractString(payloadMap, "activeDeviceId"),
					})
				}
			}
			h.relayToUserDevices(wc.userID, wc.ticket, "", ws.Message{
				Type:      msg.Type,
				Payload:   msg.Payload,
				Timestamp: time.Now().UTC(),
			})
		case "playback.command", "device.transfer":
			payloadMap, _ := msg.Payload.(map[string]any)
			targetID := extractString(payloadMap, "targetDeviceId")
			// Relay strictly to sibling devices (and target device when specified) of the same authenticated user.
			// Never trust any userId supplied by the client payload.
			delivered := h.relayToUserDevices(wc.userID, wc.ticket, targetID, ws.Message{
				Type:      msg.Type,
				Payload:   msg.Payload,
				Timestamp: time.Now().UTC(),
			})
			if delivered == 0 && targetID != "" && h.relay != nil {
				// Target device is not on this in-memory WS hub — persist durably
				// so serverless / REST-polling clients never drop the command.
				cmdName := extractString(payloadMap, "command")
				cmdPayload := payloadMap
				if msg.Type == "device.transfer" {
					cmdName = "TRANSFER"
					if snap, ok := payloadMap["snapshot"].(map[string]any); ok && snap != nil {
						cmdPayload = snap
					}
				}
				if cmdName != "" {
					h.relay.PushCommand(context.Background(), wc.userID, RelayCommand{
						ID:             extractString(payloadMap, "commandId"),
						Command:        cmdName,
						TargetDeviceID: targetID,
						SourceDeviceID: extractString(payloadMap, "sourceDeviceId"),
						TransferID:     extractString(payloadMap, "transferId"),
						Payload:        cmdPayload,
					})
				}
			}
			if msg.Type == "device.transfer" && delivered == 0 {
				targetOnline := targetID != "" && h.presence != nil && h.presence.IsOnline(context.Background(), wc.userID, targetID)
				if !targetOnline {
					_ = wc.writeJSON(ws.Message{
						Type: "device.transfer_ack",
						Payload: map[string]any{
							"ok":         false,
							"transferId": extractString(payloadMap, "transferId"),
							"error":      "NO_ONLINE_TARGET_DEVICE",
						},
						Timestamp: time.Now().UTC(),
					})
				}
			}
		case "library.like_updated", "playlist.updated":
			// Relay strictly to sibling devices of the same authenticated user.
			h.relayToUserDevices(wc.userID, wc.ticket, "", ws.Message{
				Type:      msg.Type,
				Payload:   msg.Payload,
				Timestamp: time.Now().UTC(),
			})
		}
	}
}

// deviceIDFromSession derives a stable device ID from a session UUID.
func deviceIDFromSession(sessionID uuid.UUID) string {
	return "dev_" + sessionID.String()
}
