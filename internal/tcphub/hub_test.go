package tcphub

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"mangahub/internal/contracts"
)

type fakeVerifier map[string]int64

func (f fakeVerifier) VerifyToken(token string) (int64, error) {
	id, ok := f[token]
	if !ok {
		return 0, errors.New("invalid token")
	}
	return id, nil
}

func startHub(t *testing.T) (*Hub, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	h := NewHub(fakeVerifier{"alice": 1, "alice2": 1, "bob": 2})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx, addr) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("hub did not stop")
		}
	})
	deadline := time.Now().Add(time.Second)
	for {
		c, err := net.DialTimeout("tcp", addr, 20*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return h, addr
}

func connect(t *testing.T, addr, token string) (net.Conn, string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	line, _ := contracts.EncodeLine(contracts.TCPMessage{Type: contracts.TypeAuth, Token: token})
	if _, err := c.Write(line); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	var ack contracts.TCPMessage
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&ack); err != nil {
		t.Fatal(err)
	}
	if ack.Type != contracts.TypeAuthOK || ack.SessionID == "" {
		t.Fatalf("bad auth response: %+v", ack)
	}
	_ = c.SetReadDeadline(time.Time{})
	return c, ack.SessionID
}

func readEvent(t *testing.T, c net.Conn) contracts.TCPMessage {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	var msg contracts.TCPMessage
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestPublishProgressScopesAndExcludesSessions(t *testing.T) {
	h, addr := startHub(t)
	a, aID := connect(t, addr, "alice")
	a2, _ := connect(t, addr, "alice2")
	b, _ := connect(t, addr, "bob")
	waitSessions(t, h, 1, 2)
	ev := contracts.NewProgressUpdated("one-piece", 25, 3)
	if err := h.PublishProgress(context.Background(), 1, aID, ev); err != nil {
		t.Fatal(err)
	}
	got := readEvent(t, a2)
	if got.Type != contracts.TypeProgressUpdated || got.MangaID != ev.MangaID || *got.Chapter != 25 {
		t.Fatalf("bad event: %+v", got)
	}
	noTCPMessage(t, a)
	noTCPMessage(t, b)
	if err := h.PublishProgress(context.Background(), 1, "", ev); err != nil {
		t.Fatal(err)
	}
	if readEvent(t, a).MangaID != ev.MangaID {
		t.Fatal("first same-user session missed event")
	}
	if readEvent(t, a2).MangaID != ev.MangaID {
		t.Fatal("second same-user session missed event")
	}
}

func TestRejectsInvalidAndIncompleteAuthLines(t *testing.T) {
	_, addr := startHub(t)
	for _, raw := range []string{`{"type":"progress_updated"}` + "\n", "{" + strings.Repeat("x", maxLineLength) + "}\n"} {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte(raw))
		assertErrorMessage(t, c)
		_ = c.Close()
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Write([]byte(`{"type":"auth","token":"alice"}`))
	if tcp, ok := c.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
	assertErrorMessage(t, c)
	_ = c.Close()
}

func assertErrorMessage(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	var msg contracts.TCPMessage
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&msg); err != nil {
		t.Fatalf("expected protocol error, got %v", err)
	}
	if msg.Type != contracts.TypeError {
		t.Fatalf("expected error response, got %+v", msg)
	}
}

func TestDisconnectedSessionRemovedAndHubContinues(t *testing.T) {
	h, addr := startHub(t)
	dead, _ := connect(t, addr, "alice")
	live, _ := connect(t, addr, "bob")
	waitSessions(t, h, 1, 1)
	_ = dead.Close()
	waitSessions(t, h, 1, 0)
	if err := h.PublishProgress(context.Background(), 2, "", contracts.NewProgressUpdated("x", 1, 1)); err != nil {
		t.Fatal(err)
	}
	if msg := readEvent(t, live); msg.MangaID != "x" {
		t.Fatalf("hub stopped working: %+v", msg)
	}
}

func TestPublishDoesNotWaitForSlowClient(t *testing.T) {
	h, addr := startHub(t)
	c, _ := connect(t, addr, "alice")
	waitSessions(t, h, 1, 1)
	// A large event saturates the TCP send buffer when the peer never reads.
	chapter := 1
	large := contracts.TCPMessage{Type: contracts.TypeProgressUpdated, MangaID: strings.Repeat("x", 60*1024), Chapter: &chapter}
	started := time.Now()
	for i := 0; i < sendQueueSize*2; i++ {
		if err := h.PublishProgress(context.Background(), 1, "", large); err != nil {
			t.Fatal(err)
		}
	}
	if time.Since(started) > 250*time.Millisecond {
		t.Fatal("PublishProgress blocked on a slow client")
	}
	_ = c.Close()
}

func waitSessions(t *testing.T, h *Hub, userID int64, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if h.SessionCount(userID) == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("SessionCount(%d)=%d, want %d", userID, h.SessionCount(userID), want)
}

func noTCPMessage(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	_, err := bufio.NewReader(c).ReadBytes('\n')
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("expected no message, got %v", err)
	}
	_ = c.SetReadDeadline(time.Time{})
}
