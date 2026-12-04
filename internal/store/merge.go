package store

import (
	"math"
	"sort"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
)

func mergeAggregates(local, remote []domain.CellAggregate, filter domain.MapFilter, now time.Time) []domain.CellAggregate {
	if filter.WindowDays <= 0 {
		filter.WindowDays = 90
	}
	cutoff := now.AddDate(0, 0, -filter.WindowDays)
	groups := make(map[string]domain.CellAggregate)
	for _, cells := range [][]domain.CellAggregate{local, remote} {
		for _, a := range cells {
			if a.LastCapturedAt.Before(cutoff) {
				continue
			}
			if filter.Carrier != "" && filter.Carrier != domain.CarrierAll && a.Carrier != filter.Carrier {
				continue
			}
			if !ratMatches(filter.RAT, a.RAT) {
				continue
			}
			key := a.H3R9 + "|" + a.Carrier + "|" + string(a.RAT)
			if old, ok := groups[key]; ok {
				groups[key] = weightedCombine(old, a)
			} else {
				groups[key] = a
			}
		}
	}
	out := make([]domain.CellAggregate, 0, len(groups))
	for _, a := range groups {
		if a.N < max(1, filter.MinN) {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].H3R9 == out[j].H3R9 {
			if out[i].Carrier == out[j].Carrier {
				return out[i].RAT < out[j].RAT
			}
			return out[i].Carrier < out[j].Carrier
		}
		return out[i].H3R9 < out[j].H3R9
	})
	return out
}

func weightedCombine(a, b domain.CellAggregate) domain.CellAggregate {
	na, nb := float64(max(a.N, 1)), float64(max(b.N, 1))
	total := na + nb
	wm := func(x, y float64) float64 { return (x*na + y*nb) / total }
	a.Score = wm(a.Score, b.Score)
	a.ScoreP10 = wm(a.ScoreP10, b.ScoreP10)
	a.ScoreP90 = wm(a.ScoreP90, b.ScoreP90)
	a.Confidence = wm(a.Confidence, b.Confidence)
	a.DownMbps = weightedPtr(a.DownMbps, b.DownMbps, na, nb, total)
	a.UpMbps = weightedPtr(a.UpMbps, b.UpMbps, na, nb, total)
	a.LatencyMS = weightedPtr(a.LatencyMS, b.LatencyMS, na, nb, total)
	a.JitterMS = weightedPtr(a.JitterMS, b.JitterMS, na, nb, total)
	a.LossPct = weightedPtr(a.LossPct, b.LossPct, na, nb, total)
	if a.RSRPDBm != nil || b.RSRPDBm != nil {
		va, vb := float64(valueOrZero(a.RSRPDBm)), float64(valueOrZero(b.RSRPDBm))
		v := int(math.Round(wm(va, vb)))
		a.RSRPDBm = &v
	}
	a.N += b.N
	a.ContributorN += b.ContributorN
	if b.LastCapturedAt.After(a.LastCapturedAt) {
		a.LastCapturedAt = b.LastCapturedAt
	}
	return a
}

func weightedPtr(a, b *float64, na, nb, total float64) *float64 {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	v := (*a*na + *b*nb) / total
	return &v
}

func valueOrZero(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
