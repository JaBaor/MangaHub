package api

import (
	"context"
	"encoding/json"
	"errors"
	"mangahub/internal/cache"
	"mangahub/internal/contracts"
	"testing"
	"time"
)

type testCacheStore struct {
	values map[string][]byte
	down   bool
}

func (s *testCacheStore) Get(_ context.Context, k string) ([]byte, bool, error) {
	if s.down {
		return nil, false, errors.New("offline")
	}
	v, ok := s.values[k]
	return v, ok, nil
}
func (s *testCacheStore) Set(_ context.Context, k string, v []byte, ttl time.Duration) error {
	if s.down {
		return errors.New("offline")
	}
	if ttl != 30*time.Second {
		return errors.New("unexpected TTL")
	}
	s.values[k] = v
	return nil
}
func (s *testCacheStore) Delete(_ context.Context, k string) error {
	if s.down {
		return errors.New("offline")
	}
	delete(s.values, k)
	return nil
}

func TestMangaCacheHTTP(t *testing.T) {
	cl, _ := discoveryCatalog(t, 2*time.Second)
	_, _, auth, r := fixture(t)
	s := &testCacheStore{values: map[string][]byte{}}
	d := cache.NewDetails(s, 30*time.Second)
	MountDiscovery(r, auth, cl, d)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	token := login(t, r, "alice")
	for _, want := range []string{"MISS", "HIT"} {
		w := request(t, r, "GET", "/api/manga/one-piece", "", token, 200, "")
		if w.Header().Get("X-Cache") != want {
			t.Fatalf("want %s got %s", want, w.Header().Get("X-Cache"))
		}
		t.Logf("X-Cache: %s", want)
	}
	request(t, r, "GET", "/api/manga/one-piece", "", "", 401, contracts.CodeUnauthenticated)
	request(t, r, "GET", "/api/manga/missing-manga-xyz", "", token, 404, contracts.CodeNotFound)
	if len(s.values) != 1 {
		t.Fatal("cached error")
	}
	w := request(t, r, "GET", "/api/manga", "", token, 200, "")
	if w.Header().Get("X-Cache") != "" {
		t.Fatal("search must not be cached")
	}
}
func TestMangaCacheReleaseHTTP(t *testing.T) {
	cl, _ := discoveryCatalog(t, 2*time.Second)
	_, users, auth, r := fixture(t)
	s := &testCacheStore{values: map[string][]byte{}}
	d := cache.NewDetails(s, 30*time.Second)
	MountDiscovery(r, auth, cl, d)
	MountRelease(r, auth, cl, contracts.NopNotifier{}, d)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	alice := login(t, r, "alice")
	if e := users.ProvisionAdmin(context.Background(), "admin", testPassword); e != nil {
		t.Fatal(e)
	}
	admin := login(t, r, "admin")
	request(t, r, "GET", "/api/manga/one-piece", "", alice, 200, "")
	request(t, r, "POST", releasePath, `{"chapter":1101}`, admin, 200, "")
	if len(s.values) != 0 {
		t.Fatal("cache not invalidated")
	}
	for _, want := range []string{"MISS", "HIT"} {
		w := request(t, r, "GET", "/api/manga/one-piece", "", alice, 200, "")
		var m contracts.Manga
		if e := json.Unmarshal(w.Body.Bytes(), &m); e != nil || m.TotalChapters != 1101 || w.Header().Get("X-Cache") != want {
			t.Fatalf("bad response %s %s", w.Header().Get("X-Cache"), w.Body.String())
		}
		t.Logf("X-Cache: %s chapter=%d", want, m.TotalChapters)
	}
}
func TestMangaCacheFallbackHTTP(t *testing.T) {
	cl, stop := discoveryCatalog(t, 2*time.Second)
	_, _, auth, r := fixture(t)
	s := &testCacheStore{values: map[string][]byte{}, down: true}
	MountDiscovery(r, auth, cl, cache.NewDetails(s, 30*time.Second))
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	token := login(t, r, "alice")
	w := request(t, r, "GET", "/api/manga/one-piece", "", token, 200, "")
	if w.Header().Get("X-Cache") != "MISS" {
		t.Fatal("expected MISS")
	}
	s.down = false
	for _, want := range []string{"MISS", "HIT"} {
		w = request(t, r, "GET", "/api/manga/one-piece", "", token, 200, "")
		if w.Header().Get("X-Cache") != want {
			t.Fatal(w.Header())
		}
	}
	s.down = true
	stop()
	request(t, r, "GET", "/api/manga/one-piece", "", token, 503, contracts.CodeCatalogUnavailable)
	request(t, r, "GET", "/api/health", "", "", 200, "")
	t.Log("Redis offline -> gRPC fallback; Redis recovery -> HIT; both offline -> 503")
}
