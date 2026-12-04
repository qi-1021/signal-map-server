package store

import (
	"context"
	"testing"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

func TestMemoryFederatedAggregatesMerge(t *testing.T) {
	ctx := context.Background()
	st := NewMemory()
	if err := st.RegisterContributor(ctx, domain.Contributor{
		ID: "sm_local", PublicKey: []byte("local"), CarrierMCCMNC: "46000",
	}); err != nil {
		t.Fatal(err)
	}
	rsrp := -95
	down := 20.0
	ms := 40.0
	now := time.Now().UTC()
	if _, err := st.Ingest(ctx, "sm_local", []domain.Observation{{
		ObsID:      "c6c7e3dc-64b4-4f4c-a45b-8e5b7029e6f7",
		CapturedAt: now, H3R9: "8928308280fffff", HomeMCCMNC: "46000",
		Carrier: "CMCC", RAT: domain.RATLTE,
		Signal: domain.Signal{RSRPDBm: &rsrp},
		Probes: []domain.ProbeResult{
			{Kind: "ping", Ms: &ms, OK: true},
			{Kind: "down", Mbps: &down, OK: true},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFederatedAggregates(ctx, "peer-a", []domain.CellAggregate{{
		H3R9: "8928308280fffff", Carrier: "CMCC", RAT: domain.RATLTE,
		N: 3, ContributorN: 3, Score: 80, ScoreP10: 60, ScoreP90: 90,
		Confidence: 0.9, LastCapturedAt: now,
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Aggregates(ctx, domain.MapFilter{
		Carrier: "CMCC", RAT: domain.RATLTE, WindowDays: 90, MinN: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d cells", len(got))
	}
	if got[0].N != 4 || got[0].ContributorN != 4 {
		t.Fatalf("unexpected merged n: %+v", got[0])
	}
	local, err := st.LocalAggregates(ctx, domain.MapFilter{
		Carrier: "CMCC", RAT: domain.RATLTE, WindowDays: 90, MinN: 1,
	})
	if err != nil || len(local) != 1 || local[0].N != 1 {
		t.Fatalf("local aggregate changed: %+v, %v", local, err)
	}
}
