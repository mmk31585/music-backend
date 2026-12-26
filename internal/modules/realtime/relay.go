package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

const (
	relayStateTTL = 5 * time.Minute
	relayCmdTTL   = 2 * time.Minute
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

func relayCmdKey(userID, deviceID string) string {
	return "realtime:cmds:" + userID + ":" + deviceID
}

// RelayCommand represents a queued remote playback or transfer command.
type RelayCommand struct {
	Command        string         `json:"command"`
	TargetDeviceID string         `json:"targetDeviceId"`
	SourceDeviceID string         `json:"sourceDeviceId,omitempty"`
	TransferID     string         `json:"transferId,omitempty"`
	Payload        map[string]any `json:"payload,omitempty"`
	CreatedAt      int64          `json:"createdAt"`
}

// deviceRelayStore is a lightweight thread-safe relay for serverless deployments
// where persistent WebSocket connections cannot be shared across instances.
type deviceRelayStore struct {
	mu       sync.Mutex
	states   map[string]map[string]any // userID -> latest playback state snapshot
	commands map[string][]RelayCommand // userID:deviceID -> pending commands
}

var defaultRelay = &deviceRelayStore{
	states:   make(map[string]map[string]any),
	commands: make(map[string][]RelayCommand),
}

func (s *deviceRelayStore) setState(userID string, state map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state == nil {
		return
	}
	state["updatedAt"] = time.Now().UnixMilli()
	s.states[userID] = state
}

func (s *deviceRelayStore) getState(userID string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[userID]
	if !ok {
		return nil
	}
	return st
}

func (s *deviceRelayStore) pushCommand(userID string, cmd RelayCommand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + ":" + cmd.TargetDeviceID
	cmd.CreatedAt = time.Now().UnixMilli()
	queue := append(s.commands[key], cmd)
	if len(queue) > 20 {
		queue = queue[len(queue)-20:]
	}
	s.commands[key] = queue
}

func (s *deviceRelayStore) popCommands(userID, deviceID string) []RelayCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := userID + ":" + deviceID
	cmds := s.commands[key]
	if len(cmds) == 0 {
		return []RelayCommand{}
	}
	delete(s.commands, key)
	return cmds
}

// PostPlaybackStateHandler stores the caller's latest playback state.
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
	body["updatedAt"] = time.Now().UnixMilli()
	if h.rdb != nil {
		if raw, err := json.Marshal(body); err == nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			if err := h.rdb.Set(ctx, relayStateKey(userID), raw, relayStateTTL).Err(); err == nil {
				response.Success(c, http.StatusOK, "state updated", body)
				return
			}
		}
	}
	defaultRelay.setState(userID, body)
	response.Success(c, http.StatusOK, "state updated", body)
}

// GetPlaybackStateHandler returns the user's latest playback state.
func (h *Handler) GetPlaybackStateHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	if h.rdb != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		raw, err := h.rdb.Get(ctx, relayStateKey(userID)).Bytes()
		if err == redis.Nil {
			response.Success[any](c, http.StatusOK, "playback state", nil)
			return
		}
		if err == nil {
			var state map[string]any
			if jsonErr := json.Unmarshal(raw, &state); jsonErr == nil {
				response.Success(c, http.StatusOK, "playback state", state)
				return
			}
		}
	}
	response.Success(c, http.StatusOK, "playback state", defaultRelay.getState(userID))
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
	cmd.CreatedAt = time.Now().UnixMilli()
	if h.rdb != nil {
		if raw, err := json.Marshal(cmd); err == nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			key := relayCmdKey(userID, cmd.TargetDeviceID)
			pipe := h.rdb.Pipeline()
			pipe.RPush(ctx, key, raw)
			pipe.LTrim(ctx, key, -relayMaxCmds, -1)
			pipe.Expire(ctx, key, relayCmdTTL)
			if _, err := pipe.Exec(ctx); err == nil {
				response.Success(c, http.StatusAccepted, "command queued", cmd)
				return
			}
		}
	}
	defaultRelay.pushCommand(userID, cmd)
	response.Success(c, http.StatusAccepted, "command queued", cmd)
}

// GetDeviceCommandsHandler pops pending commands queued for the given device.
func (h *Handler) GetDeviceCommandsHandler(c *gin.Context) {
	userID := authUserID(c)
	if userID == "" {
		response.Error(c, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "authentication required", nil))
		return
	}
	deviceID := c.Query("deviceId")
	if deviceID == "" {
		response.Error(c, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "deviceId is required", nil))
		return
	}
	if h.rdb != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		vals, err := popCommandsScript.Run(ctx, h.rdb, []string{relayCmdKey(userID, deviceID)}).StringSlice()
		if err == nil {
			cmds := make([]RelayCommand, 0, len(vals))
			for _, v := range vals {
				var cmd RelayCommand
				if jsonErr := json.Unmarshal([]byte(v), &cmd); jsonErr == nil {
					cmds = append(cmds, cmd)
				}
			}
			response.Success(c, http.StatusOK, "pending commands", cmds)
			return
		}
	}
	cmds := defaultRelay.popCommands(userID, deviceID)
	response.Success(c, http.StatusOK, "pending commands", cmds)
}
