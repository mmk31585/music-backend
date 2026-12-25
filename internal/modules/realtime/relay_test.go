package realtime

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupRelayRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if userID != "" {
		r.Use(func(c *gin.Context) {
			c.Set("auth_user_id", userID)
			c.Next()
		})
	}
	h := &Handler{}
	r.POST("/devices/state", h.PostPlaybackStateHandler)
	r.GET("/devices/state", h.GetPlaybackStateHandler)
	r.POST("/devices/commands", h.PostDeviceCommandHandler)
	r.GET("/devices/commands", h.GetDeviceCommandsHandler)
	return r
}

func resetDefaultRelay() {
	defaultRelay.mu.Lock()
	defer defaultRelay.mu.Unlock()
	defaultRelay.states = make(map[string]map[string]any)
	defaultRelay.commands = make(map[string][]RelayCommand)
}

func TestDeviceRelayStoreState(t *testing.T) {
	s := &deviceRelayStore{
		states:   make(map[string]map[string]any),
		commands: make(map[string][]RelayCommand),
	}

	assert.Nil(t, s.getState("user-1"))

	s.setState("user-1", nil)
	assert.Nil(t, s.getState("user-1"))

	s.setState("user-1", map[string]any{"trackId": "t1", "isPlaying": true})
	st := s.getState("user-1")
	require.NotNil(t, st)
	assert.Equal(t, "t1", st["trackId"])
	assert.Equal(t, true, st["isPlaying"])
	assert.NotZero(t, st["updatedAt"])
}

func TestDeviceRelayStoreCommandsCapAndPop(t *testing.T) {
	s := &deviceRelayStore{
		states:   make(map[string]map[string]any),
		commands: make(map[string][]RelayCommand),
	}

	assert.Empty(t, s.popCommands("u1", "dev-1"))

	for i := 0; i < 25; i++ {
		s.pushCommand("u1", RelayCommand{
			Command:        "play",
			TargetDeviceID: "dev-1",
			TransferID:     "tx",
		})
	}

	cmds := s.popCommands("u1", "dev-1")
	assert.Len(t, cmds, 20)
	assert.NotZero(t, cmds[0].CreatedAt)
	// Pop drains queue
	assert.Empty(t, s.popCommands("u1", "dev-1"))
}

func TestRelayHandlers(t *testing.T) {
	resetDefaultRelay()

	t.Run("unauthorized requests return 401", func(t *testing.T) {
		r := setupRelayRouter("")
		for _, tc := range []struct {
			method string
			path   string
		}{
			{http.MethodPost, "/devices/state"},
			{http.MethodGet, "/devices/state"},
			{http.MethodPost, "/devices/commands"},
			{http.MethodGet, "/devices/commands?deviceId=d1"},
		} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString("{}"))
			r.ServeHTTP(w, req)
			assert.Equal(t, http.StatusUnauthorized, w.Code, tc.method+" "+tc.path)
		}
	})

	t.Run("state post and get", func(t *testing.T) {
		r := setupRelayRouter("user-state")

		badReq := httptest.NewRequest(http.MethodPost, "/devices/state", bytes.NewBufferString("{bad"))
		badW := httptest.NewRecorder()
		r.ServeHTTP(badW, badReq)
		assert.Equal(t, http.StatusBadRequest, badW.Code)

		body, err := json.Marshal(map[string]any{"trackId": "abc", "isPlaying": true})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/devices/state", bytes.NewReader(body)))
		assert.Equal(t, http.StatusOK, w.Code)

		gw := httptest.NewRecorder()
		r.ServeHTTP(gw, httptest.NewRequest(http.MethodGet, "/devices/state", nil))
		assert.Equal(t, http.StatusOK, gw.Code)
		assert.Contains(t, gw.Body.String(), "abc")
	})

	t.Run("commands post and get validation", func(t *testing.T) {
		r := setupRelayRouter("user-cmd")

		badW := httptest.NewRecorder()
		r.ServeHTTP(badW, httptest.NewRequest(http.MethodPost, "/devices/commands", bytes.NewBufferString(`{"command":"play"}`)))
		assert.Equal(t, http.StatusBadRequest, badW.Code)

		missingDevW := httptest.NewRecorder()
		r.ServeHTTP(missingDevW, httptest.NewRequest(http.MethodGet, "/devices/commands", nil))
		assert.Equal(t, http.StatusBadRequest, missingDevW.Code)

		cmdBody, err := json.Marshal(RelayCommand{
			Command:        "pause",
			TargetDeviceID: "android-1",
			SourceDeviceID: "web-1",
		})
		require.NoError(t, err)
		postW := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/devices/commands", bytes.NewReader(cmdBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(postW, req)
		assert.Equal(t, http.StatusAccepted, postW.Code)

		getW := httptest.NewRecorder()
		r.ServeHTTP(getW, httptest.NewRequest(http.MethodGet, "/devices/commands?deviceId=android-1", nil))
		assert.Equal(t, http.StatusOK, getW.Code)
		assert.Contains(t, getW.Body.String(), "pause")
	})
}
