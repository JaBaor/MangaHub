package udp

import (
	"context"
	"encoding/json"
	"errors"
	"mangahub/internal/contracts"
	"net"
	"sync"
	"testing"
	"time"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	s, err := Listen("127.0.0.1:0", func(token string) (int64, error) {
		switch token {
		case "alice":
			return 1, nil
		case "bob":
			return 2, nil
		default:
			return 0, errors.New("invalid token")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func peer(t *testing.T, s *Server) *net.UDPConn {
	t.Helper()
	c, err := net.DialUDP("udp", nil, s.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func receiveMessage(t *testing.T, c *net.UDPConn) contracts.UDPMessage {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, 4096)
	n, err := c.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	var msg contracts.UDPMessage
	if err = json.Unmarshal(b[:n], &msg); err != nil {
		t.Fatal(err)
	}
	return msg
}
func exchange(t *testing.T, c *net.UDPConn, typ, token, want string) {
	t.Helper()
	b, _ := json.Marshal(contracts.UDPMessage{Type: typ, Token: token})
	if _, err := c.Write(b); err != nil {
		t.Fatal(err)
	}
	if got := receiveMessage(t, c); got.Type != want {
		t.Fatalf("want %s, got %+v", want, got)
	}
}
func noMessage(t *testing.T, c *net.UDPConn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	_, err := c.Read(make([]byte, 4096))
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("expected timeout, got %v", err)
	}
}
func TestSubscribeUnsubscribe(t *testing.T) {
	s := testServer(t)
	a, b, never := peer(t, s), peer(t, s), peer(t, s)
	exchange(t, a, contracts.TypeSubscribe, "alice", contracts.TypeSubscribed)
	exchange(t, a, contracts.TypeSubscribe, "alice", contracts.TypeSubscribed)
	exchange(t, b, contracts.TypeSubscribe, "bob", contracts.TypeSubscribed)
	exchange(t, a, contracts.TypeUnsubscribe, "bob", contracts.TypeError)
	if n := s.NotifyNewChapter(context.Background(), "one-piece", 1101, "One Piece"); n != 2 {
		t.Fatalf("sent=%d", n)
	}
	for _, c := range []*net.UDPConn{a, b} {
		m := receiveMessage(t, c)
		if m.Type != contracts.TypeNewChapter || m.MangaID != "one-piece" || m.Chapter != 1101 || m.Title != "One Piece" || m.Token != "" {
			t.Fatalf("bad event: %+v", m)
		}
	}
	noMessage(t, never)
	exchange(t, b, contracts.TypeUnsubscribe, "bob", contracts.TypeUnsubscribed)
	exchange(t, b, contracts.TypeUnsubscribe, "bob", contracts.TypeUnsubscribed)
	if n := s.NotifyNewChapter(context.Background(), "one-piece", 1102, "One Piece"); n != 1 {
		t.Fatalf("sent=%d", n)
	}
	if m := receiveMessage(t, a); m.Chapter != 1102 {
		t.Fatalf("bad event %+v", m)
	}
	noMessage(t, b)
	t.Log("subscribed clients received; unsubscribed and never-subscribed clients did not")
}
func TestInvalidDatagrams(t *testing.T) {
	s := testServer(t)
	c := peer(t, s)
	for _, raw := range []string{"{", `{"type":"subscribe","token":"alice"}{}`, `{"type":"subscribe"}`, `{"type":"subscribe","token":"bad"}`, `{"type":"new_chapter","token":"alice"}`, string(make([]byte, 4097))} {
		if _, err := c.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if m := receiveMessage(t, c); m.Type != contracts.TypeError {
			t.Fatalf("expected error: %+v", m)
		}
	}
	if n := s.NotifyNewChapter(context.Background(), "one-piece", 1101, "One Piece"); n != 0 {
		t.Fatalf("invalid subscriber registered: %d", n)
	}
	exchange(t, c, contracts.TypeSubscribe, "alice", contracts.TypeSubscribed)
	t.Log("invalid datagrams rejected; listener remains available")
}
func TestUnreachableSubscriber(t *testing.T) {
	s := testServer(t)
	dead, live := peer(t, s), peer(t, s)
	exchange(t, dead, contracts.TypeSubscribe, "alice", contracts.TypeSubscribed)
	exchange(t, live, contracts.TypeSubscribe, "bob", contracts.TypeSubscribed)
	_ = dead.Close()
	// UDP can report successful local writes to a closed peer.
	for i := 0; i < 3; i++ {
		s.NotifyNewChapter(context.Background(), "one-piece", 1101+i, "One Piece")
		if m := receiveMessage(t, live); m.Chapter != 1101+i {
			t.Fatal(m)
		}
	}
	exchange(t, live, contracts.TypeUnsubscribe, "bob", contracts.TypeUnsubscribed)
	t.Log("closed receiver did not prevent delivery to live receiver")
}
func TestConcurrentRegistry(t *testing.T) {
	s := testServer(t)
	// Use bound sockets, not guessed ports, for concurrent registry operations.
	peers := make([]*net.UDPConn, 8)
	for i := range peers {
		peers[i] = peer(t, s)
	}
	var wg sync.WaitGroup
	for _, c := range peers {
		wg.Add(1)
		go func(c *net.UDPConn) {
			defer wg.Done()
			addr := c.LocalAddr().(*net.UDPAddr)
			for j := 0; j < 10; j++ {
				s.handle(addr, []byte(`{"type":"subscribe","token":"alice"}`))
				s.NotifyNewChapter(context.Background(), "one-piece", 1101, "One Piece")
				s.handle(addr, []byte(`{"type":"unsubscribe","token":"alice"}`))
			}
		}(c)
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subscribers) != 0 {
		t.Fatal("registry not empty")
	}
	t.Log("concurrent subscription and notification operations completed")
}
