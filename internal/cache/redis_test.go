package cache

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// readCommand verifies the actual RESP2 command framing on a TCP socket.
func readCommand(c net.Conn) ([]string, error) {
	r := bufio.NewReader(c)
	line, e := r.ReadString('\n')
	if e != nil {
		return nil, e
	}
	n, e := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "*")))
	if e != nil || n < 1 || n > 5 {
		return nil, fmt.Errorf("bad array: %q", line)
	}
	a := make([]string, n)
	for i := range a {
		line, e = r.ReadString('\n')
		if e != nil {
			return nil, e
		}
		l, e := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "$")))
		if e != nil || l < 0 || l > maxValue {
			return nil, fmt.Errorf("bad bulk length")
		}
		b := make([]byte, l+2)
		if _, e = io.ReadFull(r, b); e != nil {
			return nil, e
		}
		if string(b[l:]) != "\r\n" {
			return nil, fmt.Errorf("bad terminator")
		}
		a[i] = string(b[:l])
	}
	return a, nil
}
func TestRedisRESP(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	cases := []struct {
		args     []string
		response string
	}{
		{[]string{"GET", "k"}, "$-1\r\n"},
		{[]string{"SET", "k", "a\r\nb", "PX", "30000"}, "+OK\r\n"},
		{[]string{"GET", "k"}, "$4\r\na\r\nb\r\n"},
		{[]string{"DEL", "k"}, ":1\r\n"},
		{[]string{"GET", "k"}, "-ERR simulated\r\n"},
		{[]string{"GET", "k"}, "$99999999\r\n"},
	}
	done := make(chan error, 1)
	go func() {
		for _, tc := range cases {
			c, e := l.Accept()
			if e != nil {
				done <- e
				return
			}
			_ = c.SetDeadline(time.Now().Add(time.Second))
			a, e := readCommand(c)
			if e == nil && !reflect.DeepEqual(a, tc.args) {
				e = fmt.Errorf("got %q want %q", a, tc.args)
			}
			if e == nil {
				_, e = io.WriteString(c, tc.response)
			}
			_ = c.Close()
			if e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	r := NewRedis(l.Addr().String(), time.Second)
	ctx := context.Background()
	if _, hit, e := r.Get(ctx, "k"); hit || e != nil {
		t.Fatalf("miss: %v %v", hit, e)
	}
	if e := r.Set(ctx, "k", []byte("a\r\nb"), 30*time.Second); e != nil {
		t.Fatal(e)
	}
	if v, hit, e := r.Get(ctx, "k"); !hit || e != nil || string(v) != "a\r\nb" {
		t.Fatalf("hit: %q %v %v", v, hit, e)
	}
	if e := r.Delete(ctx, "k"); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if _, _, e := r.Get(ctx, "k"); e == nil {
			t.Fatal("expected error")
		}
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	t.Log("RESP GET, SET PX 30000, DEL and malformed/error replies verified")
}
func TestRedisDeadline(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(io.Discard, c)
	}()
	r := NewRedis(l.Addr().String(), 100*time.Millisecond)
	start := time.Now()
	if _, _, e := r.Get(context.Background(), "k"); e == nil {
		t.Fatal("expected timeout")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("unbounded Redis read")
	}
	<-done
	t.Logf("Redis read failed after %s", time.Since(start))
}

// Opt-in integration against a real Redis server, not a mock. Uses a unique key.
func TestRedisLive(t *testing.T) {
	address := os.Getenv("MANGAHUB_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("set MANGAHUB_TEST_REDIS_ADDR to run against real Redis")
	}
	r := NewRedis(address, time.Second)
	ctx := context.Background()
	key := fmt.Sprintf("mangahub:test:%d", time.Now().UnixNano())
	defer r.Delete(ctx, key)
	if e := r.Set(ctx, key, []byte("test"), 500*time.Millisecond); e != nil {
		t.Fatal(e)
	}
	if v, hit, e := r.Get(ctx, key); !hit || e != nil || string(v) != "test" {
		t.Fatalf("GET %q %v %v", v, hit, e)
	}
	time.Sleep(650 * time.Millisecond)
	if _, hit, e := r.Get(ctx, key); hit || e != nil {
		t.Fatalf("TTL %v %v", hit, e)
	}
	if e := r.Set(ctx, key, []byte("test"), time.Second); e != nil {
		t.Fatal(e)
	}
	if e := r.Delete(ctx, key); e != nil {
		t.Fatal(e)
	}
	if _, hit, e := r.Get(ctx, key); hit || e != nil {
		t.Fatalf("DEL %v %v", hit, e)
	}
	t.Log("real Redis SET, GET, expiration and DEL verified")
}
