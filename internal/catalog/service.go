package catalog

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"mangahub/internal/catalogpb"
)

type Service struct {
	catalogpb.UnimplementedCatalogServiceServer
	repo *Repository
}

func NewService(repo *Repository) *Service { return &Service{repo: repo} }

func repositoryError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return status.FromContextError(ctx.Err()).Err()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	case errors.Is(err, sql.ErrNoRows):
		return status.Error(codes.NotFound, "manga not found")
	case errors.Is(err, errChapterDecrease):
		return status.Error(codes.InvalidArgument, errChapterDecrease.Error())
	default:
		log.Printf("catalog: database operation failed: %v", err)
		return status.Error(codes.Internal, "catalog database operation failed")
	}
}

func (s *Service) SearchManga(ctx context.Context, req *catalogpb.SearchMangaRequest) (*catalogpb.SearchMangaResponse, error) {
	limit := req.GetLimit()
	if limit < 0 || limit > 100 {
		return nil, status.Error(codes.InvalidArgument, "limit must be between 0 and 100")
	}
	if limit == 0 {
		limit = 50
	}
	items, err := s.repo.Search(ctx, req.GetQuery(), int(limit))
	if err != nil {
		return nil, repositoryError(ctx, err)
	}
	return &catalogpb.SearchMangaResponse{Manga: items}, nil
}

func (s *Service) GetManga(ctx context.Context, req *catalogpb.GetMangaRequest) (*catalogpb.GetMangaResponse, error) {
	id := strings.TrimSpace(req.GetId())
	if id == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}
	m, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, repositoryError(ctx, err)
	}
	return &catalogpb.GetMangaResponse{Manga: m}, nil
}

func (s *Service) UpdateChapters(ctx context.Context, req *catalogpb.UpdateChaptersRequest) (*catalogpb.UpdateChaptersResponse, error) {
	id := strings.TrimSpace(req.GetId())
	if id == "" {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}
	total := req.GetTotalChapters()
	if total < 0 {
		return nil, status.Error(codes.InvalidArgument, "total_chapters must be non-negative")
	}
	m, previous, err := s.repo.UpdateChapters(ctx, id, total)
	if err != nil {
		return nil, repositoryError(ctx, err)
	}
	return &catalogpb.UpdateChaptersResponse{Manga: m, PreviousTotal: previous}, nil
}
