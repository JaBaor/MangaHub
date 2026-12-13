package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mangahub/internal/catalog"
	"mangahub/internal/catalogpb"
	"mangahub/internal/contracts"

	"google.golang.org/grpc"
)

// wireRequest exercises HTTP over a real loopback socket, rather than invoking
// the Gin handler directly. It also bounds each client request.
func wireRequest(client *http.Client, base, method, path, body, token string) (int, []byte, error) {
	req, err := http.NewRequest(method, base+path, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, err
}

func requireWire(t *testing.T, client *http.Client, base, method, path, body, token string, want int) []byte {
	t.Helper()
	code, data, err := wireRequest(client, base, method, path, body, token)
	if err != nil || code != want {
		t.Fatalf("%s %s: want %d got %d: %s (%v)", method, path, want, code, data, err)
	}
	t.Logf("HTTP over TCP: %s %s -> %d", method, path, code)
	return data
}

func TestReliabilityHTTPTransport(t *testing.T) {
	catalogClient, _ := discoveryCatalog(t, 2*time.Second)
	db, _, auth, router := fixture(t)
	MountDiscovery(router, auth, catalogClient)
	MountLibrary(router, auth, NewLibraryRepository(db), catalogClient, contracts.NopPublisher{})
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	requireWire(t, client, server.URL, "GET", "/api/health", "", "", 200)
	requireWire(t, client, server.URL, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201)
	data := requireWire(t, client, server.URL, "POST", "/api/auth/login", credentials("alice", testPassword), "", 200)
	var loginResponse contracts.LoginResponse
	if err := json.Unmarshal(data, &loginResponse); err != nil || loginResponse.Token == "" {
		t.Fatalf("bad login response: %v", err)
	}
	token := loginResponse.Token
	requireWire(t, client, server.URL, "GET", "/api/manga?q=One%20Piece", "", token, 200)
	requireWire(t, client, server.URL, "POST", libraryPath, addOnePiece, token, 201)
	requireWire(t, client, server.URL, "PUT", progressPath, `{"current_chapter":25}`, token, 200)
	data = requireWire(t, client, server.URL, "GET", libraryPath, "", token, 200)
	var entries []contracts.LibraryEntry
	if err := json.Unmarshal(data, &entries); err != nil || len(entries) != 1 || entries[0].MangaID != "one-piece" || entries[0].CurrentChapter != 25 || entries[0].Version != 2 {
		t.Fatalf("unexpected library: %s (%v)", data, err)
	}
	requireWire(t, client, server.URL, "GET", libraryPath, "", "", 401)
	t.Log("real HTTP socket + JWT + gRPC + SQLite: chapter=25 version=2")
}

// Start a real gRPC listener, stop it, and bind a new server to the same address.
// The existing CatalogClient and Gin router must recover without reconstruction.
func TestReliabilityCatalogRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	db, err := catalog.OpenDatabase(ctx, filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer db.Close()
	_, err = catalog.SeedIfEmpty(ctx, db, filepath.Join("..", "..", "data", "seed_manga.json"))
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	start := func(addr string) (string, func()) {
		t.Helper()
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		server := grpc.NewServer()
		catalogpb.RegisterCatalogServiceServer(server, catalog.NewService(catalog.NewRepository(db)))
		done := make(chan struct{})
		go func() { defer close(done); _ = server.Serve(listener) }()
		var once sync.Once
		return listener.Addr().String(), func() { once.Do(func() { server.Stop(); _ = listener.Close(); <-done }) }
	}
	address, stop := start("127.0.0.1:0")
	defer stop()
	cl, err := NewCatalogClient(address, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	router, token := discoveryRouter(t, cl)
	path := "/api/manga/one-piece"
	request(t, router, "GET", path, "", token, 200, "")
	stop()
	began := time.Now()
	request(t, router, "GET", path, "", token, 503, contracts.CodeCatalogUnavailable)
	if elapsed := time.Since(began); elapsed > 4*time.Second {
		t.Fatalf("failure response too slow: %s", elapsed)
	}
	request(t, router, "GET", "/api/health", "", "", 200, "")
	_, stopAgain := start(address)
	defer stopAgain()
	// grpc-go reconnects with backoff. Poll with a finite overall deadline.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code == 200 {
			var manga contracts.Manga
			if err := json.Unmarshal(w.Body.Bytes(), &manga); err != nil || manga.ID != "one-piece" || manga.TotalChapters != 1100 {
				t.Fatalf("bad recovered data: %s", w.Body.String())
			}
			t.Log("catalog stopped -> 503; catalog restarted -> 200 without restarting backend")
			return
		}
		if w.Code != 503 {
			t.Fatalf("unexpected recovery response: %d %s", w.Code, w.Body.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("catalog did not recover within retry budget")
}

// A concurrent publisher records events without assuming network delivery order.
// The version is the ordering key; the hook can run after a later write commits.
type reliabilityPublisher struct {
	mu     sync.Mutex
	events []recordedProgress
}

func (p *reliabilityPublisher) PublishProgress(_ context.Context, id int64, exclude string, ev contracts.TCPMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, recordedProgress{userID: id, exclude: exclude, event: ev})
	return nil
}

func TestReliabilityConcurrentHTTPProgress(t *testing.T) {
	cl, _ := discoveryCatalog(t, 2*time.Second)
	db, _, auth, router := fixture(t)
	publisher := &reliabilityPublisher{}
	MountLibrary(router, auth, NewLibraryRepository(db), cl, publisher)
	request(t, router, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	token := login(t, router, "alice")
	request(t, router, "POST", libraryPath, addOnePiece, token, 201, "")
	identity, err := auth.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()
	client.Timeout = 10 * time.Second
	const writes = 8
	type result struct {
		code    int
		data    []byte
		err     error
		chapter int
	}
	results := make(chan result, writes)
	gate := make(chan struct{})
	for i := 1; i <= writes; i++ {
		go func(chapter int) {
			<-gate
			code, data, err := wireRequest(client, server.URL, "PUT", progressPath, fmt.Sprintf(`{"current_chapter":%d}`, chapter), token)
			results <- result{code, data, err, chapter}
		}(i)
	}
	close(gate)
	versions := make(map[int64]int, writes)
	// Collect all workers before asserting so cleanup cannot race with requests.
	batch := make([]result, 0, writes)
	for i := 0; i < writes; i++ {
		batch = append(batch, <-results)
	}
	for _, res := range batch {
		var entry contracts.LibraryEntry
		if res.err != nil || res.code != 200 {
			t.Fatalf("concurrent request failed: %d %s %v", res.code, res.data, res.err)
		}
		if err := json.Unmarshal(res.data, &entry); err != nil || entry.CurrentChapter != res.chapter || entry.Version < 2 || entry.Version > writes+1 {
			t.Fatalf("invalid response: %s (%v)", res.data, err)
		}
		if _, duplicate := versions[entry.Version]; duplicate {
			t.Fatalf("duplicate version %d", entry.Version)
		}
		versions[entry.Version] = entry.CurrentChapter
	}
	publisher.mu.Lock()
	events := append([]recordedProgress(nil), publisher.events...)
	publisher.mu.Unlock()
	if len(events) != writes {
		t.Fatalf("want %d events, got %d", writes, len(events))
	}
	seen := make(map[int64]bool, writes)
	for _, p := range events {
		chapter, ok := versions[p.event.Version]
		if !ok || seen[p.event.Version] || p.userID != identity.UserID || p.event.Type != contracts.TypeProgressUpdated || p.event.MangaID != "one-piece" || p.event.Chapter == nil || *p.event.Chapter != chapter {
			t.Fatalf("bad event: %+v", p)
		}
		seen[p.event.Version] = true
	}
	data := requireWire(t, client, server.URL, "GET", libraryPath, "", token, 200)
	var entries []contracts.LibraryEntry
	if err := json.Unmarshal(data, &entries); err != nil || len(entries) != 1 || entries[0].Version != writes+1 || entries[0].CurrentChapter != versions[writes+1] {
		t.Fatalf("final state mismatch: %s (%v)", data, err)
	}
	t.Logf("%d simultaneous HTTP writes; unique versions 2..%d; %d matching publish events; final chapter=%d", writes, writes+1, len(events), entries[0].CurrentChapter)
}

func TestReliabilityDatabaseWriteFailure(t *testing.T) {
	db, router, token, publisher, _ := libraryFixture(t)
	request(t, router, "POST", libraryPath, addOnePiece, token, 201, "")
	// Inject a deterministic failure in the isolated test database only.
	if _, err := db.Exec(`CREATE TRIGGER phase7_reject_update BEFORE UPDATE ON user_library BEGIN SELECT RAISE(ABORT, 'injected write failure'); END;`); err != nil {
		t.Fatal(err)
	}
	request(t, router, "PUT", progressPath, `{"current_chapter":25}`, token, 500, contracts.CodeInternal)
	if len(publisher.events) != 0 {
		t.Fatal("failed write published an event")
	}
	w := request(t, router, "GET", libraryPath, "", token, 200, "")
	var entries []contracts.LibraryEntry
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil || len(entries) != 1 || entries[0].CurrentChapter != 0 || entries[0].Version != 1 {
		t.Fatalf("failed write changed state: %s", w.Body.String())
	}
	if _, err := db.Exec(`DROP TRIGGER phase7_reject_update`); err != nil {
		t.Fatal(err)
	}
	request(t, router, "PUT", progressPath, `{"current_chapter":25}`, token, 200, "")
	if len(publisher.events) != 1 || publisher.events[0].event.Version != 2 {
		t.Fatal("recovered write did not publish expected version")
	}
	t.Log("injected SQLite failure -> 500, unchanged chapter/version, no event; retry after repair -> 200, version=2")
}
