package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"mangahub/internal/contracts"
)

type WSClient struct {
	url, token string
	onMessage  func(contracts.WSMessage)
	onState    func(bool)

	mu      sync.RWMutex
	conn    *websocket.Conn
	rooms   map[string]struct{}
	writeMu sync.Mutex
	cancel  context.CancelFunc
}

func NewWSClient(url, token string, onMessage func(contracts.WSMessage), onState func(connected bool)) *WSClient {
	return &WSClient{url: url, token: token, onMessage: onMessage, onState: onState, rooms: make(map[string]struct{})}
}

// Start dials, reads frames, and reconnects with exponential backoff until ctx ends.
func (c *WSClient) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	defer func() { cancel(); c.setConn(nil); c.state(false) }()
	delay := time.Second
	for ctx.Err() == nil {
		header := http.Header{"Authorization": []string{"Bearer " + c.token}}
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, c.url, header)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			c.setConn(conn)
			c.state(true)
			if err := c.joinStoredRooms(); err == nil {
				err = c.readPump(conn)
			}
			stop()
			_ = conn.Close()
		}
		c.setConn(nil)
		if ctx.Err() != nil {
			return
		}
		c.state(false)
		if !waitContext(ctx, delay) {
			return
		}
		if delay < 10*time.Second {
			delay *= 2
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
		}
	}
}

func (c *WSClient) readPump(conn *websocket.Conn) error {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var msg contracts.WSMessage
		if json.Unmarshal(data, &msg) == nil && c.onMessage != nil {
			c.onMessage(msg)
		}
	}
}

func (c *WSClient) joinStoredRooms() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.RLock()
	conn := c.conn
	rooms := make([]string, 0, len(c.rooms))
	for room := range c.rooms {
		rooms = append(rooms, room)
	}
	c.mu.RUnlock()
	if conn == nil {
		return errors.New("WebSocket is disconnected")
	}
	for _, room := range rooms {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteJSON(contracts.WSMessage{Type: contracts.TypeJoin, Room: room}); err != nil {
			return err
		}
	}
	return nil
}

func (c *WSClient) Join(room string) error {
	c.mu.Lock()
	c.rooms[room] = struct{}{}
	c.mu.Unlock()
	return c.write(contracts.WSMessage{Type: contracts.TypeJoin, Room: room})
}

func (c *WSClient) Leave(room string) error {
	c.mu.Lock()
	delete(c.rooms, room)
	c.mu.Unlock()
	return c.write(contracts.WSMessage{Type: contracts.TypeLeave, Room: room})
}

func (c *WSClient) Send(room, text string) error {
	if err := (contracts.WSMessage{Type: contracts.TypeChat, Room: room, Text: text}).ValidateClient(); err != nil {
		return err
	}
	return c.write(contracts.WSMessage{Type: contracts.TypeChat, Room: room, Text: text})
}

func (c *WSClient) write(msg contracts.WSMessage) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()
	if conn == nil {
		return errors.New("WebSocket is disconnected")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteJSON(msg)
}

func (c *WSClient) setConn(conn *websocket.Conn) {
	c.mu.Lock()
	old := c.conn
	c.conn = conn
	c.mu.Unlock()
	if old != nil && old != conn {
		_ = old.Close()
	}
}

func (c *WSClient) state(connected bool) {
	if c.onState != nil {
		c.onState(connected)
	}
}

func (c *WSClient) Stop() {
	c.mu.RLock()
	cancel, conn := c.cancel, c.conn
	c.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}
