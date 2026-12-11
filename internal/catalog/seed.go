package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type seedManga struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Genres        []string `json:"genres"`
	Status        string   `json:"status"`
	TotalChapters int32    `json:"total_chapters"`
	Description   string   `json:"description"`
}

// SeedIfEmpty imports seed records atomically. Existing catalogs are untouched.
// It returns the number of records inserted, or zero if the catalog is not empty.
func SeedIfEmpty(ctx context.Context, db *sql.DB, path string) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM manga").Scan(&count); err != nil {
		return 0, err
	}
	if count != 0 {
		return 0, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read seed: %w", err)
	}
	var records []seedManga
	if err := json.Unmarshal(raw, &records); err != nil {
		return 0, fmt.Errorf("decode seed: %w", err)
	}
	if len(records) == 0 {
		return 0, fmt.Errorf("seed must contain records")
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO manga (id, title, author, genres, status, total_chapters, description) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for _, m := range records {
		if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Title) == "" || strings.TrimSpace(m.Author) == "" || len(m.Genres) == 0 || m.TotalChapters < 0 {
			return 0, fmt.Errorf("invalid seed record: %q", m.ID)
		}
		genres, err := json.Marshal(m.Genres)
		if err != nil {
			return 0, err
		}
		if _, err := stmt.ExecContext(ctx, m.ID, m.Title, m.Author, string(genres), m.Status, m.TotalChapters, m.Description); err != nil {
			return 0, fmt.Errorf("insert %q: %w", m.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(records), nil
}
