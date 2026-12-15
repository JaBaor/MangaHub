package catalog

import (
	"context"
	"database/sql"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"mangahub/internal/catalogpb"
)

// Tests use a real loopback TCP gRPC server and an isolated temporary database.
// No test modifies the user's data/catalog.db.
func startTestCatalog(t *testing.T, db *sql.DB) catalogpb.CatalogServiceClient {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(server, NewService(NewRepository(db)))
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close(); <-done })
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return catalogpb.NewCatalogServiceClient(conn)
}

func seededTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.db")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := SeedIfEmpty(ctx, db, filepath.Join("..", "..", "data", "seed_manga.json")); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func TestSearchMangaRPC(t *testing.T) {
	db, _ := seededTestDB(t)
	client := startTestCatalog(t, db)
	cases := []struct {
		name, query string
		limit       int32
		count       int
		code        codes.Code
	}{
		{"default", "", 0, 30, codes.OK},
		{"title_case_insensitive", "ONE PIECE", 0, 1, codes.OK},
		{"author_case_insensitive", "eiichiro ODA", 0, 1, codes.OK},
		{"genre_case_insensitive", "fantasy", 0, 7, codes.OK},
		{"limit", "", 2, 2, codes.OK},
		{"max_limit", "", 100, 30, codes.OK},
		{"empty_results", "missing-manga-xyz", 0, 0, codes.OK},
		{"literal_wildcard", "%", 0, 0, codes.OK},
		{"negative_limit", "", -1, 0, codes.InvalidArgument},
		{"excessive_limit", "", 101, 0, codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resp, err := client.SearchManga(ctx, &catalogpb.SearchMangaRequest{Query: tc.query, Limit: tc.limit})
			if status.Code(err) != tc.code {
				t.Fatalf("status=%v want=%v err=%v", status.Code(err), tc.code, err)
			}
			if tc.code == codes.OK && len(resp.GetManga()) != tc.count {
				t.Fatalf("count=%d want=%d", len(resp.GetManga()), tc.count)
			}
			if tc.name == "title_case_insensitive" || tc.name == "author_case_insensitive" {
				if resp.GetManga()[0].GetId() != "one-piece" {
					t.Fatal("wrong manga")
				}
			}
			if tc.name == "genre_case_insensitive" {
				for _, manga := range resp.GetManga() {
					matched := false
					for _, genre := range manga.GetGenres() {
						if strings.EqualFold(genre, "fantasy") {
							matched = true
							break
						}
					}
					if !matched {
						t.Fatalf("genre query returned non-matching manga %q", manga.GetId())
					}
				}
			}
			t.Logf("status=%v count=%d", status.Code(err), len(resp.GetManga()))
		})
	}
}

func TestGetMangaRPC(t *testing.T) {
	db, _ := seededTestDB(t)
	client := startTestCatalog(t, db)
	for _, tc := range []struct {
		id   string
		code codes.Code
	}{{"one-piece", codes.OK}, {"missing-manga-xyz", codes.NotFound}, {"", codes.InvalidArgument}, {"   ", codes.InvalidArgument}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		resp, err := client.GetManga(ctx, &catalogpb.GetMangaRequest{Id: tc.id})
		cancel()
		if status.Code(err) != tc.code {
			t.Fatalf("id=%q status=%v want=%v", tc.id, status.Code(err), tc.code)
		}
		if tc.code == codes.OK {
			m := resp.GetManga()
			if m.GetId() != tc.id || m.GetTitle() != "One Piece" || len(m.GetGenres()) == 0 {
				t.Fatalf("unexpected manga: %v", m)
			}
		}
		t.Logf("id=%q status=%v", tc.id, status.Code(err))
	}
}

func TestUpdateChaptersRPC(t *testing.T) {
	db, _ := seededTestDB(t)
	client := startTestCatalog(t, db)
	for _, tc := range []struct {
		name, id        string
		total, previous int32
		code            codes.Code
	}{
		{"increase", "one-piece", 1101, 1100, codes.OK},
		{"equal", "one-piece", 1101, 1101, codes.OK},
		{"decrease", "one-piece", 1100, 0, codes.InvalidArgument},
		{"negative", "one-piece", -1, 0, codes.InvalidArgument},
		{"missing", "missing-manga-xyz", 10, 0, codes.NotFound},
		{"empty_id", "", 10, 0, codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resp, err := client.UpdateChapters(ctx, &catalogpb.UpdateChaptersRequest{Id: tc.id, TotalChapters: tc.total})
			if status.Code(err) != tc.code {
				t.Fatalf("status=%v want=%v err=%v", status.Code(err), tc.code, err)
			}
			if tc.code == codes.OK && (resp.GetPreviousTotal() != tc.previous || resp.GetManga().GetTotalChapters() != tc.total) {
				t.Fatalf("unexpected response: %v", resp)
			}
			t.Logf("status=%v previous=%d", status.Code(err), resp.GetPreviousTotal())
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.GetManga(ctx, &catalogpb.GetMangaRequest{Id: "one-piece"})
	if err != nil || resp.GetManga().GetTotalChapters() != 1101 {
		t.Fatalf("update not preserved: %v %v", resp, err)
	}
}

func TestCatalogRPCPersistence(t *testing.T) {
	db, path := seededTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t.Run("before_restart", func(t *testing.T) {
		client := startTestCatalog(t, db)
		resp, err := client.UpdateChapters(ctx, &catalogpb.UpdateChaptersRequest{Id: "one-piece", TotalChapters: 1102})
		if err != nil || resp.GetPreviousTotal() != 1100 {
			t.Fatalf("update: %v %v", resp, err)
		}
	})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	n, err := SeedIfEmpty(ctx, reopened, "missing-seed.json")
	if err != nil || n != 0 {
		t.Fatalf("reseed: %d %v", n, err)
	}
	t.Run("after_restart", func(t *testing.T) {
		client := startTestCatalog(t, reopened)
		resp, err := client.GetManga(ctx, &catalogpb.GetMangaRequest{Id: "one-piece"})
		if err != nil || resp.GetManga().GetTotalChapters() != 1102 {
			t.Fatalf("persisted response: %v %v", resp, err)
		}
		t.Log("chapter count 1102 survived database and gRPC server restart")
	})
}
