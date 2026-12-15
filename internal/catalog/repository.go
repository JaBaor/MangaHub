package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mangahub/internal/catalogpb"
)

const mangaColumns = "id, title, author, genres, status, total_chapters, description"

var errChapterDecrease = errors.New("total_chapters must not be lower than the current value")

type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

type rowScanner interface{ Scan(...any) error }

func scanManga(row rowScanner) (*catalogpb.Manga, error) {
	m := &catalogpb.Manga{}
	var genres string
	if err := row.Scan(&m.Id, &m.Title, &m.Author, &genres, &m.Status, &m.TotalChapters, &m.Description); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(genres), &m.Genres); err != nil {
		return nil, fmt.Errorf("decode genres: %w", err)
	}
	return m, nil
}

// Search performs literal, case-insensitive substring matching on title,
// author, and genres. Go case conversion also supports non-ASCII titles. The small catalog
// is scanned in a deterministic order and stops as soon as the limit is met.
func (r *Repository) Search(ctx context.Context, query string, limit int) ([]*catalogpb.Manga, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+mangaColumns+" FROM manga ORDER BY title COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	result := make([]*catalogpb.Manga, 0)
	for rows.Next() {
		m, err := scanManga(rows)
		if err != nil {
			return nil, err
		}
		match := strings.Contains(strings.ToLower(m.Title), query) || strings.Contains(strings.ToLower(m.Author), query)
		if !match {
			for _, genre := range m.Genres {
				if strings.Contains(strings.ToLower(genre), query) {
					match = true
					break
				}
			}
		}
		if match {
			result = append(result, m)
			if len(result) >= limit {
				break
			}
		}
	}
	return result, rows.Err()
}

func (r *Repository) Get(ctx context.Context, id string) (*catalogpb.Manga, error) {
	return scanManga(r.db.QueryRowContext(ctx, "SELECT "+mangaColumns+" FROM manga WHERE id = ?", id))
}

// UpdateChapters reads and updates the count in one transaction so the old
// count and the new record agree. OpenDatabase serializes database access.
func (r *Repository) UpdateChapters(ctx context.Context, id string, total int32) (*catalogpb.Manga, int32, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	m, err := scanManga(tx.QueryRowContext(ctx, "SELECT "+mangaColumns+" FROM manga WHERE id = ?", id))
	if err != nil {
		return nil, 0, err
	}
	previous := m.TotalChapters
	if total < previous {
		return nil, 0, errChapterDecrease
	}
	if _, err := tx.ExecContext(ctx, "UPDATE manga SET total_chapters = ? WHERE id = ?", total, id); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	m.TotalChapters = total
	return m, previous, nil
}
