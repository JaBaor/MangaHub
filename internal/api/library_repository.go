package api

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"mangahub/internal/contracts"
)

var errLibraryDuplicate = errors.New("manga already in library")

type LibraryRepository struct{ db *sql.DB }

func NewLibraryRepository(db *sql.DB) *LibraryRepository { return &LibraryRepository{db: db} }

const libraryColumns = "manga_id, status, current_chapter, version, updated_at"

func scanLibrary(row interface{ Scan(...any) error }) (contracts.LibraryEntry, error) {
	var e contracts.LibraryEntry
	err := row.Scan(&e.MangaID, &e.Status, &e.CurrentChapter, &e.Version, &e.UpdatedAt)
	return e, err
}

// List closes the SQL rows before the handler performs any network requests.
func (r *LibraryRepository) List(ctx context.Context, userID int64) ([]contracts.LibraryEntry, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+libraryColumns+" FROM user_library WHERE user_id = ? ORDER BY manga_id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]contracts.LibraryEntry, 0)
	for rows.Next() {
		e, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (r *LibraryRepository) Add(ctx context.Context, userID int64, mangaID, readingStatus string) (contracts.LibraryEntry, error) {
	e, err := scanLibrary(r.db.QueryRowContext(ctx, `INSERT INTO user_library(user_id,manga_id,status,current_chapter,version,updated_at)
 VALUES(?,?,?,0,1,?) ON CONFLICT(user_id,manga_id) DO NOTHING RETURNING `+libraryColumns,
		userID, mangaID, readingStatus, time.Now().UTC().Format(time.RFC3339Nano)))
	if errors.Is(err, sql.ErrNoRows) {
		return e, errLibraryDuplicate
	}
	return e, err
}

// Update uses an atomic SQL update and explicit commit. Version increments even
// when the requested chapter is unchanged; an omitted status preserves it.
func (r *LibraryRepository) Update(ctx context.Context, userID int64, mangaID string, chapter int, readingStatus string) (contracts.LibraryEntry, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return contracts.LibraryEntry{}, err
	}
	defer tx.Rollback()
	e, err := scanLibrary(tx.QueryRowContext(ctx, `UPDATE user_library SET current_chapter=?,
 status=CASE WHEN ?='' THEN status ELSE ? END, version=version+1, updated_at=?
 WHERE user_id=? AND manga_id=? RETURNING `+libraryColumns,
		chapter, readingStatus, readingStatus, time.Now().UTC().Format(time.RFC3339Nano), userID, mangaID))
	if err != nil {
		return contracts.LibraryEntry{}, err
	}
	if err = tx.Commit(); err != nil {
		return contracts.LibraryEntry{}, err
	}
	return e, nil
}

func (r *LibraryRepository) Remove(ctx context.Context, userID int64, mangaID string) error {
	var removedMangaID string
	err := r.db.QueryRowContext(ctx,
		`DELETE FROM user_library WHERE user_id=? AND manga_id=? RETURNING manga_id`,
		userID, mangaID).Scan(&removedMangaID)
	return err
}
