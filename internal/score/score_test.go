package score

import (
	"testing"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

func TestComputeGoodAndBad(t *testing.T) {
	rsrp := -80
	down := 120.0
	up := 30.0
	ms := 22.0
	loss := 0.2
	good := domain.Observation{
		RAT:    domain.RATNRSA,
		Signal: domain.Signal{RSRPDBm: &rsrp},
		Probes: []domain.ProbeResult{
			{Kind: "ping", Ms: &ms, OK: true},
			{Kind: "down", Mbps: &down, OK: true},
			{Kind: "up", Mbps: &up, OK: true},
			{Kind: "udp_loss", LossPct: &loss, OK: true},
		},
	}
	goodScore, goodMetrics := Compute(good)
	if goodScore < 70 {
		t.Fatalf("good score = %.1f, want >= 70", goodScore)
	}
	if goodMetrics.DownMbps == nil || *goodMetrics.DownMbps != 120 {
		t.Fatalf("unexpected metrics: %+v", goodMetrics)
	}

	badDown := 0.3
	badUp := 0.1
	badMs := 290.0
	badLoss := 40.0
	badRSRP := -135
	bad := domain.Observation{
		RAT:    domain.RATLTE,
		Signal: domain.Signal{RSRPDBm: &badRSRP},
		Probes: []domain.ProbeResult{
			{Kind: "ping", Ms: &badMs, OK: true},
			{Kind: "down", Mbps: &badDown, OK: true},
			{Kind: "up", Mbps: &badUp, OK: true},
			{Kind: "udp_loss", LossPct: &badLoss, OK: true},
		},
	}
	badScore, _ := Compute(bad)
	if badScore >= goodScore {
		t.Fatalf("bad score %.1f should be below good score %.1f", badScore, goodScore)
	}
}

func TestAllProbesFailed(t *testing.T) {
	rsrp := -90
	obs := domain.Observation{
		RAT:    domain.RATLTE,
		Signal: domain.Signal{RSRPDBm: &rsrp},
		Probes: []domain.ProbeResult{
			{Kind: "ping", OK: false},
			{Kind: "down", OK: false},
		},
	}
	got, _ := Compute(obs)
	if got != 0 {
		t.Fatalf("score = %.1f, want 0 when all probes failed", got)
	}
}

func TestInternetFalseForcesZero(t *testing.T) {
	internet := false
	rsrp := -80
	down := 100.0
	obs := domain.Observation{
		RAT:    domain.RATNRSA,
		Signal: domain.Signal{RSRPDBm: &rsrp},
		Flags:  domain.Flags{InternetOK: &internet},
		Probes: []domain.ProbeResult{{Kind: "http_head", OK: true}, {Kind: "down", Mbps: &down, OK: true}},
	}
	got, _ := Compute(obs)
	if got != 0 {
		t.Fatalf("score = %.1f, want 0 when internet_ok=false", got)
	}
}
