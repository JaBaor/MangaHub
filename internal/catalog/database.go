// Package catalog owns the manga catalog database and service logic.
package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `CREATE TABLE IF NOT EXISTS manga (
 id TEXT PRIMARY KEY NOT NULL,
 title TEXT NOT NULL,
 author TEXT NOT NULL,
 genres TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('ongoing','completed','hiatus')),
 total_chapters INTEGER NOT NULL CHECK (total_chapters >= 0 AND total_chapters <= 2147483647),
 description TEXT NOT NULL
);`

// OpenDatabase opens SQLite and creates the schema if needed.
func OpenDatabase(ctx context.Context, path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Serialize access to this small catalog to avoid competing SQLite writers.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize schema: %w", err)
	}
	return db, nil
}

// Count returns the number of records currently stored.
func Count(ctx context.Context, db *sql.DB) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM manga").Scan(&n)
	return n, err
}
