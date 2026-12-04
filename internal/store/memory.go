package store

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
	"github.com/qi-1021/signal-map-server/internal/score"
)

type Memory struct {
	mu           sync.RWMutex
	contributors map[string]domain.Contributor
	observations map[string]string
	cells        map[string]domain.CellContribution
	federated    map[string][]domain.CellAggregate
}

func NewMemory() *Memory {
	return &Memory{
		contributors: make(map[string]domain.Contributor),
		observations: make(map[string]string),
		cells:        make(map[string]domain.CellContribution),
		federated:    make(map[string][]domain.CellAggregate),
	}
}

func (m *Memory) RegisterContributor(_ context.Context, c domain.Contributor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.contributors[c.ID]; ok {
		if !bytes.Equal(old.PublicKey, c.PublicKey) {
			return fmt.Errorf("contributor id already bound to another key")
		}
		c.CreatedAt = old.CreatedAt
	}
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.LastSeenAt = now
	m.contributors[c.ID] = c
	return nil
}

func (m *Memory) Contributor(_ context.Context, id string) (domain.Contributor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.contributors[id]
	if !ok {
		return domain.Contributor{}, ErrNotFound
	}
	return c, nil
}

func (m *Memory) Ingest(_ context.Context, contributorID string, observations []domain.Observation) (domain.IngestResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.contributors[contributorID]; !ok {
		return domain.IngestResult{}, ErrNotFound
	}
	res := domain.IngestResult{}
	now := time.Now().UTC()
	for _, obs := range observations {
		if _, ok := m.observations[obs.ObsID]; ok {
			res.Rejected++
			continue
		}
		m.observations[obs.ObsID] = contributorID
		res.Accepted++
		obs.ReceivedAt = now
		if !obs.RAT.IsMapLayer() {
			continue
		}
		s, metrics := score.Compute(obs)
		obs.Score = s
		key := cellKey(contributorID, obs.H3R9, obs.Carrier, obs.RAT)
		old, exists := m.cells[key]
		if exists && !obs.CapturedAt.After(old.CapturedAt) {
			res.Superseded++
			continue
		}
		conf := 1.0
		if obs.AccuracyM == nil || *obs.AccuracyM > 50 {
			conf *= 0.5
		}
		if obs.Flags.VPN {
			conf *= 0.5
		}
		if obs.Flags.Transition {
			conf *= 0.8
		}
		m.cells[key] = domain.CellContribution{
			ContributorID: contributorID,
			H3R9:          obs.H3R9,
			Carrier:       obs.Carrier,
			RAT:           obs.RAT,
			ObsID:         obs.ObsID,
			CapturedAt:    obs.CapturedAt,
			Score:         s,
			ScoreVersion:  score.Version,
			DownMbps:      metrics.DownMbps,
			UpMbps:        metrics.UpMbps,
			LatencyMS:     metrics.LatencyMS,
			JitterMS:      metrics.JitterMS,
			LossPct:       metrics.LossPct,
			RSRPDBm:       obs.Signal.RSRPDBm,
			Confidence:    conf,
			UpdatedAt:     now,
		}
	}
	return res, nil
}

func (m *Memory) LocalAggregates(_ context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error) {
	m.mu.RLock()
	cells := make([]domain.CellContribution, 0, len(m.cells))
	for _, c := range m.cells {
		cells = append(cells, c)
	}
	m.mu.RUnlock()
	return buildAggregates(cells, filter, time.Now().UTC()), nil
}

func (m *Memory) Aggregates(ctx context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error) {
	local, err := m.LocalAggregates(ctx, filter)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	remote := make([]domain.CellAggregate, 0)
	for _, cells := range m.federated {
		remote = append(remote, cells...)
	}
	m.mu.RUnlock()
	return mergeAggregates(local, remote, filter, time.Now().UTC()), nil
}

func (m *Memory) ReplaceFederatedAggregates(_ context.Context, origin string, cells []domain.CellAggregate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.federated[origin] = append([]domain.CellAggregate(nil), cells...)
	return nil
}

func (m *Memory) CellDetail(_ context.Context, h3 string, filter domain.MapFilter) (domain.CellAggregate, error) {
	aggregates, err := m.Aggregates(context.Background(), filter)
	if err != nil {
		return domain.CellAggregate{}, err
	}
	for _, a := range aggregates {
		if a.H3R9 == h3 {
			return a, nil
		}
	}
	return domain.CellAggregate{}, ErrNotFound
}

func (m *Memory) DeleteContributor(_ context.Context, contributorID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.contributors[contributorID]; !ok {
		return ErrNotFound
	}
	delete(m.contributors, contributorID)
	for key, cell := range m.cells {
		if cell.ContributorID == contributorID {
			delete(m.cells, key)
		}
	}
	for obsID, owner := range m.observations {
		if owner == contributorID {
			delete(m.observations, obsID)
		}
	}
	return nil
}

func (m *Memory) Close() {}

func cellKey(contributorID, h3, carrier string, rat domain.RAT) string {
	return contributorID + "|" + h3 + "|" + carrier + "|" + string(rat)
}
