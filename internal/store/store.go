package store

import (
	"context"
	"errors"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

var ErrNotFound = errors.New("not found")

type Store interface {
	RegisterContributor(ctx context.Context, c domain.Contributor) error
	Contributor(ctx context.Context, id string) (domain.Contributor, error)
	Ingest(ctx context.Context, contributorID string, observations []domain.Observation) (domain.IngestResult, error)
	Aggregates(ctx context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error)
	LocalAggregates(ctx context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error)
	ReplaceFederatedAggregates(ctx context.Context, origin string, cells []domain.CellAggregate) error
	CellDetail(ctx context.Context, h3 string, filter domain.MapFilter) (domain.CellAggregate, error)
	DeleteContributor(ctx context.Context, contributorID string) error
	Close()
}
