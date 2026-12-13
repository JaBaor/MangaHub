// Package cache implements the optional local Redis extension.
package cache

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const maxValue = 1 << 20

// Store is the small cache contract used by the HTTP detail endpoint.
type Store interface {
	Get(context.Context, string) ([]byte, bool, error)
	Set(context.Context, string, []byte, time.Duration) error
	Delete(context.Context, string) error
}

// Redis uses RESP2 on a trusted local Redis instance. No external dependencies,
// authentication, TLS, or connection pool are needed for this classroom demo.
type Redis struct {
	address string
	timeout time.Duration
}

func NewRedis(address string, timeout time.Duration) *Redis {
	return &Redis{address: address, timeout: timeout}
}

type reply struct {
	kind    byte
	value   []byte
	missing bool
}

func (r *Redis) command(ctx context.Context, args ...string) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.address)
	if err != nil {
		return reply{}, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return reply{}, err
	}
	// Closing on cancellation also interrupts an outstanding read or write.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(arg), arg)
	}
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return reply{}, err
	}
	rd := bufio.NewReader(conn)
	line, err := rd.ReadSlice('\n')
	if err != nil {
		return reply{}, err
	}
	if len(line) < 3 || string(line[len(line)-2:]) != "\r\n" {
		return reply{}, errors.New("invalid Redis reply")
	}
	kind, payload := line[0], string(line[1:len(line)-2])
	switch kind {
	case '-':
		return reply{}, fmt.Errorf("Redis error: %s", payload)
	case '+', ':':
		return reply{kind: kind, value: []byte(payload)}, nil
	case '$':
		n, err := strconv.Atoi(payload)
		if err != nil || n < -1 || n > maxValue {
			return reply{}, errors.New("invalid Redis bulk length")
		}
		if n == -1 {
			return reply{kind: kind, missing: true}, nil
		}
		data := make([]byte, n+2)
		if _, err := io.ReadFull(rd, data); err != nil {
			return reply{}, err
		}
		if string(data[n:]) != "\r\n" {
			return reply{}, errors.New("invalid Redis bulk terminator")
		}
		return reply{kind: kind, value: data[:n]}, nil
	default:
		return reply{}, errors.New("unsupported Redis reply")
	}
}

func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	p, err := r.command(ctx, "GET", key)
	if err != nil {
		return nil, false, err
	}
	if p.kind != '$' {
		return nil, false, errors.New("expected Redis bulk reply")
	}
	return p.value, !p.missing, nil
}
func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl.Milliseconds() < 1 || len(value) > maxValue {
		return errors.New("invalid cache TTL or value size")
	}
	p, err := r.command(ctx, "SET", key, string(value), "PX", strconv.FormatInt(ttl.Milliseconds(), 10))
	if err != nil {
		return err
	}
	if p.kind != '+' || string(p.value) != "OK" {
		return errors.New("expected Redis OK")
	}
	return nil
}
func (r *Redis) Delete(ctx context.Context, key string) error {
	p, err := r.command(ctx, "DEL", key)
	if err != nil {
		return err
	}
	if p.kind != ':' {
		return errors.New("expected Redis integer reply")
	}
	n, err := strconv.Atoi(string(p.value))
	if err != nil || n < 0 || n > 1 {
		return errors.New("invalid Redis DEL reply")
	}
	return nil
}
