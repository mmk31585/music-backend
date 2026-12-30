package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
	"github.com/redis/go-redis/v9"
)

const (
	relayStateTTL = 5 * time.Minute
	relayCmdTTL   = 2 * time.Minute
	relayAckTTL   = 2 * time.Minute
	relayMaxCmds  = 20
)

var popCommandsScript = redis.NewScript(`
local items = redis.call('LRANGE', KEYS[1], 0, -1)
if #items > 0 then
  redis.call('DEL', KEYS[1])
end
return items
`)

func relayStateKey(userID string) string {
	return "realtime:state:" + userID
}

func relayDeviceStateKey(userID, deviceID string) string {
	return "realtime:state:" + userID + ":" + deviceID
}

func relayCmdKey(userID, deviceID string) string {
	return "realtime:cmds:" + userID + ":" + deviceID
}

func relayAckKey(userID, ackID string) string {
	return "realtime:cmdack:" + userID + ":" + ackID
}

// RelayCommand represents a queued remote playback or transfer command.
type RelayCommand struct {
	ID             string         `json:"id,omitempty"`
	Command        string         `json:"command"`
	TargetDeviceID string         `json:"targetDeviceId"`
	SourceDeviceID string         `json:"sourceDeviceId,omitempty"`
	TransferID     string         `json:"transferId,omitempty"`
	Payload        map[string]any `json:"payload,omitempty"`
	CreatedAt      int64          `json:"createdAt"`
}

// CommandAck records the acknowledgement result for a command or transfer.
type CommandAck struct {
	CommandID      string `json:"commandId,omitempty"`
	TransferID     string `json:"transferId,omitempty"`
	DeviceID       string `json:"deviceId,omitempty"`
	OK             bool   `json:"ok"`
	Error          string `json:"error,omitempty"`
	ActiveDeviceID string `json:"activeDeviceId,omitempty"`
	AckedAt        int64  `json:"ackedAt"`
}

// deviceRelayStore is a lightweight thread-safe in-memory fallback relay for
// single-instance dev/tests or transient Redis outages.
type deviceRelayStore struct {
	mu           sync.Mutex
	states       map[string]map[string]any // userID -> latest playback state snapshot
	deviceStates map[string]map[string]any // userID:deviceID -> device playback state snapshot
	commands     map[string][]RelayCommand // userID:deviceID -> pending commands
	acks         map[string]CommandAck     // userID:ackID -> ack receipt
}

func newDeviceRelayStore() *deviceRelayStore {
	return &deviceRelayStore{
		states:       make(map[string]map[string]any),
		deviceStates: make(map[string]map[string]any),
		commands:     make(map[string][]RelayCommand),
		acks:         make(map[string]CommandAck),
	}
}

var defaultRelay = newDeviceRelayStore()

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		cp := make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
		return cp
	}
	var cp map[string]any
	if err := json.Unmarshal(raw, &cp); err != nil {
		cp = make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
	}
	return cp
}

func isStateFresh(st map[string]any) bool {
	if st == nil {
		return false
	}
	raw, ok := st["updatedAt"]
	if !ok {
		return true
	}
	var ts int64
	switch v := raw.(type) {
	case int64:
		ts = v
	case float64:
		ts = int64(v)
	case json.Number:
		if parsed, err := v.Int64(); err == nil {
			ts = parsed
		}
	default:
		return true
	}
	if ts <= 0 {
		return true
	}
	return time.Now().UnixMilli()-ts <= relayStateTTL.Milliseconds()
}

func filterFreshCommands(cmds []RelayCommand) []RelayCommand {
	if len(cmds) == 0 {
		return []RelayCommand{}
	}
	cutoff := time.Now().UnixMilli() - relayCmdTTL.Milliseconds()
	out := make([]RelayCommand, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd.CreatedAt == 0 || cmd.CreatedAt >= cutoff {
			out = append(out, cmd)
		}
	}
	return out
}

func (s *deviceRelayStore) setState(userID string, state map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state == nil {
		return
	}
	cp := cloneMap(state)
	cp["updatedAt"] = time.Now().UnixMilli()
	s.states[userID] = cp
	if devID := extractString(cp, "activeDeviceId"); devID != "" {
		s.deviceStates[userID+":"+devID] = cloneMap(cp)
	}
}

func (s *deviceRelayStore) getState(userID string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[userID]
	if !ok || !isStateFresh(st) {
		delete(s.states, userID)
		return nil
	}
	return cloneMap(st)
}

func (s *deviceRelayStore) getDeviceState(userID, deviceID string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + ":" + deviceID
	st, ok := s.deviceStates[key]
	if !ok || !isStateFresh(st) {
		delete(s.deviceStates, key)
		return nil
	}
	return cloneMap(st)
}

func (s *deviceRelayStore) clearDeviceState(userID, deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.deviceStates, userID+":"+deviceID)
	if st, ok := s.states[userID]; ok && extractString(st, "activeDeviceId") == deviceID {
		delete(s.states, userID)
	}
}

func (s *deviceRelayStore) pushCommand(userID string, cmd RelayCommand) RelayCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cmd.ID == "" {
		cmd.ID = uuid.NewString()
	}
	if strings.EqualFold(cmd.Command, "TRANSFER") && cmd.TransferID == "" {
		cmd.TransferID = uuid.NewString()
	}
	cmd.CreatedAt = time.Now().UnixMilli()
	cmd.Payload = cloneMap(cmd.Payload)
	key := userID + ":" + cmd.TargetDeviceID
	queue := append(filterFreshCommands(s.commands[key]), cmd)
	if len(queue) > relayMaxCmds {
		queue = queue[len(queue)-relayMaxCmds:]
	}
	s.commands[key] = queue
	return cmd
}

func (s *deviceRelayStore) popCommands(userID, deviceID string) []RelayCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + ":" + deviceID
	cmds := filterFreshCommands(s.commands[key])
	delete(s.commands, key)
	return cmds
}

func (s *deviceRelayStore) peekCommands(userID, deviceID string) []RelayCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + ":" + deviceID
	cmds := filterFreshCommands(s.commands[key])
	if len(cmds) == 0 {
		delete(s.commands, key)
		return []RelayCommand{}
	}
	s.commands[key] = cmds
	out := make([]RelayCommand, len(cmds))
	for i, cmd := range cmds {
		cmd.Payload = cloneMap(cmd.Payload)
		out[i] = cmd
	}
	return out
}

func (s *deviceRelayStore) clearCommands(userID, deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.commands, userID+":"+deviceID)
}

func (s *deviceRelayStore) ackCommand(userID string, ack CommandAck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ack.AckedAt == 0 {
		ack.AckedAt = time.Now().UnixMilli()
	}
	if ack.CommandID != "" {
		s.acks[userID+":"+ack.CommandID] = ack
	}
	if ack.TransferID != "" {
		s.acks[userID+":"+ack.TransferID] = ack
	}
	// Remove matching command from pending queue (for peek -> ack clients).
	if ack.DeviceID != "" {
		key := userID + ":" + ack.DeviceID
		if existing, ok := s.commands[key]; ok {
			kept := existing[:0]
			for _, cmd := range filterFreshCommands(existing) {
				if (ack.CommandID != "" && cmd.ID == ack.CommandID) ||
					(ack.TransferID != "" && cmd.TransferID == ack.TransferID) {
					continue
				}
				kept = append(kept, cmd)
			}
			if len(kept) == 0 {
				delete(s.commands, key)
			} else {
				s.commands[key] = kept
			}
		}
	}
}

func (s *deviceRelayStore) getAck(userID, ackID string) (CommandAck, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ack, ok := s.acks[userID+":"+ackID]
	if !ok {
		return CommandAck{}, false
	}
	if time.Now().UnixMilli()-ack.AckedAt > relayAckTTL.Milliseconds() {
		delete(s.acks, userID+":"+ackID)
		return CommandAck{}, false
	}
	return ack, true
}

// RelayStore provides Redis-backed cross-instance playback state, command queue,
// and ACK tracking with a thread-safe TTL-enforced in-memory fallback.
type RelayStore struct {
	rdb *redis.Client
	mem *deviceRelayStore
}

// NewRelayStore creates a RelayStore backed by rdb (or in-memory fallback when nil).
func NewRelayStore(rdb *redis.Client) *RelayStore {
	return &RelayStore{
		rdb: rdb,
		mem: newDeviceRelayStore(),
	}
}

func (rs *RelayStore) SetState(ctx context.Context, userID string, state map[string]any) map[string]any {
	cp := cloneMap(state)
	if cp == nil {
		return nil
	}
	cp["updatedAt"] = time.Now().UnixMilli()
	activeDevID := extractString(cp, "activeDeviceId")
	if rs.rdb != nil {
		if raw, err := json.Marshal(cp); err == nil {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			pipe := rs.rdb.Pipeline()
			pipe.Set(rctx, relayStateKey(userID), raw, relayStateTTL)
			if activeDevID != "" {
				pipe.Set(rctx, relayDeviceStateKey(userID, activeDevID), raw, relayStateTTL)
			}
			if _, err := pipe.Exec(rctx); err == nil {
				return cp
			}
		}
	}
	rs.mem.setState(userID, cp)
	return cp
}

func (rs *RelayStore) GetState(ctx context.Context, userID string) map[string]any {
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := rs.rdb.Get(rctx, relayStateKey(userID)).Bytes()
		if err == redis.Nil {
			return nil
		}
		if err == nil {
			var state map[string]any
			if jsonErr := json.Unmarshal(raw, &state); jsonErr == nil && isStateFresh(state) {
				return state
			}
			return nil
		}
	}
	return rs.mem.getState(userID)
}

func (rs *RelayStore) GetDeviceState(ctx context.Context, userID, deviceID string) map[string]any {
	if deviceID == "" {
		return nil
	}
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := rs.rdb.Get(rctx, relayDeviceStateKey(userID, deviceID)).Bytes()
		if err == redis.Nil {
			return nil
		}
		if err == nil {
			var state map[string]any
			if jsonErr := json.Unmarshal(raw, &state); jsonErr == nil && isStateFresh(state) {
				return state
			}
			return nil
		}
	}
	return rs.mem.getDeviceState(userID, deviceID)
}

func (rs *RelayStore) ClearDeviceState(ctx context.Context, userID, deviceID string) {
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_ = rs.rdb.Del(rctx, relayDeviceStateKey(userID, deviceID)).Err()
		if raw, err := rs.rdb.Get(rctx, relayStateKey(userID)).Bytes(); err == nil {
			var st map[string]any
			if json.Unmarshal(raw, &st) == nil && extractString(st, "activeDeviceId") == deviceID {
				_ = rs.rdb.Del(rctx, relayStateKey(userID)).Err()
			}
		}
	}
	rs.mem.clearDeviceState(userID, deviceID)
}

func (rs *RelayStore) PushCommand(ctx context.Context, userID string, cmd RelayCommand) RelayCommand {
	if cmd.ID == "" {
		cmd.ID = uuid.NewString()
	}
	if strings.EqualFold(cmd.Command, "TRANSFER") && cmd.TransferID == "" {
		cmd.TransferID = uuid.NewString()
	}
	cmd.CreatedAt = time.Now().UnixMilli()
	cmd.Payload = cloneMap(cmd.Payload)

	if rs.rdb != nil {
		if raw, err := json.Marshal(cmd); err == nil {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			key := relayCmdKey(userID, cmd.TargetDeviceID)
			pipe := rs.rdb.Pipeline()
			pipe.RPush(rctx, key, raw)
			pipe.LTrim(rctx, key, -relayMaxCmds, -1)
			pipe.Expire(rctx, key, relayCmdTTL)
			if _, err := pipe.Exec(rctx); err == nil {
				return cmd
			}
		}
	}
	return rs.mem.pushCommand(userID, cmd)
}

func (rs *RelayStore) PopCommands(ctx context.Context, userID, deviceID string) []RelayCommand {
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		vals, err := popCommandsScript.Run(rctx, rs.rdb, []string{relayCmdKey(userID, deviceID)}).StringSlice()
		if err == nil {
			cmds := make([]RelayCommand, 0, len(vals))
			for _, v := range vals {
				var cmd RelayCommand
				if jsonErr := json.Unmarshal([]byte(v), &cmd); jsonErr == nil {
					cmds = append(cmds, cmd)
				}
			}
			return filterFreshCommands(cmds)
		}
	}
	return rs.mem.popCommands(userID, deviceID)
}

func (rs *RelayStore) PeekCommands(ctx context.Context, userID, deviceID string) []RelayCommand {
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		vals, err := rs.rdb.LRange(rctx, relayCmdKey(userID, deviceID), 0, -1).Result()
		if err == nil {
			cmds := make([]RelayCommand, 0, len(vals))
			for _, v := range vals {
				var cmd RelayCommand
				if jsonErr := json.Unmarshal([]byte(v), &cmd); jsonErr == nil {
					cmds = append(cmds, cmd)
				}
			}
			return filterFreshCommands(cmds)
		}
	}
	return rs.mem.peekCommands(userID, deviceID)
}

func (rs *RelayStore) ClearCommands(ctx context.Context, userID, deviceID string) {
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_ = rs.rdb.Del(rctx, relayCmdKey(userID, deviceID)).Err()
	}
	rs.mem.clearCommands(userID, deviceID)
}

func (rs *RelayStore) AckCommand(ctx context.Context, userID string, ack CommandAck) CommandAck {
	if ack.AckedAt == 0 {
		ack.AckedAt = time.Now().UnixMilli()
	}
	if rs.rdb != nil {
		if raw, err := json.Marshal(ack); err == nil {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			pipe := rs.rdb.Pipeline()
			if ack.CommandID != "" {
				pipe.Set(rctx, relayAckKey(userID, ack.CommandID), raw, relayAckTTL)
			}
			if ack.TransferID != "" {
				pipe.Set(rctx, relayAckKey(userID, ack.TransferID), raw, relayAckTTL)
			}
			_, _ = pipe.Exec(rctx)

			// Remove matching pending command if deviceId provided (peek -> ack flow).
			if ack.DeviceID != "" {
				key := relayCmdKey(userID, ack.DeviceID)
				if vals, err := rs.rdb.LRange(rctx, key, 0, -1).Result(); err == nil && len(vals) > 0 {
					var kept []any
					removed := false
					for _, v := range vals {
						var cmd RelayCommand
						if json.Unmarshal([]byte(v), &cmd) == nil {
							if (ack.CommandID != "" && cmd.ID == ack.CommandID) ||
								(ack.TransferID != "" && cmd.TransferID == ack.TransferID) {
								removed = true
								continue
							}
						}
						kept = append(kept, v)
					}
					if removed {
						p2 := rs.rdb.Pipeline()
						p2.Del(rctx, key)
						if len(kept) > 0 {
							p2.RPush(rctx, key, kept...)
							p2.Expire(rctx, key, relayCmdTTL)
						}
						_, _ = p2.Exec(rctx)
					}
				}
			}
		}
	}
	rs.mem.ackCommand(userID, ack)
	return ack
}

func (rs *RelayStore) GetAck(ctx context.Context, userID, ackID string) (CommandAck, bool) {
	if ackID == "" {
		return CommandAck{}, false
	}
	if rs.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := rs.rdb.Get(rctx, relayAckKey(userID, ackID)).Bytes()
		if err == redis.Nil {
			return CommandAck{}, false
		}
		if err == nil {
			var ack CommandAck
			if jsonErr := json.Unmarshal(raw, &ack); jsonErr == nil {
				return ack, true
			}
		}
	}
	return rs.mem.getAck(userID, ackID)
}

func (h *Handler) relayStore() *RelayStore {
	if h.relay != nil {
		return h.relay
	}
	return &RelayStore{
		rdb: h.rdb,
		mem: defaultRelay,
	}
}

func extractString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func extractBool(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func extractInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}

func toDevicePlaybackState(m map[string]any) *DevicePlaybackState {
	if len(m) == 0 || !isStateFresh(m) {
		return nil
	}
	trackID := extractString(m, "trackId")
	title := extractString(m, "title")
	artist := extractString(m, "artist")
	if trackID == "" && title == "" && artist == "" {
		return nil
	}
	isPlaying, _ := extractBool(m, "isPlaying")
	st := &DevicePlaybackState{
		ActiveDeviceID: extractString(m, "activeDeviceId"),
		TrackID:        trackID,
		Title:          title,
		Artist:         artist,
		CoverURL:       extractString(m, "coverUrl"),
		IsPlaying:      isPlaying,
		PositionMs:     extractInt64(m, "positionMs"),
		DurationMs:     extractInt64(m, "durationMs"),
		ShuffleMode:    extractString(m, "shuffleMode"),
		RepeatMode:     extractString(m, "repeatMode"),
		UpdatedAt:      extractInt64(m, "updatedAt"),
	}
	if sh, ok := extractBool(m, "shuffle"); ok {
		st.Shuffle = &sh
	}
	return st
}

// PostPlaybackStateHandler stores the caller's latest playback state and refreshes liveness.
func (h *Handler) PostPlaybackStateHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	var body map[string]any
	if err := json.NewDecoder(c.Request.Body).Decode(&body); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid playback state body", err))
		return
	}
	activeDevID := extractString(body, "activeDeviceId")
	if activeDevID == "" {
		activeDevID = c.GetHeader("X-Device-Id")
		if activeDevID != "" {
			body["activeDeviceId"] = activeDevID
		}
	}
	saved := h.relayStore().SetState(c.Request.Context(), userID, body)
	h.touchDevicePresence(c, userID, activeDevID)
	response.Success(c, http.StatusOK, "state updated", saved)
}

// GetPlaybackStateHandler returns the user's latest playback state.
func (h *Handler) GetPlaybackStateHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	deviceID := c.Query("deviceId")
	var state map[string]any
	if deviceID != "" {
		state = h.relayStore().GetDeviceState(c.Request.Context(), userID, deviceID)
	} else {
		state = h.relayStore().GetState(c.Request.Context(), userID)
	}
	response.Success(c, http.StatusOK, "playback state", state)
}

// PostDeviceCommandHandler queues a remote command or transfer for a target device.
func (h *Handler) PostDeviceCommandHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	var cmd RelayCommand
	if err := c.ShouldBindJSON(&cmd); err != nil || cmd.TargetDeviceID == "" || cmd.Command == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "targetDeviceId and command are required", err))
		return
	}
	h.enqueueAndRespond(c, userID, cmd)
}

// PostDeviceCommandByIDHandler queues a remote command targeting the path device ID.
func (h *Handler) PostDeviceCommandByIDHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	targetID := strings.TrimSpace(c.Param("id"))
	if targetID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "device id is required", nil))
		return
	}
	var cmd RelayCommand
	if err := c.ShouldBindJSON(&cmd); err != nil || cmd.Command == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "command is required", err))
		return
	}
	cmd.TargetDeviceID = targetID
	h.enqueueAndRespond(c, userID, cmd)
}

func (h *Handler) touchDevicePresence(c *gin.Context, userID, deviceID string) {
	if h.service == nil || deviceID == "" {
		return
	}
	type presenceToucher interface {
		TouchPresence(ctx context.Context, userID, deviceID string)
	}
	if t, ok := h.service.(presenceToucher); ok {
		t.TouchPresence(c.Request.Context(), userID, deviceID)
		return
	}
	_, _ = h.service.HeartbeatDevice(c.Request.Context(), userID, c.GetString("current_session_id"), deviceID)
}

func (h *Handler) enqueueAndRespond(c *gin.Context, userID string, cmd RelayCommand) {
	if cmd.SourceDeviceID == "" {
		cmd.SourceDeviceID = strings.TrimSpace(c.GetHeader("X-Device-Id"))
	}
	queued := h.relayStore().PushCommand(c.Request.Context(), userID, cmd)
	h.touchDevicePresence(c, userID, cmd.SourceDeviceID)
	response.Success(c, http.StatusAccepted, "command queued", queued)
}

// TransferPlaybackHandler queues a durable TRANSFER command for a target device.
func (h *Handler) TransferPlaybackHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	var req TransferPlaybackRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.TargetDeviceID) == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "targetDeviceId is required", err))
		return
	}
	payload := req.Snapshot
	if len(payload) == 0 {
		payload = req.Payload
	}
	if payload == nil {
		payload = map[string]any{}
	}
	transferID := req.TransferID
	if transferID == "" {
		transferID = uuid.NewString()
	}
	cmd := RelayCommand{
		Command:        "TRANSFER",
		TargetDeviceID: req.TargetDeviceID,
		SourceDeviceID: req.SourceDeviceID,
		TransferID:     transferID,
		Payload:        payload,
	}
	h.enqueueAndRespond(c, userID, cmd)
}

// GetDeviceCommandsHandler pops (or peeks if ?peek=true) pending commands queued for the given device.
func (h *Handler) GetDeviceCommandsHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	deviceID := strings.TrimSpace(c.Query("deviceId"))
	if deviceID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "deviceId is required", nil))
		return
	}
	h.pollCommandsAndRespond(c, userID, deviceID)
}

// GetDeviceCommandsByIDHandler pops (or peeks if ?peek=true) pending commands for the path device ID.
func (h *Handler) GetDeviceCommandsByIDHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	deviceID := strings.TrimSpace(c.Param("id"))
	if deviceID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "device id is required", nil))
		return
	}
	h.pollCommandsAndRespond(c, userID, deviceID)
}

func (h *Handler) pollCommandsAndRespond(c *gin.Context, userID, deviceID string) {
	h.touchDevicePresence(c, userID, deviceID)
	peek := c.Query("peek") == "true" || c.Query("peek") == "1"
	var cmds []RelayCommand
	if peek {
		cmds = h.relayStore().PeekCommands(c.Request.Context(), userID, deviceID)
	} else {
		cmds = h.relayStore().PopCommands(c.Request.Context(), userID, deviceID)
	}
	response.Success(c, http.StatusOK, "pending commands", cmds)
}

// AckDeviceCommandHandler acknowledges a command or transfer.
func (h *Handler) AckDeviceCommandHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	var req CommandAckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid ack body", err))
		return
	}
	h.ackCommandAndRespond(c, userID, req)
}

// AckDeviceCommandByIDHandler acknowledges a command or transfer for the path device ID.
func (h *Handler) AckDeviceCommandByIDHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	var req CommandAckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid ack body", err))
		return
	}
	req.DeviceID = strings.TrimSpace(c.Param("id"))
	h.ackCommandAndRespond(c, userID, req)
}

func (h *Handler) ackCommandAndRespond(c *gin.Context, userID string, req CommandAckRequest) {
	if req.CommandID == "" && req.TransferID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "commandId or transferId is required", nil))
		return
	}
	okVal := true
	if req.OK != nil {
		okVal = *req.OK
	}
	if req.DeviceID == "" {
		req.DeviceID = strings.TrimSpace(c.GetHeader("X-Device-Id"))
	}
	ack := h.relayStore().AckCommand(c.Request.Context(), userID, CommandAck{
		CommandID:      req.CommandID,
		TransferID:     req.TransferID,
		DeviceID:       req.DeviceID,
		OK:             okVal,
		Error:          req.Error,
		ActiveDeviceID: req.ActiveDeviceID,
	})
	if h.service != nil && req.DeviceID != "" {
		_, _ = h.service.HeartbeatDevice(c.Request.Context(), userID, c.GetString("current_session_id"), req.DeviceID)
	}
	response.Success(c, http.StatusOK, "command acknowledged", ack)
}

// GetCommandAckHandler retrieves the acknowledgement receipt for a commandId or transferId.
func (h *Handler) GetCommandAckHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	ackID := strings.TrimSpace(c.Query("id"))
	if ackID == "" {
		ackID = strings.TrimSpace(c.Query("transferId"))
	}
	if ackID == "" {
		ackID = strings.TrimSpace(c.Query("commandId"))
	}
	if ackID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "id, commandId, or transferId is required", nil))
		return
	}
	ack, ok := h.relayStore().GetAck(c.Request.Context(), userID, ackID)
	if !ok {
		response.Success[any](c, http.StatusOK, "ack pending", nil)
		return
	}
	response.Success(c, http.StatusOK, "command ack", ack)
}
