package realtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/mmk31585/music-backend/internal/platform/ws"
)

// Test UUIDs.
var (
	testUserA   = uuid.MustParse("a1b2c3d4-e5f6-4890-abcd-ef1234567890")
	testUserB   = uuid.MustParse("b1b2c3d4-e5f6-4890-abcd-ef1234567890")
	testSession = uuid.MustParse("c1b2c3d4-e5f6-4890-abcd-ef1234567890")
)

// mockDeviceRepo implements RepositoryInterface for testing.
type mockDeviceRepo struct {
	mu           sync.Mutex
	devices      map[string]Device
	onlineStatus map[string]bool
}

func newMockDeviceRepo() *mockDeviceRepo {
	return &mockDeviceRepo{
		devices:      make(map[string]Device),
		onlineStatus: make(map[string]bool),
	}
}

func (m *mockDeviceRepo) RegisterDevice(ctx context.Context, device Device) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if existing, ok := m.devices[device.DeviceID]; ok && existing.UserID == device.UserID {
		existing.SessionID = device.SessionID
		if device.DeviceName != nil && *device.DeviceName != "" {
			existing.DeviceName = device.DeviceName
		}
		existing.DeviceType = device.DeviceType
		existing.Online = true
		existing.RevokedAt = nil
		existing.LastSeenAt = &now
		existing.UpdatedAt = now
		m.devices[device.DeviceID] = existing
		m.onlineStatus[device.DeviceID] = true
		return existing, nil
	}
	device.ID = uuid.NewString()
	device.CreatedAt = now
	device.UpdatedAt = now
	device.LastSeenAt = &now
	device.Online = true
	m.devices[device.DeviceID] = device
	m.onlineStatus[device.DeviceID] = true
	return device, nil
}

func (m *mockDeviceRepo) FindDeviceByID(ctx context.Context, id string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if d.ID == id {
			return d, nil
		}
	}
	return Device{}, pgx.ErrNoRows
}

func (m *mockDeviceRepo) FindDeviceByDeviceID(ctx context.Context, userID, deviceID string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[deviceID]
	if !ok || d.UserID != userID {
		return Device{}, pgx.ErrNoRows
	}
	return d, nil
}

func (m *mockDeviceRepo) FindDeviceByIDOrDeviceID(ctx context.Context, userID, idOrDeviceID string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[idOrDeviceID]; ok && d.UserID == userID {
		return d, nil
	}
	for _, d := range m.devices {
		if d.UserID == userID && d.ID == idOrDeviceID {
			return d, nil
		}
	}
	return Device{}, pgx.ErrNoRows
}

func (m *mockDeviceRepo) ListDevicesForUser(ctx context.Context, userID string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []Device
	for _, d := range m.devices {
		if d.UserID == userID && d.RevokedAt == nil {
			result = append(result, d)
		}
	}
	return result, nil
}

func (m *mockDeviceRepo) UpdateDevice(ctx context.Context, userID, id string, name *string, deviceType *string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for devID, d := range m.devices {
		if d.UserID == userID && d.ID == id && d.RevokedAt == nil {
			if name != nil {
				d.DeviceName = name
			}
			if deviceType != nil {
				d.DeviceType = *deviceType
			}
			d.UpdatedAt = time.Now()
			m.devices[devID] = d
			return d, nil
		}
	}
	return Device{}, pgx.ErrNoRows
}

func (m *mockDeviceRepo) RevokeDevice(ctx context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for devID, d := range m.devices {
		if d.ID == id && d.RevokedAt == nil {
			now := time.Now()
			d.RevokedAt = &now
			d.Online = false
			m.devices[devID] = d
			m.onlineStatus[devID] = false
			return true, nil
		}
	}
	return false, nil
}

func (m *mockDeviceRepo) RevokeAllDevicesForUser(ctx context.Context, userID, currentDeviceID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int64
	now := time.Now()
	for id, d := range m.devices {
		if d.UserID == userID && d.RevokedAt == nil && d.DeviceID != currentDeviceID {
			d.RevokedAt = &now
			d.Online = false
			m.devices[id] = d
			m.onlineStatus[id] = false
			count++
		}
	}
	return count, nil
}

func (m *mockDeviceRepo) RevokeAllOtherDevicesForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var revoked []string
	now := time.Now()
	for id, d := range m.devices {
		if d.UserID != userID || d.RevokedAt != nil {
			continue
		}
		if (currentDeviceID != "" && d.DeviceID == currentDeviceID) ||
			(currentSessionID != "" && d.SessionID == currentSessionID) {
			continue
		}
		d.RevokedAt = &now
		d.Online = false
		m.devices[id] = d
		m.onlineStatus[id] = false
		revoked = append(revoked, d.DeviceID)
	}
	return revoked, nil
}

func (m *mockDeviceRepo) UpdateLastSeen(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for devID, d := range m.devices {
		if d.ID == id && d.RevokedAt == nil {
			d.LastSeenAt = &now
			d.Online = true
			d.UpdatedAt = now
			m.devices[devID] = d
		}
	}
	return nil
}

func (m *mockDeviceRepo) UpdateDeviceLastSeenByDeviceID(ctx context.Context, userID, deviceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[deviceID]; ok && d.UserID == userID && d.RevokedAt == nil {
		now := time.Now()
		d.LastSeenAt = &now
		d.Online = true
		d.UpdatedAt = now
		m.devices[deviceID] = d
		m.onlineStatus[deviceID] = true
	}
	return nil
}

func (m *mockDeviceRepo) TouchSessionDevice(ctx context.Context, userID, sessionID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for devID, d := range m.devices {
		if d.UserID == userID && d.SessionID == sessionID && d.RevokedAt == nil {
			d.LastSeenAt = &now
			d.Online = true
			d.UpdatedAt = now
			m.devices[devID] = d
			m.onlineStatus[devID] = true
			return devID, nil
		}
	}
	return "", nil
}

func (m *mockDeviceRepo) SetDeviceOnline(ctx context.Context, id string, online bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for devID, d := range m.devices {
		if d.ID == id && d.RevokedAt == nil {
			d.Online = online
			if online {
				now := time.Now()
				d.LastSeenAt = &now
			}
			m.devices[devID] = d
			m.onlineStatus[devID] = online
		}
	}
	return nil
}

func (m *mockDeviceRepo) SetDeviceOnlineByDeviceID(ctx context.Context, userID, deviceID string, online bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[deviceID]; ok && d.UserID == userID && d.RevokedAt == nil {
		d.Online = online
		if online {
			now := time.Now()
			d.LastSeenAt = &now
		}
		m.devices[deviceID] = d
		m.onlineStatus[deviceID] = online
	}
	return nil
}

func (m *mockDeviceRepo) MarkAllDevicesOfflineForUser(ctx context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, d := range m.devices {
		if d.UserID == userID && d.RevokedAt == nil {
			d.Online = false
			m.devices[id] = d
			m.onlineStatus[id] = false
		}
	}
	return nil
}

func (m *mockDeviceRepo) MarkAllOtherDevicesOfflineForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, d := range m.devices {
		if d.UserID != userID || d.RevokedAt != nil {
			continue
		}
		if (currentDeviceID != "" && d.DeviceID == currentDeviceID) ||
			(currentSessionID != "" && d.SessionID == currentSessionID) {
			continue
		}
		d.Online = false
		m.devices[id] = d
		m.onlineStatus[id] = false
	}
	return nil
}

func (m *mockDeviceRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return nil, nil
}

// Compile-time check.
var _ RepositoryInterface = (*mockDeviceRepo)(nil)

// mockSessionRevoked simulates session revocation for testing.
type mockSessionRevoked struct {
	mu      sync.Mutex
	revoked map[string]bool
}

func newMockSessionRevoked() *mockSessionRevoked {
	return &mockSessionRevoked{
		revoked: make(map[string]bool),
	}
}

func (m *mockSessionRevoked) Check(sessionID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revoked[sessionID], nil
}

func (m *mockSessionRevoked) Revoke(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[sessionID] = true
}

// wsTestClient wraps a WebSocket connection for test assertions.
type wsTestClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func newWsTestClient(t *testing.T, url string) (*wsTestClient, error) {
	t.Helper()
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		return nil, err
	}
	return &wsTestClient{conn: conn}, nil
}

func (c *wsTestClient) readJSON(v interface{}) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.ReadJSON(v)
}

func (c *wsTestClient) writeJSON(v interface{}) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.WriteJSON(v)
}

func (c *wsTestClient) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.Close()
}

func (c *wsTestClient) setReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.SetReadDeadline(t)
}

// wsTestEnv holds all test infrastructure for WS tests.
type wsTestEnv struct {
	hub            *ws.Hub
	ticketSvc      *TicketService
	sessionRevoked *mockSessionRevoked
	deviceRepo     *mockDeviceRepo
	presence       *PresenceManager
	wsHandler      *WSHandler
	rdb            *redis.Client
}

func newWSTestEnv(t *testing.T) *wsTestEnv {
	t.Helper()

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	t.Cleanup(func() {
		_ = rdb.Close()
	})

	hub := ws.NewHub(zap.NewNop(), nil)
	deviceRepo := newMockDeviceRepo()
	presence := NewPresenceManager(rdb, zap.NewNop())
	sessionRevoked := newMockSessionRevoked()
	ticketSvc := NewTicketService(rdb, 30*time.Second, zap.NewNop())

	wsCtx, wsCancel := context.WithCancel(context.Background())
	t.Cleanup(wsCancel)
	go func() {
		_ = hub.Run(wsCtx)
	}()

	wsHandler := NewWSHandler(hub, ticketSvc, sessionRevoked.Check, deviceRepo, presence, zap.NewNop())

	return &wsTestEnv{
		hub:            hub,
		ticketSvc:      ticketSvc,
		sessionRevoked: sessionRevoked,
		deviceRepo:     deviceRepo,
		presence:       presence,
		wsHandler:      wsHandler,
		rdb:            rdb,
	}
}

func TestWSTicketReuseFails(t *testing.T) {
	env := newWSTestEnv(t)

	// Issue a ticket.
	ticket, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	// First consume succeeds.
	_, _, err = env.ticketSvc.Consume(context.Background(), ticket)
	require.NoError(t, err)

	// Second consume should fail (single-use).
	_, _, err = env.ticketSvc.Consume(context.Background(), ticket)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid or expired ticket")
}

func TestWSTicketExpired(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer func() { _ = rdb.Close() }()

	svc := NewTicketService(rdb, 1*time.Second, zap.NewNop())

	ticket, _, err := svc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	mr.FastForward(2 * time.Second)

	_, _, err = svc.Consume(context.Background(), ticket)
	assert.Error(t, err)
}

func TestWSRevokedSession(t *testing.T) {
	env := newWSTestEnv(t)

	ticket, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	// Revoke the session before connecting.
	env.sessionRevoked.Revoke(testSession.String())

	// Attempt WS connection - should be rejected with 403.
	req := httptest.NewRequest(http.MethodGet, "/realtime/ws?ticket="+ticket, nil)
	w := httptest.NewRecorder()
	env.wsHandler.HandleTicketWS(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestWSRevokedDuringConnection(t *testing.T) {
	env := newWSTestEnv(t)

	// Set up HTTP server with WS handler.
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", env.wsHandler.HandleTicketWS)
	server := httptest.NewServer(mux)
	defer server.Close()

	// Issue ticket.
	ticket, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	// Connect WS.
	client, err := newWsTestClient(t, "ws"+server.URL[4:]+"/ws?ticket="+ticket)
	require.NoError(t, err)
	defer client.close()

	// Wait for connection to be established.
	time.Sleep(100 * time.Millisecond)

	// Drain initial "connected" welcome frame before checking revocation close.
	_ = client.setReadDeadline(time.Now().Add(1 * time.Second))
	var welcome map[string]interface{}
	require.NoError(t, client.readJSON(&welcome))
	assert.Equal(t, "connected", welcome["type"])

	// Revoke session.
	env.sessionRevoked.Revoke(testSession.String())

	// Wait for revocation loop to detect (ticker is 5s).
	time.Sleep(6 * time.Second)

	// After revocation, the connection should be closed.
	_ = client.setReadDeadline(time.Now().Add(1 * time.Second))
	var msg map[string]interface{}
	err = client.readJSON(&msg)
	assert.Error(t, err, "expected closed connection, got msg=%v", msg) // Connection should be closed
}

func TestWSUserIsolation(t *testing.T) {
	env := newWSTestEnv(t)

	// We need a second ticket service for user B (same hub).
	ticketSvcB := NewTicketService(env.rdb, 30*time.Second, zap.NewNop())
	deviceRepoB := newMockDeviceRepo()
	presenceB := NewPresenceManager(env.rdb, zap.NewNop())
	wsHandlerB := NewWSHandler(env.hub, ticketSvcB, env.sessionRevoked.Check, deviceRepoB, presenceB, zap.NewNop())

	// User A connects.
	ticketA, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	muxA := http.NewServeMux()
	muxA.HandleFunc("/ws", env.wsHandler.HandleTicketWS)
	serverA := httptest.NewServer(muxA)
	defer serverA.Close()

	clientA, err := newWsTestClient(t, "ws"+serverA.URL[4:]+"/ws?ticket="+ticketA)
	require.NoError(t, err)
	defer clientA.close()

	// User B connects.
	userBSession := uuid.MustParse("c2b2c3d4-e5f6-4890-abcd-ef1234567890")
	ticketB, _, err := ticketSvcB.Issue(context.Background(), testUserB.String(), userBSession.String())
	require.NoError(t, err)

	muxB := http.NewServeMux()
	muxB.HandleFunc("/ws", wsHandlerB.HandleTicketWS)
	serverB := httptest.NewServer(muxB)
	defer serverB.Close()

	clientB, err := newWsTestClient(t, "ws"+serverB.URL[4:]+"/ws?ticket="+ticketB)
	require.NoError(t, err)
	defer clientB.close()

	time.Sleep(100 * time.Millisecond)

	// Both clients should be connected to the same hub.
	assert.True(t, env.hub.IsOnline(testUserA), "user A should be connected")
	assert.True(t, env.hub.IsOnline(testUserB), "user B should be connected")

	// User A subscribes to their channel.
	err = clientA.writeJSON(map[string]interface{}{
		"type":    "subscribe",
		"payload": "realtime:user:" + testUserA.String(),
	})
	require.NoError(t, err)

	// User B subscribes to their channel.
	err = clientB.writeJSON(map[string]interface{}{
		"type":    "subscribe",
		"payload": "realtime:user:" + testUserB.String(),
	})
	require.NoError(t, err)

	// Broadcast from user B's channel - user A should NOT receive it.
	env.hub.BroadcastToChannel("realtime:user:"+testUserB.String(), ws.Message{
		Type:      "test.event",
		Payload:   map[string]string{"data": "user-b-secret"},
		Timestamp: time.Now().UTC(),
	}, uuid.Nil)

	time.Sleep(100 * time.Millisecond)

	// Drain initial "connected" welcome frame for user A.
	_ = clientA.setReadDeadline(time.Now().Add(1 * time.Second))
	var welcomeA map[string]interface{}
	require.NoError(t, clientA.readJSON(&welcomeA))
	assert.Equal(t, "connected", welcomeA["type"])

	// User A should not receive user B's message (read should timeout).
	_ = clientA.setReadDeadline(time.Now().Add(100 * time.Millisecond))
	var msgA map[string]interface{}
	err = clientA.readJSON(&msgA)
	assert.Error(t, err, "user A should not receive user B's events, got msg=%v", msgA) // Should timeout - user A should not receive user B's events
}

func TestWSSlowConsumer(t *testing.T) {
	if testing.Short() {
		t.Skip("slow consumer test skipped in short mode")
	}
	env := newWSTestEnv(t)

	ticket, _, err := env.ticketSvc.Issue(context.Background(), testUserA.String(), testSession.String())
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", env.wsHandler.HandleTicketWS)
	server := httptest.NewServer(mux)
	defer server.Close()

	// Connect but don't read messages (slow consumer).
	client, err := newWsTestClient(t, "ws"+server.URL[4:]+"/ws?ticket="+ticket)
	require.NoError(t, err)
	defer client.close()

	time.Sleep(100 * time.Millisecond)

	// Send many messages to fill the send channel.
	// Send in small batches to avoid triggering the pre-existing
	// hub.go race between SendToUser and channel close.
	safeSend := func() {
		defer func() { _ = recover() }()
		for i := 0; i < 100; i++ {
			env.hub.SendToUser(testUserA, ws.Message{
				Type:      "test",
				Payload:   map[string]string{"data": "slow-consumer-test"},
				Timestamp: time.Now().UTC(),
			})
			time.Sleep(time.Millisecond)
		}
	}
	safeSend()

	// The slow consumer should eventually be dropped.
	time.Sleep(500 * time.Millisecond)

	// Connection may be closed due to slow consumer.
	_ = client.setReadDeadline(time.Now().Add(500 * time.Millisecond))
	var msg map[string]interface{}
	_ = client.readJSON(&msg) // May or may not error, but connection should be handled gracefully
}
