package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/mmk31585/music-backend/internal/platform/ws"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type apiEnvelope[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func setupDeviceLifecycleEnv(t *testing.T) (*gin.Engine, *mockDeviceRepo, *PresenceManager, *RelayStore, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	repo := newMockDeviceRepo()
	presence := NewPresenceManager(rdb, zap.NewNop())
	relay := NewRelayStore(rdb)
	svc := NewService(repo, presence, zap.NewNop())
	svc.SetRelayStore(relay)

	h := NewHandler(svc, validator.New())
	h.SetRedisClient(rdb)
	h.SetRelayStore(relay)

	ticketSvc := NewTicketService(rdb, 30*time.Second, zap.NewNop())
	wsHub := ws.NewHub(zap.NewNop(), nil)
	wsHandler := NewWSHandler(wsHub, ticketSvc, func(string) (bool, error) { return false, nil }, repo, presence, zap.NewNop())
	wsHandler.SetRelayStore(relay)

	authMW := func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set("auth_user_id", uid)
		}
		if sid := c.GetHeader("X-Test-Session"); sid != "" {
			c.Set("current_session_id", sid)
		}
		c.Next()
	}

	r := gin.New()
	api := r.Group("/api/v1")
	RegisterRoutes(api, h, authMW, ticketSvc, wsHandler)

	return r, repo, presence, relay, rdb, mr
}

func doJSONReq(r *gin.Engine, method, path, userID, sessionID string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req.Header.Set("X-Test-User", userID)
	}
	if sessionID != "" {
		req.Header.Set("X-Test-Session", sessionID)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestDeviceLifecycle_RegisterListCommandPollAckRenameDisconnect(t *testing.T) {
	r, repo, presence, relay, _, mr := setupDeviceLifecycleEnv(t)

	userID := uuid.NewString()
	webSession := uuid.NewString()
	androidSession := uuid.NewString()
	tabletSession := uuid.NewString()

	// 1. Missing/invalid session ID on register returns 400 (never 500 SQLSTATE 22P02).
	badSessW := doJSONReq(r, http.MethodPost, "/api/v1/devices", userID, "", map[string]any{
		"deviceId":   "bad-sess",
		"deviceName": "Broken",
		"deviceType": "web",
	})
	assert.Equal(t, http.StatusBadRequest, badSessW.Code)

	// 2. Register Web, Android, and Tablet devices.
	webReg := doJSONReq(r, http.MethodPost, "/api/v1/devices", userID, webSession, map[string]any{
		"deviceId":   "web-1",
		"deviceName": "Chrome Desktop",
		"deviceType": "desktop",
	})
	require.Equal(t, http.StatusCreated, webReg.Code, webReg.Body.String())

	androidReg := doJSONReq(r, http.MethodPost, "/api/v1/devices", userID, androidSession, map[string]any{
		"deviceId":   "android-1",
		"deviceName": "Pixel 8",
		"deviceType": "phone",
	})
	require.Equal(t, http.StatusCreated, androidReg.Code, androidReg.Body.String())

	tabletReg := doJSONReq(r, http.MethodPost, "/api/v1/devices", userID, tabletSession, map[string]any{
		"deviceId":   "tablet-1",
		"deviceName": "Galaxy Tab",
		"deviceType": "tablet",
	})
	require.Equal(t, http.StatusCreated, tabletReg.Code, tabletReg.Body.String())
	var tabletEnv apiEnvelope[DeviceResponse]
	require.NoError(t, json.Unmarshal(tabletReg.Body.Bytes(), &tabletEnv))
	assert.Equal(t, "tablet", tabletEnv.Data.DeviceType, "tablet deviceType must not be coerced to web")

	// 3. Android posts playback state; GET /devices shows isCurrent, isOnline, isActive, and playback metadata.
	stateW := doJSONReq(r, http.MethodPost, "/api/v1/devices/state", userID, androidSession, map[string]any{
		"activeDeviceId": "android-1",
		"trackId":        "trk-42",
		"title":          "Tehran Night",
		"artist":         "Mohsen",
		"coverUrl":       "https://cdn.example/c.jpg",
		"isPlaying":      true,
		"positionMs":     45000,
		"durationMs":     180000,
	})
	require.Equal(t, http.StatusOK, stateW.Code)

	listW := doJSONReq(r, http.MethodGet, "/api/v1/devices", userID, webSession, nil)
	require.Equal(t, http.StatusOK, listW.Code)
	var listEnv apiEnvelope[DevicesListResponse]
	require.NoError(t, json.Unmarshal(listW.Body.Bytes(), &listEnv))
	require.Equal(t, 3, listEnv.Data.Total)

	byID := make(map[string]DeviceResponse)
	for _, d := range listEnv.Data.Devices {
		byID[d.DeviceID] = d
	}
	assert.True(t, byID["web-1"].IsCurrent)
	assert.True(t, byID["web-1"].Online)
	assert.True(t, byID["web-1"].IsOnline)
	assert.False(t, byID["web-1"].IsActive)

	assert.False(t, byID["android-1"].IsCurrent)
	assert.True(t, byID["android-1"].IsOnline)
	assert.True(t, byID["android-1"].IsActive)
	require.NotNil(t, byID["android-1"].Playback)
	assert.Equal(t, "trk-42", byID["android-1"].Playback.TrackID)
	assert.Equal(t, "Tehran Night", byID["android-1"].Playback.Title)
	assert.True(t, byID["android-1"].Playback.IsPlaying)

	// 4. Send command via RESTful POST /devices/:id/command (no WS needed).
	cmdW := doJSONReq(r, http.MethodPost, "/api/v1/devices/android-1/command", userID, webSession, map[string]any{
		"command":        "SEEK",
		"sourceDeviceId": "web-1",
		"payload":        map[string]any{"positionMs": 90000},
	})
	require.Equal(t, http.StatusAccepted, cmdW.Code, cmdW.Body.String())
	var cmdEnv apiEnvelope[RelayCommand]
	require.NoError(t, json.Unmarshal(cmdW.Body.Bytes(), &cmdEnv))
	assert.NotEmpty(t, cmdEnv.Data.ID)
	assert.Equal(t, "SEEK", cmdEnv.Data.Command)
	assert.Equal(t, "android-1", cmdEnv.Data.TargetDeviceID)

	// 5. Peek leaves the command in queue.
	peekW := doJSONReq(r, http.MethodGet, "/api/v1/devices/android-1/commands?peek=true", userID, androidSession, nil)
	require.Equal(t, http.StatusOK, peekW.Code)
	var peekEnv apiEnvelope[[]RelayCommand]
	require.NoError(t, json.Unmarshal(peekW.Body.Bytes(), &peekEnv))
	require.Len(t, peekEnv.Data, 1)
	assert.Equal(t, cmdEnv.Data.ID, peekEnv.Data[0].ID)

	// 6. Ack removes the command from queue and records ACK receipt.
	ackOK := true
	ackW := doJSONReq(r, http.MethodPost, "/api/v1/devices/android-1/commands/ack", userID, androidSession, map[string]any{
		"commandId":      cmdEnv.Data.ID,
		"ok":             ackOK,
		"activeDeviceId": "android-1",
	})
	require.Equal(t, http.StatusOK, ackW.Code)

	getAckW := doJSONReq(r, http.MethodGet, "/api/v1/devices/commands/ack?id="+cmdEnv.Data.ID, userID, webSession, nil)
	require.Equal(t, http.StatusOK, getAckW.Code)
	var ackEnv apiEnvelope[CommandAck]
	require.NoError(t, json.Unmarshal(getAckW.Body.Bytes(), &ackEnv))
	assert.True(t, ackEnv.Data.OK)
	assert.Equal(t, "android-1", ackEnv.Data.ActiveDeviceID)

	// Queue is now empty after ack.
	afterAckPoll := doJSONReq(r, http.MethodGet, "/api/v1/devices/commands?deviceId=android-1", userID, androidSession, nil)
	require.Equal(t, http.StatusOK, afterAckPoll.Code)
	var emptyEnv apiEnvelope[[]RelayCommand]
	require.NoError(t, json.Unmarshal(afterAckPoll.Body.Bytes(), &emptyEnv))
	assert.Empty(t, emptyEnv.Data)

	// 7. Transfer via REST POST /devices/transfer -> target polls via legacy GET /devices/commands?deviceId=...
	txW := doJSONReq(r, http.MethodPost, "/api/v1/devices/transfer", userID, webSession, map[string]any{
		"sourceDeviceId": "web-1",
		"targetDeviceId": "android-1",
		"snapshot": map[string]any{
			"trackId":    "trk-99",
			"title":      "Next Song",
			"isPlaying":  true,
			"positionMs": 12000,
		},
	})
	require.Equal(t, http.StatusAccepted, txW.Code)
	var txEnv apiEnvelope[RelayCommand]
	require.NoError(t, json.Unmarshal(txW.Body.Bytes(), &txEnv))
	assert.Equal(t, "TRANSFER", txEnv.Data.Command)
	assert.NotEmpty(t, txEnv.Data.TransferID)

	pollTxW := doJSONReq(r, http.MethodGet, "/api/v1/devices/commands?deviceId=android-1", userID, androidSession, nil)
	require.Equal(t, http.StatusOK, pollTxW.Code)
	var pollTxEnv apiEnvelope[[]RelayCommand]
	require.NoError(t, json.Unmarshal(pollTxW.Body.Bytes(), &pollTxEnv))
	require.Len(t, pollTxEnv.Data, 1)
	assert.Equal(t, "TRANSFER", pollTxEnv.Data[0].Command)
	assert.Equal(t, txEnv.Data.TransferID, pollTxEnv.Data[0].TransferID)
	assert.Equal(t, "trk-99", pollTxEnv.Data[0].Payload["trackId"])

	// 8. Rename device via PATCH /devices/:id.
	renameW := doJSONReq(r, http.MethodPatch, "/api/v1/devices/android-1", userID, webSession, map[string]any{
		"deviceName": "Ali's Pixel 8",
	})
	require.Equal(t, http.StatusOK, renameW.Code)
	var renameEnv apiEnvelope[DeviceResponse]
	require.NoError(t, json.Unmarshal(renameW.Body.Bytes(), &renameEnv))
	require.NotNil(t, renameEnv.Data.DeviceName)
	assert.Equal(t, "Ali's Pixel 8", *renameEnv.Data.DeviceName)

	// 9. Stale last_seen_at + expired Redis presence marks device offline even if DB online=true.
	mr.FastForward(DeviceOnlineWindow + 10*time.Second)
	repo.mu.Lock()
	staleTime := time.Now().Add(-DeviceOnlineWindow - 30*time.Second)
	d := repo.devices["tablet-1"]
	d.LastSeenAt = &staleTime
	d.Online = true // stuck true in DB as happens on serverless without WS close
	repo.devices["tablet-1"] = d
	repo.mu.Unlock()

	staleListW := doJSONReq(r, http.MethodGet, "/api/v1/devices", userID, webSession, nil)
	require.Equal(t, http.StatusOK, staleListW.Code)
	var staleListEnv apiEnvelope[DevicesListResponse]
	require.NoError(t, json.Unmarshal(staleListW.Body.Bytes(), &staleListEnv))
	for _, dev := range staleListEnv.Data.Devices {
		if dev.DeviceID == "tablet-1" {
			assert.False(t, dev.Online, "stale device must not be reported online")
			assert.False(t, dev.IsOnline, "stale device must not be reported isOnline")
		}
		if dev.DeviceID == "web-1" {
			assert.True(t, dev.IsOnline, "caller polling GET /devices stays online")
		}
	}

	// 10. Heartbeat brings tablet back online.
	hbW := doJSONReq(r, http.MethodPost, "/api/v1/devices/heartbeat", userID, tabletSession, map[string]any{
		"deviceId": "tablet-1",
	})
	require.Equal(t, http.StatusOK, hbW.Code)
	assert.True(t, presence.IsOnline(context.Background(), userID, "tablet-1"))

	// 11. Disconnect single device via DELETE /devices/:id clears presence, pending commands, and state.
	relay.PushCommand(context.Background(), userID, RelayCommand{
		Command:        "PAUSE",
		TargetDeviceID: "android-1",
	})
	delW := doJSONReq(r, http.MethodDelete, "/api/v1/devices/android-1", userID, webSession, nil)
	require.Equal(t, http.StatusOK, delW.Code)
	assert.False(t, presence.IsOnline(context.Background(), userID, "android-1"))
	assert.Empty(t, relay.PeekCommands(context.Background(), userID, "android-1"))
	assert.Nil(t, relay.GetDeviceState(context.Background(), userID, "android-1"))

	// 12. Revoke-all preserves caller's current device (via current_session_id even without current_device_id!).
	revokeAllW := doJSONReq(r, http.MethodPost, "/api/v1/devices/revoke-all", userID, webSession, nil)
	require.Equal(t, http.StatusOK, revokeAllW.Code)
	var revokeAllEnv apiEnvelope[RevokeAllDevicesResponse]
	require.NoError(t, json.Unmarshal(revokeAllW.Body.Bytes(), &revokeAllEnv))
	assert.Equal(t, 1, revokeAllEnv.Data.Revoked, "only tablet-1 should be revoked; web-1 must be preserved")

	finalListW := doJSONReq(r, http.MethodGet, "/api/v1/devices", userID, webSession, nil)
	require.Equal(t, http.StatusOK, finalListW.Code)
	var finalListEnv apiEnvelope[DevicesListResponse]
	require.NoError(t, json.Unmarshal(finalListW.Body.Bytes(), &finalListEnv))
	require.Len(t, finalListEnv.Data.Devices, 1)
	assert.Equal(t, "web-1", finalListEnv.Data.Devices[0].DeviceID)
	assert.True(t, finalListEnv.Data.Devices[0].IsOnline)
}

func TestRelayStore_CrossInstanceRedisDelivery(t *testing.T) {
	mr := miniredis.RunT(t)
	rdbA := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	rdbB := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() {
		_ = rdbA.Close()
		_ = rdbB.Close()
	})

	instanceA := NewRelayStore(rdbA)
	instanceB := NewRelayStore(rdbB)

	userID := uuid.NewString()
	queued := instanceA.PushCommand(context.Background(), userID, RelayCommand{
		Command:        "PLAY",
		TargetDeviceID: "android-x",
		SourceDeviceID: "web-x",
		Payload:        map[string]any{"trackId": "t-123"},
	})
	require.NotEmpty(t, queued.ID)

	// Instance B (separate serverless container) polls and executes the command.
	got := instanceB.PopCommands(context.Background(), userID, "android-x")
	require.Len(t, got, 1)
	assert.Equal(t, queued.ID, got[0].ID)
	assert.Equal(t, "t-123", got[0].Payload["trackId"])

	// Instance B ACKs; Instance A observes the ACK receipt.
	instanceB.AckCommand(context.Background(), userID, CommandAck{
		CommandID:      queued.ID,
		DeviceID:       "android-x",
		OK:             true,
		ActiveDeviceID: "android-x",
	})
	ack, ok := instanceA.GetAck(context.Background(), userID, queued.ID)
	require.True(t, ok)
	assert.True(t, ack.OK)
	assert.Equal(t, "android-x", ack.ActiveDeviceID)
}

func TestRelayStore_InMemoryExpiryAndNilRedisPresence(t *testing.T) {
	mem := newDeviceRelayStore()
	mem.commands["u1:d1"] = []RelayCommand{
		{ID: "stale", Command: "PLAY", TargetDeviceID: "d1", CreatedAt: time.Now().Add(-relayCmdTTL - time.Minute).UnixMilli()},
		{ID: "fresh", Command: "PAUSE", TargetDeviceID: "d1", CreatedAt: time.Now().UnixMilli()},
	}
	got := mem.popCommands("u1", "d1")
	require.Len(t, got, 1)
	assert.Equal(t, "fresh", got[0].ID)

	// Nil Redis client must not panic and should remain race-free.
	pm := NewPresenceManager(nil, zap.NewNop())
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = pm.Heartbeat(context.Background(), "u1", "d1", 30*time.Second)
			_ = pm.IsOnline(context.Background(), "u1", "d1")
			_ = pm.GetAllOnline(context.Background(), "u1")
		}()
	}
	wg.Wait()
	assert.True(t, pm.IsOnline(context.Background(), "u1", "d1"))
}

func TestWSHandler_DurableRelayFallbackWithoutTargetWS(t *testing.T) {
	env := newWSTestEnv(t)
	relay := NewRelayStore(env.rdb)
	env.wsHandler.SetRelayStore(relay)

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", env.wsHandler.HandleTicketWS)
	server := httptest.NewServer(mux)
	defer server.Close()

	ticket, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	client, err := newWsTestClient(t, "ws"+server.URL[4:]+"/ws?ticket="+ticket)
	require.NoError(t, err)
	defer client.close()

	// Drain welcome message.
	_ = client.setReadDeadline(time.Now().Add(time.Second))
	var welcome map[string]any
	require.NoError(t, client.readJSON(&welcome))

	// 1. WS playback.state persists to RelayStore.
	require.NoError(t, client.writeJSON(map[string]any{
		"type": "playback.state",
		"payload": map[string]any{
			"activeDeviceId": "web-ws",
			"trackId":        "trk-ws-1",
			"title":          "WS Song",
			"isPlaying":      true,
		},
	}))

	// 2. WS playback.command targeting a REST-only Android device persists durably instead of dropping.
	require.NoError(t, client.writeJSON(map[string]any{
		"type": "playback.command",
		"payload": map[string]any{
			"command":        "PAUSE",
			"commandId":      "cmd-ws-1",
			"sourceDeviceId": "web-ws",
			"targetDeviceId": "android-rest-only",
		},
	}))

	// 3. WS device.transfer targeting a presence-online REST-only device queues durably without failing with NO_ONLINE_TARGET_DEVICE.
	require.NoError(t, env.presence.Heartbeat(context.Background(), testUserA.String(), "android-rest-only", DeviceOnlineWindow))
	require.NoError(t, client.writeJSON(map[string]any{
		"type": "device.transfer",
		"payload": map[string]any{
			"sourceDeviceId": "web-ws",
			"targetDeviceId": "android-rest-only",
			"transferId":     "tx-ws-1",
			"snapshot": map[string]any{
				"trackId": "trk-ws-1",
			},
		},
	}))

	require.Eventually(t, func() bool {
		st := relay.GetState(context.Background(), testUserA.String())
		cmds := relay.PeekCommands(context.Background(), testUserA.String(), "android-rest-only")
		return st != nil && st["trackId"] == "trk-ws-1" && len(cmds) == 2
	}, 2*time.Second, 25*time.Millisecond)

	cmds := relay.PopCommands(context.Background(), testUserA.String(), "android-rest-only")
	require.Len(t, cmds, 2)
	assert.Equal(t, "PAUSE", cmds[0].Command)
	assert.Equal(t, "cmd-ws-1", cmds[0].ID)
	assert.Equal(t, "TRANSFER", cmds[1].Command)
	assert.Equal(t, "tx-ws-1", cmds[1].TransferID)
	assert.Equal(t, "trk-ws-1", cmds[1].Payload["trackId"])
}
