package catalog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSeedCatalog(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDatabase(ctx, filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n, err := SeedIfEmpty(ctx, db, filepath.Join("..", "..", "data", "seed_manga.json"))
	if err != nil || n < 30 {
		t.Fatalf("seeded %d: %v", n, err)
	}
	rows, err := db.QueryContext(ctx, "SELECT genres FROM manga")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	genres := map[string]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var gs []string
		if err := json.Unmarshal([]byte(raw), &gs); err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			genres[g] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(genres) < 4 {
		t.Fatalf("only %d genres", len(genres))
	}
	t.Logf("seeded %d manga across %d genres", n, len(genres))
}

func TestSeedIsIdempotentAndPersistent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "catalog.db")
	db, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	seed := filepath.Join("..", "..", "data", "seed_manga.json")
	n, err := SeedIfEmpty(ctx, db, seed)
	if err != nil || n < 30 {
		t.Fatalf("seeded %d: %v", n, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE manga SET total_chapters = total_chapters + 1 WHERE id = ?", "one-piece"); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := db.QueryRowContext(ctx, "SELECT total_chapters FROM manga WHERE id = ?", "one-piece").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	inserted, err := SeedIfEmpty(ctx, db, "missing-seed.json")
	if err != nil || inserted != 0 {
		t.Fatalf("reseed: %d, %v", inserted, err)
	}
	count, err := Count(ctx, db)
	if err != nil || count != n {
		t.Fatalf("count: %d, %v", count, err)
	}
	var after int
	if err := db.QueryRowContext(ctx, "SELECT total_chapters FROM manga WHERE id = ?", "one-piece").Scan(&after); err != nil || before != after {
		t.Fatalf("chapter persistence: %d -> %d, %v", before, after, err)
	}
}

func TestSeedRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := OpenDatabase(ctx, filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := seedManga{ID: "duplicate", Title: "Demo", Author: "Demo", Genres: []string{"Action"}, Status: "ongoing", TotalChapters: 1}
	raw, err := json.Marshal([]seedManga{m, m})
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(seed, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SeedIfEmpty(ctx, db, seed); err == nil {
		t.Fatal("expected duplicate error")
	}
	count, err := Count(ctx, db)
	if err != nil || count != 0 {
		t.Fatalf("partial seed: %d, %v", count, err)
	}
}
