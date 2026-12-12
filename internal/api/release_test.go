package api

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"mangahub/internal/contracts"
	"mangahub/internal/udp"
	"net"
	"testing"
	"time"
)

func releaseFixture(t *testing.T) (*gin.Engine, *CatalogClient, *udp.Server, string, string, func()) {
	t.Helper()
	cl, stop := discoveryCatalog(t, 2*time.Second)
	_, users, auth, r := fixture(t)
	s, err := udp.Listen("127.0.0.1:0", func(raw string) (int64, error) { i, e := auth.Verify(raw); return i.UserID, e })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	MountDiscovery(r, auth, cl)
	MountRelease(r, auth, cl, s)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	if err := users.ProvisionAdmin(context.Background(), "admin", testPassword); err != nil {
		t.Fatal(err)
	}
	return r, cl, s, login(t, r, "alice"), login(t, r, "admin"), stop
}
func releasePeer(t *testing.T, s *udp.Server) *net.UDPConn {
	t.Helper()
	c, err := net.DialUDP("udp", nil, s.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func releaseReceive(t *testing.T, c *net.UDPConn) contracts.UDPMessage {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, 4096)
	n, err := c.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	var m contracts.UDPMessage
	if err = json.Unmarshal(b[:n], &m); err != nil {
		t.Fatal(err)
	}
	return m
}
func releaseExchange(t *testing.T, c *net.UDPConn, typ, token, want string) {
	t.Helper()
	b, _ := json.Marshal(contracts.UDPMessage{Type: typ, Token: token})
	if _, err := c.Write(b); err != nil {
		t.Fatal(err)
	}
	if m := releaseReceive(t, c); m.Type != want {
		t.Fatalf("want %s got %+v", want, m)
	}
}
func releaseNoEvent(t *testing.T, c *net.UDPConn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	_, err := c.Read(make([]byte, 4096))
	if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatalf("expected timeout, got %v", err)
	}
}

const releasePath = "/api/admin/manga/one-piece/release"

func TestAdminReleaseUDP(t *testing.T) {
	r, _, s, alice, admin, _ := releaseFixture(t)
	a, b := releasePeer(t, s), releasePeer(t, s)
	releaseExchange(t, a, contracts.TypeSubscribe, "bad.token", contracts.TypeError)
	releaseExchange(t, a, contracts.TypeSubscribe, alice, contracts.TypeSubscribed)
	releaseExchange(t, b, contracts.TypeSubscribe, alice, contracts.TypeSubscribed)
	w := request(t, r, "POST", releasePath, `{"chapter":1101}`, admin, 200, "")
	var result struct {
		Chapter  int `json:"chapter"`
		Previous int `json:"previous_total"`
		Notified int `json:"notified"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Chapter != 1101 || result.Previous != 1100 || result.Notified != 2 {
		t.Fatalf("bad response %s", w.Body.String())
	}
	for _, c := range []*net.UDPConn{a, b} {
		if m := releaseReceive(t, c); m.Type != contracts.TypeNewChapter || m.MangaID != "one-piece" || m.Chapter != 1101 || m.Title != "One Piece" {
			t.Fatal(m)
		}
	}
	w = request(t, r, "GET", "/api/manga/one-piece", "", alice, 200, "")
	var manga contracts.Manga
	if err := json.Unmarshal(w.Body.Bytes(), &manga); err != nil || manga.TotalChapters != 1101 {
		t.Fatal(w.Body.String())
	}
	releaseExchange(t, b, contracts.TypeUnsubscribe, alice, contracts.TypeUnsubscribed)
	request(t, r, "POST", releasePath, `{"chapter":1102}`, admin, 200, "")
	if m := releaseReceive(t, a); m.Chapter != 1102 {
		t.Fatal(m)
	}
	releaseNoEvent(t, b)
	t.Log("real JWT + HTTP + gRPC + UDP: two subscribers received, unsubscribed client did not; catalog total updated")
}
func TestAdminReleaseValidation(t *testing.T) {
	r, cl, s, alice, admin, _ := releaseFixture(t)
	a := releasePeer(t, s)
	releaseExchange(t, a, contracts.TypeSubscribe, alice, contracts.TypeSubscribed)
	request(t, r, "POST", releasePath, `{"chapter":1101}`, "", 401, contracts.CodeUnauthenticated)
	request(t, r, "POST", releasePath, `{"chapter":1101}`, "bad.token", 401, contracts.CodeUnauthenticated)
	request(t, r, "POST", releasePath, `{"chapter":1101}`, alice, 403, contracts.CodeForbidden)
	for _, body := range []string{`{}`, `{"chapter":null}`, `{"chapter":-1}`, `{"chapter":0}`, `{"chapter":1099}`, `{"chapter":1.5}`, `{"chapter":"1101"}`, `{"chapter":2147483648}`, `{`, `{"chapter":1101}{}`} {
		request(t, r, "POST", releasePath, body, admin, 400, contracts.CodeInvalidInput)
	}
	request(t, r, "POST", "/api/admin/manga/missing-manga-xyz/release", `{"chapter":1101}`, admin, 404, contracts.CodeNotFound)
	w := request(t, r, "POST", releasePath, `{"chapter":1100}`, admin, 200, "")
	var result struct {
		Notified int `json:"notified"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Notified != 0 {
		t.Fatal(w.Body.String())
	}
	releaseNoEvent(t, a)
	m, err := cl.Get(context.Background(), "one-piece")
	if err != nil || m.TotalChapters != 1100 {
		t.Fatalf("catalog changed: %+v %v", m, err)
	}
	t.Log("invalid, unauthorized and duplicate release requests did not publish")
}
func TestAdminReleaseUnavailable(t *testing.T) {
	r, _, s, alice, admin, stop := releaseFixture(t)
	a := releasePeer(t, s)
	releaseExchange(t, a, contracts.TypeSubscribe, alice, contracts.TypeSubscribed)
	stop()
	start := time.Now()
	request(t, r, "POST", releasePath, `{"chapter":1101}`, admin, 503, contracts.CodeCatalogUnavailable)
	if time.Since(start) > 4*time.Second {
		t.Fatal("unbounded release request")
	}
	releaseNoEvent(t, a)
	request(t, r, "GET", "/api/health", "", "", 200, "")
	t.Log("catalog unavailable: release rejected, no UDP event, backend remains healthy")
}
