package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"mangahub/internal/catalogpb"
	"mangahub/internal/contracts"
)

// CatalogClient owns a reusable connection to the separate catalog process.
// The demo uses plaintext gRPC on a trusted local network, not public transport.
type CatalogClient struct {
	conn    *grpc.ClientConn
	rpc     catalogpb.CatalogServiceClient
	timeout time.Duration
}

func NewCatalogClient(address string, timeout time.Duration) (*CatalogClient, error) {
	if strings.TrimSpace(address) == "" || timeout <= 0 {
		return nil, errors.New("catalog address and positive gRPC timeout are required")
	}
	// NewClient connects lazily; backend health/auth must work when catalog is down.
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &CatalogClient{conn: conn, rpc: catalogpb.NewCatalogServiceClient(conn), timeout: timeout}, nil
}

func (cl *CatalogClient) Close() error { return cl.conn.Close() }

func (cl *CatalogClient) Search(ctx context.Context, query string, limit int32) ([]contracts.Manga, error) {
	ctx, cancel := context.WithTimeout(ctx, cl.timeout)
	defer cancel()
	res, err := cl.rpc.SearchManga(ctx, &catalogpb.SearchMangaRequest{Query: query, Limit: limit})
	if err != nil {
		return nil, err
	}
	// Allocate a non-nil slice so empty results are encoded as [] rather than null.
	items := make([]contracts.Manga, 0, len(res.GetManga()))
	for _, m := range res.GetManga() {
		if m == nil {
			return nil, status.Error(codes.Internal, "invalid catalog response")
		}
		items = append(items, toHTTPManga(m))
	}
	return items, nil
}

// Get is also the integration seam for Phase 4 chapter validation.
func (cl *CatalogClient) Get(ctx context.Context, id string) (contracts.Manga, error) {
	ctx, cancel := context.WithTimeout(ctx, cl.timeout)
	defer cancel()
	res, err := cl.rpc.GetManga(ctx, &catalogpb.GetMangaRequest{Id: id})
	if err != nil {
		return contracts.Manga{}, err
	}
	if res.GetManga() == nil {
		return contracts.Manga{}, status.Error(codes.Internal, "invalid catalog response")
	}
	return toHTTPManga(res.GetManga()), nil
}

func toHTTPManga(m *catalogpb.Manga) contracts.Manga {
	return contracts.Manga{ID: m.GetId(), Title: m.GetTitle(), Author: m.GetAuthor(), Genres: append([]string{}, m.GetGenres()...), Status: m.GetStatus(), TotalChapters: int(m.GetTotalChapters()), Description: m.GetDescription()}
}

// UpdateChapters sets the total through the catalog's transactional RPC.
func (cl *CatalogClient) UpdateChapters(ctx context.Context, id string, chapter int32) (contracts.Manga, int, error) {
	ctx, cancel := context.WithTimeout(ctx, cl.timeout)
	defer cancel()
	res, err := cl.rpc.UpdateChapters(ctx, &catalogpb.UpdateChaptersRequest{Id: id, TotalChapters: chapter})
	if err != nil {
		return contracts.Manga{}, 0, err
	}
	if res.GetManga() == nil {
		return contracts.Manga{}, 0, status.Error(codes.Internal, "invalid catalog response")
	}
	return toHTTPManga(res.GetManga()), int(res.GetPreviousTotal()), nil
}
