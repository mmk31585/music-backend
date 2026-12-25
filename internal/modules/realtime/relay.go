package realtime

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/response"
)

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
	cmds := defaultRelay.popCommands(userID, deviceID)
	response.Success(c, http.StatusOK, "pending commands", cmds)
}
