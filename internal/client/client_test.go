package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"mangahub/internal/contracts"
)

func TestTCPClientReceivesReconnectsAndHandlesRejectedAuth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	eventSeen := make(chan contracts.TCPMessage, 1)
	stateEvents := make(chan bool, 8)
	seenSession := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var client *TCPClient
	client = NewTCPClient(ln.Addr().String(), "token", func(m contracts.TCPMessage) { eventSeen <- m }, func(ok bool) {
		stateEvents <- ok
		if ok {
			seenSession <- client.SessionID()
		}
		if len(stateEvents) >= 3 {
			cancel()
		}
	})
	serverDone := make(chan error, 1)
	go func() {
		for attempt := 0; attempt < 2; attempt++ {
			conn, err := ln.Accept()
			if err != nil {
				serverDone <- err
				return
			}
			reader := bufio.NewReader(conn)
			line, err := reader.ReadString('\n')
			var auth contracts.TCPMessage
			if err != nil || json.Unmarshal([]byte(line), &auth) != nil || auth.Type != contracts.TypeAuth || auth.Token != "token" {
				_ = conn.Close()
				serverDone <- errors.New("bad auth request")
				return
			}
			if attempt == 0 {
				ack, _ := contracts.EncodeLine(contracts.TCPMessage{Type: contracts.TypeAuthOK, SessionID: "abc123"})
				event, _ := contracts.EncodeLine(contracts.NewProgressUpdated("one-piece", 22, 5))
				_, _ = conn.Write(append(ack, event...))
				_ = conn.Close()
			} else {
				reject, _ := contracts.EncodeLine(contracts.TCPMessage{Type: contracts.TypeError, Message: "no"})
				_, _ = conn.Write(reject)
				_ = conn.Close()
			}
		}
		serverDone <- nil
	}()
	go client.Start(ctx)
	select {
	case ev := <-eventSeen:
		if ev.MangaID != "one-piece" || ev.Version != 5 {
			t.Fatalf("bad event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("progress callback did not fire")
	}
	if got := <-seenSession; got != "abc123" {
		t.Fatalf("SessionID()=%q", got)
	}
	select {
	case <-serverDone:
	case <-time.After(4 * time.Second):
		t.Fatal("client did not reconnect")
	}
	if client.SessionID() != "" {
		t.Fatalf("session ID survived rejected reconnect: %q", client.SessionID())
	}
	var states []bool
	for len(states) < 3 {
		select {
		case state := <-stateEvents:
			states = append(states, state)
		case <-time.After(time.Second):
			t.Fatalf("missing connection state callbacks: %v", states)
		}
	}
	if len(states) < 3 || !states[0] || states[1] || states[2] {
		t.Fatalf("unexpected connection states: %v", states)
	}
}

func TestWSClientEchoReconnectAndConcurrentSend(t *testing.T) {
	upgrader := websocket.Upgrader{}
	connections := 0
	var mu sync.Mutex
	reconnected := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "missing auth", 401)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		mu.Lock()
		connections++
		n := connections
		mu.Unlock()
		if n > 1 {
			select {
			case reconnected <- struct{}{}:
			default:
			}
		}
		defer conn.Close()
		for {
			var msg contracts.WSMessage
			if conn.ReadJSON(&msg) != nil {
				return
			}
			if n == 1 && msg.Type == contracts.TypeChat {
				_ = conn.WriteJSON(msg)
				return
			}
			if n > 1 && msg.Type == contracts.TypeJoin {
				_ = conn.WriteJSON(contracts.WSMessage{Type: contracts.TypeInfo, Room: msg.Room, Text: "rejoined"})
			}
		}
	}))
	defer server.Close()
	got := make(chan contracts.WSMessage, 8)
	states := make(chan bool, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	c := NewWSClient(wsURL, "token", func(m contracts.WSMessage) { got <- m }, func(ok bool) { states <- ok })
	_ = c.Join("general")
	go c.Start(ctx)
	deadline := time.Now().Add(time.Second)
	for {
		if err := c.Send("general", "hello"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("client did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case m := <-got:
		if m.Text != "hello" {
			t.Fatalf("bad echo: %+v", m)
		}
	case <-time.After(time.Second):
		t.Fatal("echo callback did not fire")
	}
	select {
	case <-reconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("client did not reconnect")
	}
	deadline = time.Now().Add(time.Second)
	for {
		if err := c.Send("general", "parallel"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reconnected client did not become writable")
		}
		time.Sleep(time.Millisecond)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Send("general", "concurrent"); err != nil {
				t.Errorf("concurrent Send: %v", err)
			}
		}()
	}
	wg.Wait()
	cancel()
	c.Stop()
}

func TestUDPClientRetriesReceivesAndUnsubscribes(t *testing.T) {
	server, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	requests := make(chan contracts.UDPMessage, 4)
	sources := make(chan string, 4)
	stop := make(chan struct{})
	go func() {
		buf := make([]byte, 2048)
		attempt := 0
		for {
			_ = server.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, addr, err := server.ReadFromUDP(buf)
			if err != nil {
				select {
				case <-stop:
					return
				default:
					continue
				}
			}
			var msg contracts.UDPMessage
			if json.Unmarshal(buf[:n], &msg) != nil {
				continue
			}
			sources <- addr.String()
			requests <- msg
			if msg.Type == contracts.TypeSubscribe {
				attempt++
				if attempt == 1 {
					continue
				} // Simulate a lost first acknowledgement.
				ack, _ := json.Marshal(contracts.UDPMessage{Type: contracts.TypeSubscribed})
				_, _ = server.WriteToUDP(ack, addr)
				event, _ := json.Marshal(contracts.UDPMessage{Type: contracts.TypeNewChapter, MangaID: "one-piece", Chapter: 10})
				_, _ = server.WriteToUDP([]byte("not json"), addr)
				_, _ = server.WriteToUDP(event, addr)
			}
		}
	}()
	defer close(stop)
	chapters := make(chan contracts.UDPMessage, 1)
	states := make(chan bool, 4)
	c := NewUDPClient(server.LocalAddr().String(), "token", func(m contracts.UDPMessage) { chapters <- m }, func(ok bool) { states <- ok })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Subscribe(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-chapters:
		if msg.MangaID != "one-piece" || msg.Chapter != 10 {
			t.Fatalf("bad chapter: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("chapter callback did not fire")
	}
	if msg := <-requests; msg.Type != contracts.TypeSubscribe {
		t.Fatalf("expected subscribe request: %+v", msg)
	}
	if msg := <-requests; msg.Type != contracts.TypeSubscribe {
		t.Fatalf("expected retried subscribe request: %+v", msg)
	}
	if first, second := <-sources, <-sources; first != second {
		t.Fatalf("subscribe retries used different sockets: %s vs %s", first, second)
	}
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	c.Unsubscribe()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("UDP reader did not stop")
	}
	if c.conn != nil {
		t.Fatal("UDP socket remained open")
	}
	select {
	case state := <-states:
		if !state {
			t.Fatal("missing subscribed state")
		}
	default:
		t.Fatal("subscribed state not reported")
	}
}
