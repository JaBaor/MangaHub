package api

import (
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"mangahub/internal/contracts"
)

// MountDiscovery adds authenticated read-only routes without changing Phase 2.
func MountDiscovery(r *gin.Engine, auth *Auth, catalog *CatalogClient) {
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
		m, err := catalog.Get(c.Request.Context(), id)
		if err != nil {
			failCatalog(c, err)
			return
		}
		c.JSON(http.StatusOK, m)
	})
}

// failCatalog maps gRPC failures to the agreed HTTP JSON error contract.
func failCatalog(c *gin.Context, err error) {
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
