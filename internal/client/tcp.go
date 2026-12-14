// Package client contains protocol clients that do not depend on the TUI.
package client

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"mangahub/internal/contracts"
)

const tcpMaxLine = 64 * 1024

type TCPClient struct {
	addr, token string
	onProgress  func(contracts.TCPMessage)
	onState     func(bool)

	mu        sync.RWMutex
	conn      net.Conn
	sessionID string
	cancel    context.CancelFunc
}

func NewTCPClient(addr, token string, onProgress func(contracts.TCPMessage), onState func(connected bool)) *TCPClient {
	return &TCPClient{addr: addr, token: token, onProgress: onProgress, onState: onState}
}

// Start keeps a TCP session alive until ctx is cancelled. Run it in a goroutine.
func (c *TCPClient) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	defer func() {
		cancel()
		c.setConn(nil, "")
		c.notifyState(false)
	}()
	delay := time.Second
	for ctx.Err() == nil {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", c.addr)
		if err == nil {
			err = c.runConnection(ctx, conn)
		}
		if ctx.Err() != nil {
			return
		}
		c.setConn(nil, "")
		c.notifyState(false)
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

func (c *TCPClient) runConnection(ctx context.Context, conn net.Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := contracts.EncodeLine(contracts.TCPMessage{Type: contracts.TypeAuth, Token: c.token})
	if err != nil {
		_ = conn.Close()
		return err
	}
	if _, err = conn.Write(line); err != nil {
		_ = conn.Close()
		return err
	}
	reader := bufio.NewReaderSize(conn, 4096)
	line, err = readTCPLine(reader)
	if err != nil {
		_ = conn.Close()
		return err
	}
	var reply contracts.TCPMessage
	if err := contracts.DecodeLine(line, &reply); err != nil || reply.Type != contracts.TypeAuthOK || reply.SessionID == "" {
		_ = conn.Close()
		return errors.New("TCP authentication rejected")
	}
	_ = conn.SetDeadline(time.Time{})
	c.setConn(conn, reply.SessionID)
	c.notifyState(true)
	for {
		line, err := readTCPLine(reader)
		if err != nil {
			_ = conn.Close()
			return err
		}
		var msg contracts.TCPMessage
		if err := contracts.DecodeLine(line, &msg); err != nil {
			continue
		}
		if msg.Type == contracts.TypeProgressUpdated && c.onProgress != nil {
			c.onProgress(msg)
		}
		if ctx.Err() != nil {
			_ = conn.Close()
			return ctx.Err()
		}
	}
}

func readTCPLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > tcpMaxLine {
			return nil, errors.New("TCP line exceeds 64 KiB")
		}
		line = append(line, part...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err
	}
}

func (c *TCPClient) setConn(conn net.Conn, sessionID string) {
	c.mu.Lock()
	old := c.conn
	c.conn, c.sessionID = conn, sessionID
	c.mu.Unlock()
	if old != nil && old != conn {
		_ = old.Close()
	}
}

func (c *TCPClient) notifyState(connected bool) {
	if c.onState != nil {
		c.onState(connected)
	}
}

func (c *TCPClient) SessionID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionID
}

// Stop cancels reconnects and closes the active connection, if any.
func (c *TCPClient) Stop() {
	c.mu.Lock()
	cancel, conn := c.cancel, c.conn
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}
