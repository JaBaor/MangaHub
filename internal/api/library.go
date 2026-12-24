package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mangahub/internal/contracts"
)

// MountLibrary keeps the TCP hub behind the Phase 0 interface. The hub must
// enqueue notifications without blocking on slow network clients.
func MountLibrary(r *gin.Engine, auth *Auth, repo *LibraryRepository, catalog *CatalogClient, publisher contracts.ProgressPublisher) {
	if publisher == nil {
		publisher = contracts.NopPublisher{}
	}
	group := r.Group("/api/library", auth.Middleware())
	group.GET("", func(c *gin.Context) {
		id, ok := libraryIdentity(c)
		if !ok {
			return
		}
		entries, err := repo.List(c.Request.Context(), id.UserID)
		if err != nil {
			failLibrary(c, err)
			return
		}
		// Share one overall catalog budget across the list; each Get also has its own deadline.
		ctx, cancel := context.WithTimeout(c.Request.Context(), catalog.timeout)
		defer cancel()
		for i := range entries {
			m, err := catalog.Get(ctx, entries[i].MangaID)
			if err != nil {
				failCatalog(c, err)
				return
			}
			enrichLibrary(&entries[i], m)
		}
		c.JSON(http.StatusOK, entries)
	})
	group.POST("", func(c *gin.Context) {
		id, ok := libraryIdentity(c)
		if !ok {
			return
		}
		var req contracts.AddLibraryRequest
		if !readLibraryJSON(c, &req) {
			return
		}
		req.MangaID = strings.TrimSpace(req.MangaID)
		if req.MangaID == "" || !contracts.ValidStatus(req.Status) {
			fail(c, 400, contracts.CodeInvalidInput, "manga_id and valid status are required")
			return
		}
		m, err := catalog.Get(c.Request.Context(), req.MangaID)
		if err != nil {
			failCatalog(c, err)
			return
		}
		e, err := repo.Add(c.Request.Context(), id.UserID, m.ID, req.Status)
		if err != nil {
			failLibrary(c, err)
			return
		}
		enrichLibrary(&e, m)
		c.JSON(http.StatusCreated, e)
	})
	group.PUT("/:mangaId/progress", func(c *gin.Context) {
		id, ok := libraryIdentity(c)
		if !ok {
			return
		}
		// A pointer distinguishes an omitted/null chapter from an explicit chapter zero.
		var req struct {
			CurrentChapter *int   `json:"current_chapter"`
			Status         string `json:"status,omitempty"`
		}
		if !readLibraryJSON(c, &req) {
			return
		}
		mangaID := strings.TrimSpace(c.Param("mangaId"))
		if mangaID == "" || req.CurrentChapter == nil || *req.CurrentChapter < 0 || (req.Status != "" && !contracts.ValidStatus(req.Status)) {
			fail(c, 400, contracts.CodeInvalidInput, "manga_id, non-negative current_chapter and optional valid status are required")
			return
		}
		m, err := catalog.Get(c.Request.Context(), mangaID)
		if err != nil {
			failCatalog(c, err)
			return
		}
		if *req.CurrentChapter > m.TotalChapters {
			fail(c, 400, contracts.CodeInvalidInput, fmt.Sprintf("chapter must be between 0 and %d", m.TotalChapters))
			return
		}
		e, err := repo.Update(c.Request.Context(), id.UserID, m.ID, *req.CurrentChapter, req.Status)
		if err != nil {
			failLibrary(c, err)
			return
		}
		// Commit succeeded. A notification failure must not undo the stored progress
		// or tell a client to retry a write that has already succeeded.
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 250*time.Millisecond)
		err = publisher.PublishProgress(pubCtx, id.UserID, c.GetHeader("X-Session-ID"), contracts.NewProgressUpdated(e.MangaID, e.CurrentChapter, e.Version))
		cancel()
		if err != nil {
			log.Printf("library: progress saved; publish failed: %v", err)
		}
		enrichLibrary(&e, m)
		c.JSON(http.StatusOK, e)
	})
	group.DELETE("/:mangaId", func(c *gin.Context) {
		id, ok := libraryIdentity(c)
		if !ok {
			return
		}
		mangaID := strings.TrimSpace(c.Param("mangaId"))
		if mangaID == "" {
			fail(c, 400, contracts.CodeInvalidInput, "manga_id is required")
			return
		}
		if err := repo.Remove(c.Request.Context(), id.UserID, mangaID); err != nil {
			failLibrary(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func libraryIdentity(c *gin.Context) (Identity, bool) {
	id, ok := CurrentIdentity(c)
	if !ok || id.UserID <= 0 {
		fail(c, 401, contracts.CodeUnauthenticated, "authentication required")
		return Identity{}, false
	}
	return id, true
}

func enrichLibrary(e *contracts.LibraryEntry, m contracts.Manga) {
	e.Title = m.Title
	e.TotalChapters = m.TotalChapters
}

func readLibraryJSON(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(dst); err != nil {
		fail(c, 400, contracts.CodeInvalidInput, "invalid JSON body")
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		fail(c, 400, contracts.CodeInvalidInput, "expected one JSON object")
		return false
	}
	return true
}

func failLibrary(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errLibraryDuplicate):
		fail(c, 409, contracts.CodeConflict, "manga already in library")
	case errors.Is(err, sql.ErrNoRows):
		fail(c, 403, contracts.CodeForbidden, "manga not in your library")
	default:
		log.Printf("library: database operation failed: %v", err)
		fail(c, 500, contracts.CodeInternal, "library operation failed")
	}
}
