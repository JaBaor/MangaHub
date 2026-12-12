// Package udp owns the best-effort chapter notification listener.
package udp

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"mangahub/internal/contracts"
)

const maxDatagram = 4096
const maxSubscribers = 1024

// VerifyToken validates a JWT and returns its authenticated user ID.
type VerifyToken func(string) (int64, error)

type subscriber struct {
	addr   *net.UDPAddr
	userID int64
	token  string
}

type Server struct {
	conn        *net.UDPConn
	verify      VerifyToken
	mu          sync.Mutex
	subscribers map[string]subscriber
	writeMu     sync.Mutex
	done        chan struct{}
}

var _ contracts.ChapterNotifier = (*Server)(nil)

// Listen binds the configured address and starts the receive loop.
func Listen(address string, verify VerifyToken) (*Server, error) {
	if verify == nil {
		return nil, errors.New("UDP token verifier is required")
	}
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{conn: conn, verify: verify, subscribers: make(map[string]subscriber), done: make(chan struct{})}
	go s.receive()
	return s, nil
}

func (s *Server) Addr() net.Addr { return s.conn.LocalAddr() }

func (s *Server) Close() error {
	err := s.conn.Close()
	<-s.done
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (s *Server) receive() {
	defer close(s.done)
	// A full-size buffer avoids parsing a truncated large datagram as valid JSON.
	buf := make([]byte, 65536)
	for {
		n, addr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// ICMP/temporary receive errors (including unreachable peers on Windows)
			// must not terminate the listener or create a busy loop.
			log.Printf("udp: receive failed: %v", err)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		s.handle(addr, buf[:n])
	}
}

func (s *Server) handle(addr *net.UDPAddr, data []byte) {
	reply := contracts.UDPMessage{Type: contracts.TypeError}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if err := s.send(ctx, addr, reply); err != nil {
			log.Printf("udp: acknowledgement failed: %v", err)
		}
	}()
	var msg contracts.UDPMessage
	if len(data) > maxDatagram || json.Unmarshal(data, &msg) != nil {
		reply.Message = "invalid datagram"
		return
	}
	if msg.Type != contracts.TypeSubscribe && msg.Type != contracts.TypeUnsubscribe {
		reply.Message = "unsupported message type"
		return
	}
	id, err := s.verify(msg.Token)
	if err != nil || id <= 0 {
		reply.Message = "invalid or expired token"
		return
	}
	key := addr.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, found := s.subscribers[key]
	switch msg.Type {
	case contracts.TypeSubscribe:
		if !found && len(s.subscribers) >= maxSubscribers {
			reply.Message = "subscriber registry full"
			return
		}
		// A new authenticated subscribe from this address replaces the old session.
		s.subscribers[key] = subscriber{addr: addr, userID: id, token: msg.Token}
		reply.Type = contracts.TypeSubscribed
	case contracts.TypeUnsubscribe:
		if found && existing.userID != id {
			reply.Message = "subscriber identity mismatch"
			return
		}
		delete(s.subscribers, key)
		reply.Type = contracts.TypeUnsubscribed
	}
}

func (s *Server) send(ctx context.Context, addr *net.UDPAddr, msg contracts.UDPMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err = s.conn.WriteToUDP(data, addr)
	return err
}

// NotifyNewChapter returns successful local datagram writes, not delivery receipts.
// Snapshot the registry so network I/O never holds the registry lock.
func (s *Server) NotifyNewChapter(ctx context.Context, mangaID string, chapter int, title string) (sent int) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	s.mu.Lock()
	snapshot := make(map[string]subscriber, len(s.subscribers))
	for key, sub := range s.subscribers {
		snapshot[key] = sub
	}
	s.mu.Unlock()
	event := contracts.UDPMessage{Type: contracts.TypeNewChapter, MangaID: mangaID, Chapter: chapter, Title: title}
	for key, sub := range snapshot {
		if ctx.Err() != nil {
			break
		}
		// Expired subscriptions are removed on broadcast. Do not log or send tokens.
		id, err := s.verify(sub.token)
		if err != nil || id != sub.userID {
			s.mu.Lock()
			if current, ok := s.subscribers[key]; ok && current == sub {
				delete(s.subscribers, key)
			}
			s.mu.Unlock()
			continue
		}
		s.mu.Lock()
		current, ok := s.subscribers[key]
		s.mu.Unlock()
		if !ok || current != sub {
			continue
		}
		if err := s.send(ctx, sub.addr, event); err != nil {
			log.Printf("udp: notification write failed: %v", err)
			continue
		}
		sent++
	}
	return sent
}
