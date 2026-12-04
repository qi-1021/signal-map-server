package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/qi-1021/signal-map-server/internal/domain"
	"github.com/qi-1021/signal-map-server/internal/geo"
	"github.com/qi-1021/signal-map-server/internal/score"
)

type Postgres struct {
	pool *pgxpool.Pool
}

func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) RegisterContributor(ctx context.Context, c domain.Contributor) error {
	tag, err := p.pool.Exec(ctx, `
		insert into contributors (
			contributor_id, public_key, key_algo, carrier_mccmnc, sim_slot,
			device_manufacturer, device_model, app_version, created_at, last_seen_at
		) values ($1,$2,$3,$4,$5,$6,$7,$8,now(),now())
		on conflict (contributor_id) do update set
			last_seen_at = now(),
			app_version = excluded.app_version
		where contributors.public_key = excluded.public_key`,
		c.ID, c.PublicKey, c.KeyAlgo, c.CarrierMCCMNC, c.SimSlot,
		c.DeviceManufacturer, c.DeviceModel, c.AppVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("contributor id already bound to another key")
	}
	return nil
}

func (p *Postgres) Contributor(ctx context.Context, id string) (domain.Contributor, error) {
	var c domain.Contributor
	err := p.pool.QueryRow(ctx, `
		select contributor_id, public_key, key_algo, carrier_mccmnc, sim_slot,
		       coalesce(device_manufacturer,''), coalesce(device_model,''),
		       coalesce(app_version,''), created_at, last_seen_at
		from contributors where contributor_id = $1 and disabled_at is null`, id).
		Scan(&c.ID, &c.PublicKey, &c.KeyAlgo, &c.CarrierMCCMNC, &c.SimSlot,
			&c.DeviceManufacturer, &c.DeviceModel, &c.AppVersion, &c.CreatedAt, &c.LastSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Contributor{}, ErrNotFound
	}
	return c, err
}

func (p *Postgres) Ingest(ctx context.Context, contributorID string, observations []domain.Observation) (domain.IngestResult, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return domain.IngestResult{}, err
	}
	defer tx.Rollback(ctx)

	res := domain.IngestResult{}
	now := time.Now().UTC()
	for _, obs := range observations {
		h3int, err := geo.ToInt64(obs.H3R9)
		if err != nil {
			res.Rejected++
			continue
		}
		s, metrics := score.Compute(obs)
		obs.Score = s
		probes, _ := json.Marshal(obs.Probes)
		flags, _ := json.Marshal(obs.Flags)
		tag, err := tx.Exec(ctx, `
			insert into observations (
				obs_id, contributor_id, captured_at, h3_r9, accuracy_m,
				home_mccmnc, serving_plmn, carrier, rat, band,
				rsrp_dbm, rsrq_db, sinr_db, signal_level, score,
				score_version, data_used_bytes, flags, probes, received_at
			) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
			on conflict (obs_id, captured_at) do nothing`,
			obs.ObsID, contributorID, obs.CapturedAt, h3int, obs.AccuracyM,
			obs.HomeMCCMNC, obs.ServingPLMN, obs.Carrier, string(obs.RAT), obs.Band,
			obs.Signal.RSRPDBm, obs.Signal.RSRQDB, obs.Signal.SINRDB, obs.Signal.SignalLevel,
			s, score.Version, obs.DataUsedBytes, flags, probes, now)
		if err != nil {
			return res, err
		}
		if tag.RowsAffected() == 0 {
			res.Rejected++
			continue
		}
		res.Accepted++
		if !obs.RAT.IsMapLayer() {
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
		tag, err = tx.Exec(ctx, `
			insert into cell_contributions (
				contributor_id, h3_r9, carrier, rat, obs_id, captured_at,
				score, score_version, down_mbps, up_mbps, latency_ms,
				jitter_ms, loss_pct, rsrp_dbm, confidence, updated_at
			) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,now())
			on conflict (contributor_id, h3_r9, carrier, rat) do update set
				obs_id = excluded.obs_id,
				captured_at = excluded.captured_at,
				score = excluded.score,
				score_version = excluded.score_version,
				down_mbps = excluded.down_mbps,
				up_mbps = excluded.up_mbps,
				latency_ms = excluded.latency_ms,
				jitter_ms = excluded.jitter_ms,
				loss_pct = excluded.loss_pct,
				rsrp_dbm = excluded.rsrp_dbm,
				confidence = excluded.confidence,
				updated_at = now()
			where excluded.captured_at > cell_contributions.captured_at`,
			contributorID, h3int, obs.Carrier, string(obs.RAT), obs.ObsID, obs.CapturedAt,
			s, score.Version, metrics.DownMbps, metrics.UpMbps, metrics.LatencyMS,
			metrics.JitterMS, metrics.LossPct, obs.Signal.RSRPDBm, conf)
		if err != nil {
			return res, err
		}
		if tag.RowsAffected() == 0 {
			res.Superseded++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	return res, nil
}

func (p *Postgres) LocalAggregates(ctx context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error) {
	if filter.WindowDays <= 0 {
		filter.WindowDays = 90
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -filter.WindowDays)
	rows, err := p.pool.Query(ctx, `
		select contributor_id, h3_r9, carrier, rat, obs_id, captured_at,
		       score, score_version, down_mbps, up_mbps, latency_ms,
		       jitter_ms, loss_pct, rsrp_dbm, confidence, updated_at
		from cell_contributions
		where captured_at >= $1`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cells []domain.CellContribution
	for rows.Next() {
		var c domain.CellContribution
		var h3int int64
		var rat string
		if err := rows.Scan(&c.ContributorID, &h3int, &c.Carrier, &rat, &c.ObsID, &c.CapturedAt,
			&c.Score, &c.ScoreVersion, &c.DownMbps, &c.UpMbps, &c.LatencyMS,
			&c.JitterMS, &c.LossPct, &c.RSRPDBm, &c.Confidence, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.H3R9 = geo.FromInt64(h3int)
		c.RAT = domain.RAT(rat)
		cells = append(cells, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return buildAggregates(cells, filter, time.Now().UTC()), nil
}

func (p *Postgres) Aggregates(ctx context.Context, filter domain.MapFilter) ([]domain.CellAggregate, error) {
	local, err := p.LocalAggregates(ctx, filter)
	if err != nil {
		return nil, err
	}
	if filter.WindowDays <= 0 {
		filter.WindowDays = 90
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -filter.WindowDays)
	rows, err := p.pool.Query(ctx, `
		select h3_r9, carrier, rat, n, contributor_n, score, score_p10, score_p90,
		       down_mbps, up_mbps, latency_ms, jitter_ms, loss_pct, rsrp_dbm,
		       confidence, last_captured_at
		from federated_cell_stats where last_captured_at >= $1`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var remote []domain.CellAggregate
	for rows.Next() {
		var a domain.CellAggregate
		var h3int int64
		var rat string
		if err := rows.Scan(&h3int, &a.Carrier, &rat, &a.N, &a.ContributorN,
			&a.Score, &a.ScoreP10, &a.ScoreP90, &a.DownMbps, &a.UpMbps,
			&a.LatencyMS, &a.JitterMS, &a.LossPct, &a.RSRPDBm, &a.Confidence,
			&a.LastCapturedAt); err != nil {
			return nil, err
		}
		a.H3R9 = geo.FromInt64(h3int)
		a.RAT = domain.RAT(rat)
		lat, lng, err := geo.Center(a.H3R9)
		if err == nil {
			a.Latitude, a.Longitude = lat, lng
		}
		remote = append(remote, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return mergeAggregates(local, remote, filter, time.Now().UTC()), nil
}

func (p *Postgres) ReplaceFederatedAggregates(ctx context.Context, origin string, cells []domain.CellAggregate) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from federated_cell_stats where origin_instance=$1`, origin); err != nil {
		return err
	}
	for _, a := range cells {
		h3int, err := geo.ToInt64(a.H3R9)
		if err != nil {
			continue
		}
		if _, err := tx.Exec(ctx, `
			insert into federated_cell_stats (
				origin_instance, h3_r9, carrier, rat, window_days, n, contributor_n,
				score, score_p10, score_p90, down_mbps, up_mbps, latency_ms,
				jitter_ms, loss_pct, rsrp_dbm, confidence, last_captured_at, updated_at
			) values ($1,$2,$3,$4,90,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,now())`,
			origin, h3int, a.Carrier, string(a.RAT), a.N, a.ContributorN,
			a.Score, a.ScoreP10, a.ScoreP90, a.DownMbps, a.UpMbps, a.LatencyMS,
			a.JitterMS, a.LossPct, a.RSRPDBm, a.Confidence, a.LastCapturedAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (p *Postgres) CellDetail(ctx context.Context, h3 string, filter domain.MapFilter) (domain.CellAggregate, error) {
	aggregates, err := p.Aggregates(ctx, filter)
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

func (p *Postgres) DeleteContributor(ctx context.Context, contributorID string) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from cell_contributions where contributor_id=$1`, contributorID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from observations where contributor_id=$1`, contributorID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `delete from contributors where contributor_id=$1`, contributorID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

func (p *Postgres) Close() {
	p.pool.Close()
}
