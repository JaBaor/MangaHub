// Package wshub owns authenticated room based WebSocket chat.
package wshub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"mangahub/internal/contracts"
)

const clientQueue = 32
const accountCheckInterval = 10 * time.Second

// ChatStore persists accepted chat messages and reads bounded room history.
type ChatStore interface {
	SaveChat(context.Context, int64, string, contracts.WSMessage) error
	ListChat(context.Context, string, int) ([]contracts.WSMessage, error)
}

type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	user     string
	userID   int64
	token    string
	send     chan contracts.WSMessage
	done     chan struct{}
	closeOne sync.Once
}

type registration struct {
	client *Client
	ack    chan struct{}
}
type broadcast struct {
	client    *Client
	room      string
	message   contracts.WSMessage
	errorText string
}

type Hub struct {
	verifier   contracts.TokenVerifier
	chatStore  ChatStore
	register   chan registration
	unregister chan *Client
	broadcast  chan broadcast
	done       chan struct{}
	upgrader   websocket.Upgrader
}

// SetChatStore installs persistent storage before Run starts.
func (h *Hub) SetChatStore(store ChatStore) { h.chatStore = store }

func NewHub(verifier contracts.TokenVerifier) *Hub {
	return &Hub{
		verifier:   verifier,
		register:   make(chan registration),
		unregister: make(chan *Client, 128),
		broadcast:  make(chan broadcast, 128),
		done:       make(chan struct{}),
		upgrader:   websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096},
	}
}

// Broadcast queues a server generated message for the members of room.
func (h *Hub) Broadcast(room string, msg contracts.WSMessage) bool {
	select {
	case h.broadcast <- broadcast{room: room, message: msg}:
		return true
	case <-h.done:
		return false
	}
}

// Run is the sole owner of the rooms and client registries. Start it in a goroutine.
func (h *Hub) Run(ctx context.Context) {
	rooms := make(map[string]map[*Client]struct{})
	clients := make(map[*Client]struct{})
	defer close(h.done)
	closeClient := func(c *Client) {
		c.closeOne.Do(func() { close(c.done); close(c.send); _ = c.conn.Close() })
	}
	remove := func(c *Client, announce bool) {
		if _, ok := clients[c]; !ok {
			return
		}
		delete(clients, c)
		for room, members := range rooms {
			if _, ok := members[c]; !ok {
				continue
			}
			delete(members, c)
			if announce {
				h.queueBroadcast(rooms, room, contracts.WSMessage{Type: contracts.TypeInfo, Room: room, User: c.user, Text: c.user + " left", TS: time.Now().Unix()})
			}
			if len(members) == 0 {
				delete(rooms, room)
			}
		}
		closeClient(c)
	}
	for {
		select {
		case <-ctx.Done():
			for c := range clients {
				remove(c, false)
			}
			return
		case reg := <-h.register:
			clients[reg.client] = struct{}{}
			close(reg.ack)
		case c := <-h.unregister:
			remove(c, true)
		case event := <-h.broadcast:
			if event.client != nil {
				if _, ok := clients[event.client]; ok {
					if event.errorText != "" {
						h.enqueue(event.client, contracts.WSMessage{Type: contracts.TypeError, Text: event.errorText})
					} else {
						h.handleMessage(rooms, event.client, event.message)
					}
				}
			} else {
				h.queueBroadcast(rooms, event.room, event.message)
			}
		}
	}
}

func (h *Hub) handleMessage(rooms map[string]map[*Client]struct{}, c *Client, m contracts.WSMessage) {
	if err := m.ValidateClient(); err != nil {
		h.enqueue(c, contracts.WSMessage{Type: contracts.TypeError, Text: err.Error()})
		return
	}
	switch m.Type {
	case contracts.TypeJoin:
		members := rooms[m.Room]
		if members == nil {
			members = make(map[*Client]struct{})
			rooms[m.Room] = members
		}
		if _, already := members[c]; already {
			return
		}
		members[c] = struct{}{}
		if h.chatStore != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			history, err := h.chatStore.ListChat(ctx, m.Room, 200)
			cancel()
			if err != nil {
				h.enqueue(c, contracts.WSMessage{Type: contracts.TypeError, Room: m.Room, Text: "could not load chat history"})
			} else if len(history) > 0 {
				h.enqueue(c, contracts.WSMessage{Type: contracts.TypeHistory, Room: m.Room, Messages: history})
			}
		}
		h.queueBroadcast(rooms, m.Room, contracts.WSMessage{Type: contracts.TypeInfo, Room: m.Room, User: c.user, Text: c.user + " joined", TS: time.Now().Unix()})
	case contracts.TypeLeave:
		members := rooms[m.Room]
		if _, joined := members[c]; !joined {
			return
		}
		delete(members, c)
		if len(members) == 0 {
			delete(rooms, m.Room)
		}
		h.queueBroadcast(rooms, m.Room, contracts.WSMessage{Type: contracts.TypeInfo, Room: m.Room, User: c.user, Text: c.user + " left", TS: time.Now().Unix()})
	case contracts.TypeChat:
		if _, joined := rooms[m.Room][c]; !joined {
			h.enqueue(c, contracts.WSMessage{Type: contracts.TypeError, Room: m.Room, Text: "join the room before chatting"})
			return
		}
		msg := contracts.WSMessage{Type: contracts.TypeChat, Room: m.Room, User: c.user, Text: m.Text, TS: time.Now().Unix()}
		if h.chatStore != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := h.chatStore.SaveChat(ctx, c.userID, c.user, msg)
			cancel()
			if err != nil {
				h.enqueue(c, contracts.WSMessage{Type: contracts.TypeError, Room: m.Room, Text: "message could not be saved; please retry"})
				return
			}
		}
		h.queueBroadcast(rooms, m.Room, msg)
	}
}

func (h *Hub) queueBroadcast(rooms map[string]map[*Client]struct{}, room string, msg contracts.WSMessage) {
	for c := range rooms[room] {
		h.enqueue(c, msg)
	}
}

func (h *Hub) enqueue(c *Client, msg contracts.WSMessage) {
	select {
	case c.send <- msg:
	default:
		select {
		case h.unregister <- c:
		default:
			go func() {
				select {
				case h.unregister <- c:
				case <-h.done:
				}
			}()
		}
	}
}

// ServeWS authenticates before upgrading, then starts the client's read and write pumps.
func (h *Hub) ServeWS(c *gin.Context) {
	if h.verifier == nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, contracts.NewError(contracts.CodeUnauthenticated, "authentication required"))
		return
	}
	token := ""
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		token = parts[1]
	}
	if token == "" {
		token = c.Query("token")
	}
	userID, err := h.verifier.VerifyToken(token)
	if err != nil || userID <= 0 {
		c.AbortWithStatusJSON(http.StatusUnauthorized, contracts.NewError(contracts.CodeUnauthenticated, "invalid or expired token"))
		return
	}
	username := ""
	if iv, ok := h.verifier.(contracts.TokenIdentityVerifier); ok {
		verifiedID, name, identityErr := iv.VerifyIdentityToken(token)
		if identityErr != nil || verifiedID != userID {
			c.AbortWithStatusJSON(http.StatusUnauthorized, contracts.NewError(contracts.CodeUnauthenticated, "invalid or expired token"))
			return
		}
		username = name
	}
	if username == "" {
		username = "user"
	}
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	client := &Client{hub: h, conn: conn, user: username, userID: userID, token: token, send: make(chan contracts.WSMessage, clientQueue), done: make(chan struct{})}
	ack := make(chan struct{})
	select {
	case h.register <- registration{client: client, ack: ack}:
	case <-h.done:
		_ = conn.Close()
		return
	case <-c.Request.Context().Done():
		_ = conn.Close()
		return
	}
	select {
	case <-ack:
	case <-h.done:
		_ = conn.Close()
		return
	}
	go client.writePump()
	go client.watchAccount()
	client.readPump()
}

func (c *Client) watchAccount() {
	ticker := time.NewTicker(accountCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-c.hub.done:
			return
		case <-ticker.C:
			userID, err := c.hub.verifier.VerifyToken(c.token)
			if err != nil || userID != c.userID {
				select {
				case c.hub.unregister <- c:
				case <-c.done:
				case <-c.hub.done:
				}
				return
			}
		}
	}
}

func (c *Client) readPump() {
	defer func() {
		select {
		case c.hub.unregister <- c:
		case <-c.hub.done:
		}
	}()
	c.conn.SetReadLimit(4096)
	_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error { return c.conn.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg contracts.WSMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			select {
			case c.hub.broadcast <- broadcast{client: c, errorText: "invalid JSON message"}:
			case <-c.done:
				return
			case <-c.hub.done:
				return
			}
			continue
		}
		select {
		case c.hub.broadcast <- broadcast{client: c, message: msg}:
		case <-c.hub.done:
			return
		}
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
		select {
		case c.hub.unregister <- c:
		case <-c.hub.done:
		}
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteJSON(msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
