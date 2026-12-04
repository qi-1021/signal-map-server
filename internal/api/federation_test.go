package api

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/qi-1021/signal-map-server/internal/config"
	"github.com/qi-1021/signal-map-server/internal/domain"
	"github.com/qi-1021/signal-map-server/internal/federation"
	"github.com/qi-1021/signal-map-server/internal/store"
)

func TestFederationSnapshotEndToEnd(t *testing.T) {
	priv, err := federation.LoadOrCreateKey(filepath.Join(t.TempDir(), "instance.key"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st := store.NewMemory()
	if err := st.RegisterContributor(ctx, domain.Contributor{
		ID: "sm_peer_input", PublicKey: []byte("dummy"), CarrierMCCMNC: "46000",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rsrp := -95
	ms := 35.0
	if _, err := st.Ingest(ctx, "sm_peer_input", []domain.Observation{{
		ObsID:      "c6c7e3dc-64b4-4f4c-a45b-8e5b7029e6f7",
		CapturedAt: now, H3R9: "8928308280fffff", HomeMCCMNC: "46000",
		Carrier: "CMCC", RAT: domain.RATLTE,
		Signal: domain.Signal{RSRPDBm: &rsrp},
		Probes: []domain.ProbeResult{{Kind: "ping", Ms: &ms, OK: true}},
	}}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		InstanceID:         "peer-a",
		PublicBaseURL:      "",
		MaxBodyBytes:       2 << 20,
		MapWindowDays:      90,
		MinContributors:    1,
		InstancePrivateKey: priv,
	}
	ts := httptest.NewServer(New(cfg, st).Handler())
	defer ts.Close()

	snap, err := federation.Pull(ctx, ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.InstanceID != "peer-a" || len(snap.Cells) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if err := st.ReplaceFederatedAggregates(ctx, snap.InstanceID, snap.Cells); err != nil {
		t.Fatal(err)
	}
	merged, err := st.Aggregates(ctx, domain.MapFilter{Carrier: "CMCC", RAT: domain.RATLTE, WindowDays: 90, MinN: 1})
	if err != nil || len(merged) != 1 || merged[0].N != 2 {
		t.Fatalf("unexpected merged map: %+v, %v", merged, err)
	}
}
