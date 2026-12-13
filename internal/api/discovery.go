package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"mangahub/internal/cache"
	"mangahub/internal/contracts"
)

// MountDiscovery adds authenticated read-only routes without changing Phase 2.
func MountDiscovery(r *gin.Engine, auth *Auth, catalog *CatalogClient, caches ...*cache.Details) {
	var details *cache.Details
	if len(caches) > 0 {
		details = caches[0]
	}
	group := r.Group("/api/manga", auth.Middleware())
	group.GET("", func(c *gin.Context) {
		var limit int32
		if raw, present := c.GetQuery("limit"); present {
			n, err := strconv.ParseInt(raw, 10, 32)
			if err != nil || n < 0 || n > 100 {
				fail(c, http.StatusBadRequest, contracts.CodeInvalidInput, "limit must be an integer between 0 and 100")
				return
			}
			limit = int32(n)
		}
		items, err := catalog.Search(c.Request.Context(), c.Query("q"), limit)
		if err != nil {
			failCatalog(c, err)
			return
		}
		c.JSON(http.StatusOK, items)
	})
	group.GET("/:id", func(c *gin.Context) {
		id := strings.TrimSpace(c.Param("id"))
		if id == "" {
			fail(c, http.StatusBadRequest, contracts.CodeInvalidInput, "id is required")
			return
		}
		m, hit, err := details.Read(c.Request.Context(), id, catalog.Get)
		if err != nil {
			failCatalog(c, err)
			return
		}
		if hit {
			c.Header("X-Cache", "HIT")
		} else {
			c.Header("X-Cache", "MISS")
		}
		c.JSON(http.StatusOK, m)
	})
}

// failCatalog maps gRPC failures to the agreed HTTP JSON error contract.
func failCatalog(c *gin.Context, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		err = status.FromContextError(err).Err()
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		fail(c, http.StatusBadRequest, contracts.CodeInvalidInput, "invalid catalog request")
	case codes.NotFound:
		fail(c, http.StatusNotFound, contracts.CodeNotFound, "manga not found")
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
		fail(c, http.StatusServiceUnavailable, contracts.CodeCatalogUnavailable, "catalog unavailable or request timed out")
	default:
		log.Printf("backend: catalog RPC failed: %v", err)
		fail(c, http.StatusInternalServerError, contracts.CodeInternal, "catalog request failed")
	}
}
