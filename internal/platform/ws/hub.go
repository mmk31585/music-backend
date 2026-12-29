package ws

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// AuthorizeSub provides channel-level authorization — return true to allow subscription.
// If nil, all subscriptions are allowed.
type AuthorizeSub func(userID uuid.UUID, channel string) bool

type Message struct {
	Type      string      `json:"type"`
	Payload   interface{} `json:"payload"`
	Timestamp time.Time   `json:"timestamp"`
}

type Client struct {
	UserID uuid.UUID
	Conn   *websocket.Conn
	Hub    *Hub
	Send   chan []byte
}

type Subscription struct {
	Channel string
	Client  *Client
}

type Hub struct {
	mu                    sync.RWMutex
	clients               map[uuid.UUID]*Client
	Authorize             AuthorizeSub
	subscriptions         map[string]map[*Client]bool
	broadcast             chan BroadcastMessage
	register              chan *Client
	unregister            chan *Client
	logger                *zap.Logger
	upgrader              websocket.Upgrader
	redisClient           *redis.Client
	maxConnections        int
	maxConnectionsPerUser int
	cfg                   WSConfig
}

// WSConfig holds WebSocket connection configuration.
type WSConfig struct {
	HeartbeatInterval int // seconds between client heartbeats (default 15)
	HeartbeatTimeout  int // seconds without heartbeat before marking offline (default 45)
}

type BroadcastMessage struct {
	Channel string
	Data    []byte
	Exclude uuid.UUID
}

const redisBroadcastChannel = "ws:broadcast"

// NewHub creates a WebSocket hub.
// If allowedOrigins is empty, only same-origin requests are permitted (Origin header must be empty).
func NewHub(logger *zap.Logger, allowedOrigins []string) *Hub {
	originChecker := buildOriginChecker(allowedOrigins)

	return &Hub{
		clients:               make(map[uuid.UUID]*Client),
		subscriptions:         make(map[string]map[*Client]bool),
		broadcast:             make(chan BroadcastMessage, 256),
		register:              make(chan *Client),
		unregister:            make(chan *Client),
		logger:                logger,
		maxConnections:        10000,
		maxConnectionsPerUser: 10,
		cfg: WSConfig{
			HeartbeatInterval: 15,
			HeartbeatTimeout:  45,
		},
		upgrader: websocket.Upgrader{
			ReadBufferSize:    4096,
			WriteBufferSize:   4096,
			EnableCompression: true,
			CheckOrigin:       originChecker,
		},
	}
}

// SetRedisClient optionally attaches a Redis client for cross-instance broadcast bridging.
// When set, every BroadcastToChannel also publishes to Redis, and a background subscriber
// forwards remote messages into the local hub.
func (h *Hub) SetRedisClient(rc *redis.Client) {
	h.redisClient = rc
}

// StartRedisSubscriber subscribes to the Redis broadcast channel and forwards
// remote messages into the local hub. Should be called once per instance.
func (h *Hub) StartRedisSubscriber(ctx context.Context) {
	if h.redisClient == nil {
		return
	}
	pubsub := h.redisClient.Subscribe(ctx, redisBroadcastChannel)
	defer func() { _ = pubsub.Close() }()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-pubsub.Channel():
				if !ok {
					return
				}
				var bm BroadcastMessage
				if err := json.Unmarshal([]byte(msg.Payload), &bm); err != nil {
					h.logger.Warn("ws redis subscriber: invalid message", zap.Error(err))
					continue
				}
				select {
				case h.broadcast <- bm:
				default:
					h.logger.Warn("ws redis subscriber: local broadcast full, dropping remote message",
						zap.String("channel", bm.Channel),
					)
				}
			}
		}
	}()
}

// buildOriginChecker returns a CheckOrigin func that validates against the allowed origins list.
// It supports:
//   - Exact match against each allowed origin
//   - Same-origin requests (empty Origin header) are allowed when the list is non-empty
//   - If allowedOrigins is empty, only same-origin (no Origin header) is permitted
func buildOriginChecker(allowedOrigins []string) func(r *http.Request) bool {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		if o != "" {
			allowed[o] = struct{}{}
		}
	}

	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")

		// No Origin header = same-origin request (browser doesn't send it for same-origin)
		if origin == "" {
			return true
		}

		// Empty allowed list means only same-origin
		if len(allowed) == 0 {
			return false
		}

		_, ok := allowed[origin]
		return ok
	}
}

func (h *Hub) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			h.shutdown()
			return ctx.Err()

		case client := <-h.register:
			h.mu.Lock()
			h.clients[client.UserID] = client
			h.mu.Unlock()
			h.logger.Info("ws client connected", zap.String("user_id", client.UserID.String()))

		case client := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[client.UserID]; ok {
				delete(h.clients, client.UserID)
				close(client.Send)
			}
			for channel, subs := range h.subscriptions {
				delete(subs, client)
				if len(subs) == 0 {
					delete(h.subscriptions, channel)
				}
			}
			h.mu.Unlock()
			h.logger.Info("ws client disconnected", zap.String("user_id", client.UserID.String()))

		case msg := <-h.broadcast:
			subs := h.subscribersForChannel(msg.Channel)
			for _, client := range subs {
				if client.UserID == msg.Exclude {
					continue
				}
				select {
				case client.Send <- msg.Data:
				default:
					h.mu.Lock()
					delete(h.clients, client.UserID)
					delete(h.subscriptions[msg.Channel], client)
					close(client.Send)
					h.mu.Unlock()
					h.logger.Warn("ws broadcast: client send channel full, dropping client",
						zap.String("user_id", client.UserID.String()),
						zap.String("channel", msg.Channel),
					)
				}
			}
		}
	}
}

func (h *Hub) Subscribe(client *Client, channel string) bool {
	if h.Authorize != nil && !h.Authorize(client.UserID, channel) {
		h.logger.Warn("ws subscribe denied",
			zap.String("user_id", client.UserID.String()),
			zap.String("channel", channel))
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subscriptions[channel] == nil {
		h.subscriptions[channel] = make(map[*Client]bool)
	}
	h.subscriptions[channel][client] = true
	return true
}

func (h *Hub) Unsubscribe(client *Client, channel string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if subs, ok := h.subscriptions[channel]; ok {
		delete(subs, client)
		if len(subs) == 0 {
			delete(h.subscriptions, channel)
		}
	}
}

// subscribersForChannel returns a snapshot of subscribers for a channel.
// The lock is released before returning so callers can send without holding it.
func (h *Hub) subscribersForChannel(channel string) []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	subs, ok := h.subscriptions[channel]
	if !ok {
		return nil
	}
	clients := make([]*Client, 0, len(subs))
	for client := range subs {
		clients = append(clients, client)
	}
	return clients
}

func (h *Hub) BroadcastToChannel(channel string, message Message, excludeUserID uuid.UUID) {
	data, err := json.Marshal(message)
	if err != nil {
		h.logger.Error("ws broadcast: marshal failed",
			zap.String("channel", channel),
			zap.String("type", message.Type),
			zap.Error(err),
		)
		return
	}
	bm := BroadcastMessage{
		Channel: channel,
		Data:    data,
		Exclude: excludeUserID,
	}
	select {
	case h.broadcast <- bm:
	default:
		h.logger.Warn("ws broadcast: local channel full, dropping message",
			zap.String("channel", channel),
			zap.String("type", message.Type),
		)
	}

	// Publish to Redis for cross-instance delivery.
	if h.redisClient != nil {
		payload, err := json.Marshal(bm)
		if err != nil {
			h.logger.Error("ws broadcast: marshal redis payload failed",
				zap.String("channel", channel),
				zap.Error(err),
			)
			return
		}
		if err := h.redisClient.Publish(context.Background(), redisBroadcastChannel, string(payload)).Err(); err != nil {
			h.logger.Warn("ws broadcast: redis publish failed",
				zap.String("channel", channel),
				zap.Error(err),
			)
		}
	}
}

func (h *Hub) SendToUser(userID uuid.UUID, message Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	client, ok := h.clients[userID]
	if !ok {
		return
	}
	data, err := json.Marshal(message)
	if err != nil {
		h.logger.Error("ws send to user: marshal failed",
			zap.String("user_id", userID.String()),
			zap.String("type", message.Type),
			zap.Error(err),
		)
		return
	}
	select {
	case client.Send <- data:
	default:
		h.logger.Warn("ws send to user: send channel full, dropping message",
			zap.String("user_id", userID.String()),
			zap.String("type", message.Type),
		)
	}
}

func (h *Hub) OnlineUsers() []uuid.UUID {
	h.mu.RLock()
	defer h.mu.RUnlock()
	users := make([]uuid.UUID, 0, len(h.clients))
	for id := range h.clients {
		users = append(users, id)
	}
	return users
}

func (h *Hub) IsOnline(userID uuid.UUID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.clients[userID]
	return ok
}

func (h *Hub) shutdown() {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, client := range h.clients {
		close(client.Send)
	}
	h.logger.Info("ws hub shut down, all clients notified")
}

// RegisterClient adds a client to the hub via the register channel.
func (h *Hub) RegisterClient(c *Client) {
	h.register <- c
}

// UnregisterClient removes a client from the hub via the unregister channel.
func (h *Hub) UnregisterClient(c *Client) {
	h.unregister <- c
}

// Upgrader returns the hub's websocket upgrader.
func (h *Hub) Upgrader() *websocket.Upgrader {
	return &h.upgrader
}

// Config returns the hub's WebSocket configuration.
func (h *Hub) Config() WSConfig {
	return h.cfg
}

// CloseClientForUser closes any existing WebSocket connection for the given user.
func (h *Hub) CloseClientForUser(userID uuid.UUID) {
	h.mu.RLock()
	oldClient, ok := h.clients[userID]
	h.mu.RUnlock()
	if ok {
		close(oldClient.Send)
		_ = oldClient.Conn.Close()
	}
}

func (h *Hub) HandleWebSocket(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	// Global connection limit
	h.mu.RLock()
	totalClients := len(h.clients)
	userConns := 0
	for _, c := range h.clients {
		if c.UserID == userID {
			userConns++
		}
	}
	h.mu.RUnlock()

	if totalClients >= h.maxConnections {
		h.logger.Warn("ws connection rejected: global limit reached",
			zap.Int("max_connections", h.maxConnections),
		)
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	if userConns >= h.maxConnectionsPerUser {
		h.logger.Warn("ws connection rejected: per-user limit reached",
			zap.String("user_id", userID.String()),
			zap.Int("max_per_user", h.maxConnectionsPerUser),
		)
		http.Error(w, "too many connections for user", http.StatusServiceUnavailable)
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Error("ws upgrade failed", zap.Error(err))
		return
	}

	// If a previous connection exists for this user, close it.
	h.mu.Lock()
	if oldClient, ok := h.clients[userID]; ok {
		delete(h.clients, userID)
		for channel, subs := range h.subscriptions {
			delete(subs, oldClient)
			if len(subs) == 0 {
				delete(h.subscriptions, channel)
			}
		}
		close(oldClient.Send)
		h.mu.Unlock()
		_ = oldClient.Conn.Close()
		h.logger.Info("ws replaced previous connection",
			zap.String("user_id", userID.String()),
		)
	} else {
		h.mu.Unlock()
	}

	client := &Client{
		UserID: userID,
		Conn:   conn,
		Hub:    h,
		Send:   make(chan []byte, 256),
	}

	h.register <- client

	go client.writePump()
	go client.readPump()
}

func (c *Client) readPump() {
	defer func() {
		c.Hub.unregister <- c
		_ = c.Conn.Close()
	}()

	c.Conn.SetReadLimit(4096)
	_ = c.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.Conn.SetPongHandler(func(string) error {
		_ = c.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, message, err := c.Conn.ReadMessage()
		if err != nil {
			break
		}

		var msg Message
		if err := json.Unmarshal(message, &msg); err != nil {
			c.Hub.logger.Warn("ws read: invalid message",
				zap.String("user_id", c.UserID.String()),
				zap.Error(err),
			)
			continue
		}

		switch msg.Type {
		case "subscribe":
			if channel, ok := msg.Payload.(string); ok {
				if !c.Hub.Subscribe(c, channel) {
					c.Send <- []byte(`{"type":"error","payload":"subscription denied"}`)
				}
			} else {
				c.Send <- []byte(`{"type":"error","payload":"invalid channel"}`)
			}
		case "unsubscribe":
			if channel, ok := msg.Payload.(string); ok {
				c.Hub.Unsubscribe(c, channel)
			}
		case "ping":
			c.Send <- []byte(`{"type":"pong"}`)
		}
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		_ = c.Conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "shutdown"))
		_ = c.Conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.Send:
			if !ok {
				_ = c.Conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "hub shutting down"))
				return
			}
			_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.Conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
