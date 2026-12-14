package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"mangahub/internal/contracts"
)

type UDPClient struct {
	serverAddr, token string
	onChapter         func(contracts.UDPMessage)
	onState           func(bool)

	mu     sync.Mutex
	conn   *net.UDPConn
	cancel context.CancelFunc
	done   chan struct{}
}

func NewUDPClient(serverAddr, token string, onChapter func(contracts.UDPMessage), onState func(subscribed bool)) *UDPClient {
	return &UDPClient{serverAddr: serverAddr, token: token, onChapter: onChapter, onState: onState}
}

// Subscribe retries the acknowledgement up to three times over one UDP socket.
func (c *UDPClient) Subscribe(ctx context.Context) error {
	remote, err := net.ResolveUDPAddr("udp", c.serverAddr)
	if err != nil {
		c.state(false)
		return err
	}
	conn, err := net.DialUDP("udp", nil, remote)
	if err != nil {
		c.state(false)
		return err
	}
	stopOnCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopOnCancel()
	msg, _ := json.Marshal(contracts.UDPMessage{Type: contracts.TypeSubscribe, Token: c.token})
	acked := false
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			_ = conn.Close()
			c.state(false)
			return err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write(msg); err != nil {
			_ = conn.Close()
			c.state(false)
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 2048)
		n, err := conn.Read(buf)
		if err != nil {
			continue
		}
		var reply contracts.UDPMessage
		if json.Unmarshal(buf[:n], &reply) != nil {
			continue
		}
		if reply.Type == contracts.TypeSubscribed {
			acked = true
			break
		}
		if reply.Type == contracts.TypeError {
			_ = conn.Close()
			c.state(false)
			return errors.New(reply.Message)
		}
	}
	if !acked {
		_ = conn.Close()
		c.state(false)
		return errors.New("UDP subscription acknowledgement timed out")
	}
	readCtx, cancel := context.WithCancel(ctx)
	stopReadOnCancel := context.AfterFunc(readCtx, func() { _ = conn.Close() })
	readerDone := make(chan struct{})
	c.mu.Lock()
	if c.conn != nil {
		c.mu.Unlock()
		cancel()
		_ = conn.Close()
		return errors.New("UDP client is already subscribed")
	}
	c.conn, c.cancel, c.done = conn, cancel, readerDone
	c.mu.Unlock()
	c.state(true)
	go func() { defer stopReadOnCancel(); c.readLoop(readCtx, conn, readerDone) }()
	return nil
}

func (c *UDPClient) readLoop(ctx context.Context, conn *net.UDPConn, done chan struct{}) {
	defer func() {
		close(done)
		c.mu.Lock()
		active := c.conn == conn
		if active {
			c.conn, c.cancel, c.done = nil, nil, nil
		}
		c.mu.Unlock()
		if active {
			c.state(false)
		}
	}()
	buf := make([]byte, 2048)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		var msg contracts.UDPMessage
		if json.Unmarshal(buf[:n], &msg) != nil {
			continue
		}
		if msg.Type == contracts.TypeNewChapter && c.onChapter != nil {
			c.onChapter(msg)
		}
	}
}

// Unsubscribe sends the best-effort unsubscribe message, then closes the socket and reader.
func (c *UDPClient) Unsubscribe() {
	c.mu.Lock()
	conn, cancel, done := c.conn, c.cancel, c.done
	c.conn, c.cancel, c.done = nil, nil, nil
	c.mu.Unlock()
	if conn == nil {
		return
	}
	msg, _ := json.Marshal(contracts.UDPMessage{Type: contracts.TypeUnsubscribe, Token: c.token})
	_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_, _ = conn.Write(msg)
	if cancel != nil {
		cancel()
	}
	_ = conn.Close()
	if done != nil {
		<-done
	}
	c.state(false)
}

func (c *UDPClient) state(connected bool) {
	if c.onState != nil {
		c.onState(connected)
	}
}
