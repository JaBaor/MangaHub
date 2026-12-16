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
 active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
 auth_version INTEGER NOT NULL DEFAULT 1 CHECK(auth_version >= 1),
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
);
CREATE TABLE IF NOT EXISTS chat_messages (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 room TEXT NOT NULL,
 user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 username TEXT NOT NULL,
 text TEXT NOT NULL,
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_messages_room_id ON chat_messages(room,id);`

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
	if err == nil {
		err = ensureUserColumn(ctx, db, "active", `ALTER TABLE users ADD COLUMN active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1))`)
	}
	if err == nil {
		err = ensureUserColumn(ctx, db, "auth_version", `ALTER TABLE users ADD COLUMN auth_version INTEGER NOT NULL DEFAULT 1 CHECK(auth_version >= 1)`)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize backend database: %w", err)
	}
	return db, nil
}

func ensureUserColumn(ctx context.Context, db *sql.DB, column, alter string) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(users)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = db.ExecContext(ctx, alter)
	return err
}
