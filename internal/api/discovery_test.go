package api

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	"mangahub/internal/catalog"
	"mangahub/internal/catalogpb"
	"mangahub/internal/contracts"
)

// Use real gRPC over loopback and an isolated catalog database.
func discoveryCatalog(t *testing.T, timeout time.Duration, options ...grpc.ServerOption) (*CatalogClient, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := catalog.OpenDatabase(ctx, filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = catalog.SeedIfEmpty(ctx, db, filepath.Join("..", "..", "data", "seed_manga.json")); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(options...)
	catalogpb.RegisterCatalogServiceServer(server, catalog.NewService(catalog.NewRepository(db)))
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	var once sync.Once
	stop := func() { once.Do(func() { server.Stop(); _ = listener.Close(); <-done }) }
	t.Cleanup(stop)
	client, err := NewCatalogClient(listener.Addr().String(), timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, stop
}

func discoveryRouter(t *testing.T, client *CatalogClient) (*gin.Engine, string) {
	t.Helper()
	_, _, auth, r := fixture(t)
	MountDiscovery(r, auth, client)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	return r, login(t, r, "alice")
}

func TestMangaSearchHTTP(t *testing.T) {
	client, _ := discoveryCatalog(t, 2*time.Second)
	r, token := discoveryRouter(t, client)
	for _, tc := range []struct {
		path  string
		count int
		id    string
	}{
		{"/api/manga", 30, ""}, {"/api/manga?q=ONE%20PIECE", 1, "one-piece"},
		{"/api/manga?q=eiichiro%20ODA", 1, "one-piece"}, {"/api/manga?limit=2", 2, ""},
		{"/api/manga?q=missing-manga-xyz", 0, ""}, {"/api/manga?q=%25", 0, ""},
	} {
		w := request(t, r, "GET", tc.path, "", token, 200, "")
		var got []contracts.Manga
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got == nil || len(got) != tc.count {
			t.Fatalf("%s: invalid list: %s", tc.path, w.Body.String())
		}
		if tc.id != "" && got[0].ID != tc.id {
			t.Fatalf("unexpected manga: %+v", got[0])
		}
		t.Logf("count=%d", len(got))
	}
	for _, limit := range []string{"-1", "101", "abc", "", "2147483648"} {
		request(t, r, "GET", "/api/manga?limit="+limit, "", token, 400, contracts.CodeInvalidInput)
	}
	request(t, r, "GET", "/api/manga", "", "", 401, contracts.CodeUnauthenticated)
}

func TestMangaDetailsHTTP(t *testing.T) {
	client, _ := discoveryCatalog(t, 2*time.Second)
	r, token := discoveryRouter(t, client)
	w := request(t, r, "GET", "/api/manga/one-piece", "", token, 200, "")
	var m contracts.Manga
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || m.ID != "one-piece" || m.Title != "One Piece" || m.Author == "" || len(m.Genres) == 0 || m.TotalChapters != 1100 || m.Description == "" || m.Status == "" {
		t.Fatalf("invalid details: %s", w.Body.String())
	}
	request(t, r, "GET", "/api/manga/missing-manga-xyz", "", token, 404, contracts.CodeNotFound)
	request(t, r, "GET", "/api/manga/%20", "", token, 400, contracts.CodeInvalidInput)
	request(t, r, "GET", "/api/manga/one-piece", "", "bad.token.value", 401, contracts.CodeUnauthenticated)
}

func TestCatalogUnavailableHTTP(t *testing.T) {
	client, stop := discoveryCatalog(t, 2*time.Second)
	r, token := discoveryRouter(t, client)
	request(t, r, "GET", "/api/manga/one-piece", "", token, 200, "")
	stop()
	start := time.Now()
	request(t, r, "GET", "/api/manga/one-piece", "", token, 503, contracts.CodeCatalogUnavailable)
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("unbounded request: %s", elapsed)
	}
	request(t, r, "GET", "/api/manga", "", token, 503, contracts.CodeCatalogUnavailable)
	request(t, r, "GET", "/api/health", "", "", 200, "")
	t.Log("catalog stopped: discovery fails safely while backend stays available")
}

func TestCatalogDeadlineHTTP(t *testing.T) {
	observed := make(chan struct{}, 1)
	interceptor := grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		<-ctx.Done()
		select {
		case observed <- struct{}{}:
		default:
		}
		return nil, ctx.Err()
	})
	client, _ := discoveryCatalog(t, 500*time.Millisecond, interceptor)
	r, token := discoveryRouter(t, client)
	start := time.Now()
	request(t, r, "GET", "/api/manga", "", token, 503, contracts.CodeCatalogUnavailable)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("deadline exceeded budget: %s", elapsed)
	}
	select {
	case <-observed:
	case <-time.After(2 * time.Second):
		t.Fatal("catalog did not observe cancellation")
	}
	t.Logf("HTTP returned 503 after %s; catalog observed context cancellation", elapsed)
}
