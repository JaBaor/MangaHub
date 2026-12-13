package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mangahub/internal/cache"
	"mangahub/internal/contracts"
)

// MountRelease protects the release endpoint with both JWT and admin checks.
func MountRelease(r *gin.Engine, auth *Auth, catalog *CatalogClient, notifier contracts.ChapterNotifier, caches ...*cache.Details) {
	var details *cache.Details
	if len(caches) > 0 {
		details = caches[0]
	}
	if notifier == nil {
		notifier = contracts.NopNotifier{}
	}
	r.POST("/api/admin/manga/:id/release", auth.Middleware(), auth.RequireAdmin(), func(c *gin.Context) {
		id := strings.TrimSpace(c.Param("id"))
		var req struct {
			Chapter *int32 `json:"chapter"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		dec := json.NewDecoder(c.Request.Body)
		if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF || id == "" || req.Chapter == nil || *req.Chapter < 1 {
			fail(c, http.StatusBadRequest, contracts.CodeInvalidInput, "id and positive integer chapter are required")
			return
		}
		m, previous, err := details.Update(c.Request.Context(), id, *req.Chapter, catalog.UpdateChapters)
		if err != nil {
			failCatalog(c, err)
			return
		}
		sent := 0
		// Equal totals are successful no-ops: do not announce the same chapter twice.
		// Once the RPC confirms a commit, a disconnected HTTP client should not
		// prevent the bounded best-effort notification attempt.
		if m.TotalChapters > previous {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), time.Second)
			sent = notifier.NotifyNewChapter(ctx, m.ID, m.TotalChapters, m.Title)
			cancel()
		}
		c.JSON(http.StatusOK, gin.H{"manga_id": m.ID, "title": m.Title, "chapter": m.TotalChapters, "previous_total": previous, "notified": sent})
	})
}
