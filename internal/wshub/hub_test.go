package wshub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"mangahub/internal/contracts"
)

type testVerifier struct{}

type memoryChatStore struct {
	mu       sync.Mutex
	messages []contracts.WSMessage
}

func (s *memoryChatStore) SaveChat(_ context.Context, _ int64, _ string, m contracts.WSMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, m)
	return nil
}
func (s *memoryChatStore) ListChat(_ context.Context, room string, limit int) ([]contracts.WSMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result []contracts.WSMessage
	for _, m := range s.messages {
		if m.Room == room {
			result = append(result, m)
		}
	}
	if len(result) > limit {
		result = result[len(result)-limit:]
	}
	return append([]contracts.WSMessage(nil), result...), nil
}

func (testVerifier) VerifyToken(token string) (int64, error) {
	switch token {
	case "alice-token":
		return 1, nil
	case "bob-token":
		return 2, nil
	case "charlie-token":
		return 3, nil
	}
	return 0, errors.New("invalid token")
}
func (v testVerifier) VerifyIdentityToken(token string) (int64, string, error) {
	id, err := v.VerifyToken(token)
	return id, map[int64]string{1: "alice", 2: "bob", 3: "charlie"}[id], err
}

func testServer(t *testing.T, stores ...ChatStore) (*Hub, *httptest.Server) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	h := NewHub(testVerifier{})
	if len(stores) > 0 {
		h.SetChatStore(stores[0])
	}
	go h.Run(ctx)
	r := gin.New()
	r.GET("/ws", h.ServeWS)
	srv := httptest.NewServer(r)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		select {
		case <-h.done:
		case <-time.After(time.Second):
			t.Error("hub did not stop")
		}
	})
	return h, srv
}

func dialChat(t *testing.T, url, token string) *websocket.Conn {
	t.Helper()
	url = "ws" + strings.TrimPrefix(url, "http") + "/ws"
	conn, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": []string{"Bearer " + token}})
	if err != nil {
		if resp != nil {
			t.Fatalf("websocket dial status %d: %v", resp.StatusCode, err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func sendChat(t *testing.T, c *websocket.Conn, msg contracts.WSMessage) {
	t.Helper()
	if err := c.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
}

func readChat(t *testing.T, c *websocket.Conn) contracts.WSMessage {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	var msg contracts.WSMessage
	if err := c.ReadJSON(&msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

func readChatUntil(t *testing.T, c *websocket.Conn, pred func(contracts.WSMessage) bool) contracts.WSMessage {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_ = c.SetReadDeadline(deadline)
		var msg contracts.WSMessage
		if err := c.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		if pred(msg) {
			return msg
		}
	}
	t.Fatal("message not received")
	return contracts.WSMessage{}
}

func TestRoomIsolationIdentityValidationAndDisconnect(t *testing.T) {
	_, srv := testServer(t)
	alice := dialChat(t, srv.URL, "alice-token")
	bob := dialChat(t, srv.URL, "bob-token")
	charlie := dialChat(t, srv.URL, "charlie-token")
	sendChat(t, alice, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Text == "alice joined" })
	sendChat(t, bob, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Text == "bob joined" })
	readChatUntil(t, bob, func(m contracts.WSMessage) bool { return m.Text == "bob joined" })
	sendChat(t, charlie, contracts.WSMessage{Type: contracts.TypeJoin, Room: "other"})
	readChatUntil(t, charlie, func(m contracts.WSMessage) bool { return m.Text == "charlie joined" })
	if err := alice.WriteMessage(websocket.TextMessage, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if got := readChat(t, alice); got.Type != contracts.TypeError {
		t.Fatalf("malformed JSON was not answered with an error: %+v", got)
	}

	sendChat(t, alice, contracts.WSMessage{Type: contracts.TypeChat, Room: "general", User: "mallory", Text: "hello"})
	msg := readChatUntil(t, bob, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat })
	if msg.User != "alice" || msg.Text != "hello" {
		t.Fatalf("spoofed or malformed message: %+v", msg)
	}
	if own := readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat }); own.User != "alice" {
		t.Fatalf("bad sender echo: %+v", own)
	}
	sendChat(t, charlie, contracts.WSMessage{Type: contracts.TypeChat, Room: "general", Text: "not joined"})
	if got := readChat(t, charlie); got.Type != contracts.TypeError {
		t.Fatalf("expected room error: %+v", got)
	}
	_ = charlie.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if err := charlie.ReadJSON(new(contracts.WSMessage)); err == nil {
		t.Fatal("other room received general message")
	}
	sendChat(t, bob, contracts.WSMessage{Type: contracts.TypeChat, Room: "general", Text: "reply"})
	if got := readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat }); got.User != "bob" {
		t.Fatalf("bad reply: %+v", got)
	}
	if got := readChatUntil(t, bob, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat }); got.Text != "reply" {
		t.Fatalf("bad self delivery: %+v", got)
	}

	_ = alice.Close()
	sendChat(t, bob, contracts.WSMessage{Type: contracts.TypeChat, Room: "general", Text: "still alive"})
	if got := readChatUntil(t, bob, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat }); got.Text != "still alive" {
		t.Fatalf("hub failed after disconnect: %+v", got)
	}
}

func TestBadTokenReturnsJSON401BeforeUpgrade(t *testing.T) {
	_, srv := testServer(t)
	resp, err := http.Get(srv.URL + "/ws?token=bad")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var body contracts.ErrorResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != contracts.CodeUnauthenticated {
		t.Fatalf("body=%+v", body)
	}
}

func TestPersistedRoomHistoryIsLoadedOnlyForJoinedRoom(t *testing.T) {
	store := &memoryChatStore{}
	_, srv := testServer(t, store)
	alice := dialChat(t, srv.URL, "alice-token")
	sendChat(t, alice, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeInfo })
	sendChat(t, alice, contracts.WSMessage{Type: contracts.TypeChat, Room: "general", Text: "saved message"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat && m.Text == "saved message" })

	bob := dialChat(t, srv.URL, "bob-token")
	sendChat(t, bob, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	history := readChat(t, bob)
	if history.Type != contracts.TypeHistory || len(history.Messages) != 1 || history.Messages[0].User != "alice" || history.Messages[0].Text != "saved message" {
		t.Fatalf("unexpected persisted history: %+v", history)
	}

	charlie := dialChat(t, srv.URL, "charlie-token")
	sendChat(t, charlie, contracts.WSMessage{Type: contracts.TypeJoin, Room: "other"})
	for {
		message := readChat(t, charlie)
		if message.Type == contracts.TypeHistory {
			t.Fatalf("history crossed rooms: %+v", message)
		}
		if message.Type == contracts.TypeInfo {
			break
		}
	}
}

func TestConcurrentTwoClientRoomBroadcast(t *testing.T) {
	_, srv := testServer(t)
	alice := dialChat(t, srv.URL, "alice-token")
	bob := dialChat(t, srv.URL, "bob-token")
	sendChat(t, alice, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeInfo && m.Text == "alice joined" })
	sendChat(t, bob, contracts.WSMessage{Type: contracts.TypeJoin, Room: "general"})
	readChatUntil(t, alice, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeInfo && m.Text == "bob joined" })
	readChatUntil(t, bob, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeInfo && m.Text == "bob joined" })
	start := make(chan struct{})
	errs := make(chan error, 2)
	for i, c := range []*websocket.Conn{alice, bob} {
		go func(i int, c *websocket.Conn) {
			<-start
			errs <- c.WriteJSON(contracts.WSMessage{Type: contracts.TypeChat, Room: "general", Text: []string{"from alice", "from bob"}[i]})
		}(i, c)
	}
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent client write: %v", err)
		}
	}
	for name, c := range map[string]*websocket.Conn{"alice": alice, "bob": bob} {
		seen := map[string]bool{}
		for len(seen) < 2 {
			m := readChatUntil(t, c, func(m contracts.WSMessage) bool { return m.Type == contracts.TypeChat })
			seen[m.Text] = true
		}
		if !seen["from alice"] || !seen["from bob"] {
			t.Fatalf("%s missed concurrent room broadcast: %v", name, seen)
		}
	}
}
