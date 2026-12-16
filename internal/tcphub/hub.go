// Package tcphub implements the authenticated TCP progress synchronization hub.
package tcphub

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"mangahub/internal/contracts"
)

const (
	maxLineLength        = 64 * 1024
	sendQueueSize        = 16
	authTimeout          = 5 * time.Second
	accountCheckInterval = 10 * time.Second
)

type session struct {
	id     string
	userID int64
	token  string
	conn   net.Conn
	send   chan contracts.TCPMessage
	done   chan struct{}
	once   sync.Once
}

type Hub struct {
	verifier contracts.TokenVerifier
	mu       sync.RWMutex
	sessions map[int64]map[string]*session
}

var _ contracts.ProgressPublisher = (*Hub)(nil)

func NewHub(verifier contracts.TokenVerifier) *Hub {
	return &Hub{verifier: verifier, sessions: make(map[int64]map[string]*session)}
}

// Serve listens until ctx is cancelled. Each accepted client is handled independently.
func (h *Hub) Serve(ctx context.Context, addr string) error {
	if h.verifier == nil {
		return errors.New("TCP token verifier is required")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	var clients sync.WaitGroup
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
			h.closeAll()
		case <-stopped:
		}
	}()
	defer close(stopped)
	defer func() {
		_ = ln.Close()
		h.closeAll()
		clients.Wait()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		clients.Add(1)
		stopConn := context.AfterFunc(ctx, func() { _ = conn.Close() })
		go func() {
			defer clients.Done()
			defer stopConn()
			h.handleConn(ctx, conn)
		}()
	}
}

func (h *Hub) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(authTimeout))
	reader := bufio.NewReaderSize(conn, 4096)
	line, err := readLine(reader)
	if err != nil {
		h.writeError(conn, "invalid or incomplete authentication message")
		return
	}
	var auth contracts.TCPMessage
	if err := contracts.DecodeLine(line, &auth); err != nil || auth.Type != contracts.TypeAuth || strings.TrimSpace(auth.Token) == "" {
		h.writeError(conn, "first message must be an auth message")
		return
	}
	userID, err := h.verifier.VerifyToken(auth.Token)
	if err != nil || userID <= 0 {
		h.writeError(conn, "invalid or expired token")
		return
	}
	id, err := randomSessionID()
	if err != nil {
		h.writeError(conn, "could not create session")
		return
	}
	s := &session{id: id, userID: userID, token: auth.Token, conn: conn, send: make(chan contracts.TCPMessage, sendQueueSize), done: make(chan struct{})}
	if err := writeMessage(conn, contracts.TCPMessage{Type: contracts.TypeAuthOK, SessionID: id}); err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	h.add(s)
	go h.watchAccount(s)
	stopCancellation := context.AfterFunc(ctx, func() { h.remove(s) })
	defer stopCancellation()
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		h.writeLoop(s)
	}()
	defer func() {
		h.remove(s)
		<-writerDone
	}()
	for {
		_, err := readLine(reader)
		if err != nil {
			return
		}
		// The authenticated connection is server-push only; ignore later client messages.
		if ctx.Err() != nil {
			return
		}
	}
}

func (h *Hub) watchAccount(s *session) {
	ticker := time.NewTicker(accountCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			userID, err := h.verifier.VerifyToken(s.token)
			if err != nil || userID != s.userID {
				h.remove(s)
				return
			}
		}
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	line := make([]byte, 0, 256)
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > maxLineLength {
			return nil, errors.New("line too long")
		}
		line = append(line, part...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil, errors.New("newline required")
		}
		return nil, err
	}
}

func (h *Hub) writeError(conn net.Conn, message string) {
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_ = writeMessage(conn, contracts.TCPMessage{Type: contracts.TypeError, Message: message})
}

func writeMessage(conn net.Conn, msg contracts.TCPMessage) error {
	line, err := contracts.EncodeLine(msg)
	if err != nil {
		return err
	}
	for len(line) > 0 {
		n, err := conn.Write(line)
		if err != nil {
			return err
		}
		line = line[n:]
	}
	return nil
}

func randomSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (h *Hub) add(s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[s.userID] == nil {
		h.sessions[s.userID] = make(map[string]*session)
	}
	h.sessions[s.userID][s.id] = s
}

func (h *Hub) remove(s *session) {
	s.once.Do(func() {
		h.mu.Lock()
		if byID := h.sessions[s.userID]; byID != nil && byID[s.id] == s {
			delete(byID, s.id)
			if len(byID) == 0 {
				delete(h.sessions, s.userID)
			}
		}
		h.mu.Unlock()
		close(s.done)
		_ = s.conn.Close()
	})
}

func (h *Hub) closeAll() {
	h.mu.RLock()
	all := make([]*session, 0)
	for _, byID := range h.sessions {
		for _, s := range byID {
			all = append(all, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range all {
		h.remove(s)
	}
}

func (h *Hub) writeLoop(s *session) {
	for {
		select {
		case <-s.done:
			return
		case msg := <-s.send:
			_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := writeMessage(s.conn, msg); err != nil {
				h.remove(s)
				return
			}
		}
	}
}

// PublishProgress queues the event for this user's sessions, excluding the origin.
// A session that cannot keep up is closed and removed; this method never waits for a write.
func (h *Hub) PublishProgress(ctx context.Context, userID int64, excludeSession string, ev contracts.TCPMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.RLock()
	snapshot := make([]*session, 0, len(h.sessions[userID]))
	for id, s := range h.sessions[userID] {
		if id != excludeSession {
			snapshot = append(snapshot, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range snapshot {
		select {
		case s.send <- ev:
		default:
			h.remove(s)
		}
	}
	return nil
}

func (h *Hub) SessionCount(userID int64) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.sessions[userID])
}
