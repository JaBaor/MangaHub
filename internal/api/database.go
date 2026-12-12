package api

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `CREATE TABLE IF NOT EXISTS users (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 username TEXT NOT NULL UNIQUE,
 password_hash TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE IF NOT EXISTS user_library (
 user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 manga_id TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('plan-to-read','reading','completed')),
 current_chapter INTEGER NOT NULL DEFAULT 0 CHECK(current_chapter >= 0),
 version INTEGER NOT NULL DEFAULT 1 CHECK(version >= 1),
 updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 UNIQUE(user_id,manga_id)
);`

// OpenDatabase owns only backend tables, never the catalog database.
func OpenDatabase(ctx context.Context, path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Serialize SQLite operations; each query releases its connection before another begins.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err == nil {
		_, err = db.ExecContext(ctx, "PRAGMA busy_timeout = 5000")
	}
	if err == nil {
		_, err = db.ExecContext(ctx, schema)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize backend database: %w", err)
	}
	return db, nil
}
