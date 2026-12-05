package score

import (
	"math"
	"sort"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

const Version = "score-v2"

type Metrics struct {
	DownMbps  *float64
	UpMbps    *float64
	LatencyMS *float64
	JitterMS  *float64
	LossPct   *float64
	Signal    *float64
}

func Compute(obs domain.Observation) (float64, Metrics) {
	var latencies []float64
	var downs []float64
	var ups []float64
	var losses []float64
	hasProbe := len(obs.Probes) > 0
	hasOK := false
	hasDownProbe := false
	hasDownOK := false

	for _, p := range obs.Probes {
		if p.OK {
			hasOK = true
		}
		switch p.Kind {
		case "ping", "tcp", "tls", "ttfb", "http_head":
			if p.OK && p.Ms != nil {
				latencies = append(latencies, *p.Ms)
			}
		case "down":
			hasDownProbe = true
			if p.OK && p.Mbps != nil {
				hasDownOK = true
				downs = append(downs, *p.Mbps)
			}
		case "up":
			if p.OK && p.Mbps != nil {
				ups = append(ups, *p.Mbps)
			}
		case "udp_loss":
			if p.LossPct != nil {
				losses = append(losses, *p.LossPct)
			}
		}
	}

	m := Metrics{
		DownMbps:  medianPtr(downs),
		UpMbps:    medianPtr(ups),
		LatencyMS: medianPtr(latencies),
		LossPct:   medianPtr(losses),
	}
	if m.LatencyMS != nil {
		m.JitterMS = jitterPtr(latencies)
	}
	m.Signal = signalPtr(obs.RAT, obs.Signal.RSRPDBm)

	if obs.Flags.InternetOK != nil && !*obs.Flags.InternetOK {
		return 0, m
	}
	if hasProbe && !hasOK {
		return 0, m
	}
	if hasDownProbe && !hasDownOK {
		return 0, m
	}

	type weighted struct {
		value  *float64
		weight float64
	}
	items := []weighted{
		{normalizeDown(m.DownMbps), 0.30},
		{normalizeUp(m.UpMbps), 0.15},
		{normalizeLatency(m.LatencyMS), 0.20},
		{normalizeJitter(m.JitterMS), 0.10},
		{normalizeLoss(m.LossPct), 0.15},
		{m.Signal, 0.10},
	}
	var total, sum float64
	for _, it := range items {
		if it.value == nil {
			continue
		}
		total += *it.value * it.weight
		sum += it.weight
	}
	if sum == 0 {
		return 0, m
	}
	return math.Round(total/sum*1000) / 10, m
}

func medianPtr(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	v := median(values)
	return &v
}

func median(values []float64) float64 {
	c := append([]float64(nil), values...)
	sort.Float64s(c)
	n := len(c)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return c[n/2]
	}
	return (c[n/2-1] + c[n/2]) / 2
}

func jitterPtr(values []float64) *float64 {
	if len(values) < 2 {
		return nil
	}
	diffs := make([]float64, 0, len(values)-1)
	for i := 1; i < len(values); i++ {
		diffs = append(diffs, math.Abs(values[i]-values[i-1]))
	}
	v := median(diffs)
	return &v
}

func signalPtr(rat domain.RAT, rsrp *int) *float64 {
	if rsrp == nil {
		return nil
	}
	span := 50.0
	if rat == domain.RATNRNSA || rat == domain.RATNRSA {
		span = 60.0
	}
	v := clamp((float64(*rsrp)+140)/span, 0, 1)
	return &v
}

func normalizeDown(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	x := math.Log10(1+*v) / math.Log10(101)
	x = clamp(x, 0, 1)
	return &x
}

func normalizeUp(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	x := math.Log10(1+*v) / math.Log10(31)
	x = clamp(x, 0, 1)
	return &x
}

func normalizeLatency(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	x := (250 - *v) / 220
	x = clamp(x, 0, 1)
	return &x
}

func normalizeJitter(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	x := 1 - *v/80
	x = clamp(x, 0, 1)
	return &x
}

func normalizeLoss(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	x := 1 - *v/100
	x = clamp(x, 0, 1)
	return &x
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
