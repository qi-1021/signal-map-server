package store

import (
	"sort"
	"time"

	"github.com/qi-1021/signal-map-server/internal/domain"
	"github.com/qi-1021/signal-map-server/internal/geo"
)

func buildAggregates(cells []domain.CellContribution, filter domain.MapFilter, now time.Time) []domain.CellAggregate {
	if filter.WindowDays <= 0 {
		filter.WindowDays = 90
	}
	cutoff := now.AddDate(0, 0, -filter.WindowDays)

	type bucket struct {
		h3      string
		carrier string
		rat     domain.RAT
		values  []domain.CellContribution
	}
	groups := make(map[string]*bucket)
	for _, c := range cells {
		if c.CapturedAt.Before(cutoff) {
			continue
		}
		if filter.Carrier != "" && filter.Carrier != domain.CarrierAll && c.Carrier != filter.Carrier {
			continue
		}
		if !ratMatches(filter.RAT, c.RAT) {
			continue
		}
		carrierKey := c.Carrier
		if filter.Carrier == "" || filter.Carrier == domain.CarrierAll {
			carrierKey = domain.CarrierAll
		}
		ratKey := c.RAT
		if filter.RAT == domain.RATNRAll {
			ratKey = domain.RATNRAll
		}
		key := c.H3R9 + "|" + carrierKey + "|" + string(ratKey)
		b := groups[key]
		if b == nil {
			b = &bucket{h3: c.H3R9, carrier: carrierKey, rat: ratKey}
			groups[key] = b
		}
		b.values = append(b.values, c)
	}

	out := make([]domain.CellAggregate, 0, len(groups))
	for _, b := range groups {
		if len(b.values) < max(1, filter.MinN) {
			continue
		}
		lat, lng, err := geo.Center(b.h3)
		if err != nil {
			continue
		}
		scores := make([]float64, 0, len(b.values))
		downs := make([]float64, 0, len(b.values))
		ups := make([]float64, 0, len(b.values))
		latencies := make([]float64, 0, len(b.values))
		jitters := make([]float64, 0, len(b.values))
		losses := make([]float64, 0, len(b.values))
		signals := make([]float64, 0, len(b.values))
		var confidence float64
		var last time.Time
		for _, v := range b.values {
			scores = append(scores, v.Score)
			appendFloat(&downs, v.DownMbps)
			appendFloat(&ups, v.UpMbps)
			appendFloat(&latencies, v.LatencyMS)
			appendFloat(&jitters, v.JitterMS)
			appendFloat(&losses, v.LossPct)
			if v.RSRPDBm != nil {
				signals = append(signals, float64(*v.RSRPDBm))
			}
			confidence += v.Confidence
			if v.CapturedAt.After(last) {
				last = v.CapturedAt
			}
		}
		n := len(b.values)
		confidence = confidence / float64(n) * min(1, float64(n)/3)
		out = append(out, domain.CellAggregate{
			H3R9:           b.h3,
			Carrier:        b.carrier,
			RAT:            b.rat,
			Latitude:       lat,
			Longitude:      lng,
			N:              n,
			ContributorN:   n,
			Score:          percentile(scores, 0.5),
			ScoreP10:       percentile(scores, 0.10),
			ScoreP90:       percentile(scores, 0.90),
			DownMbps:       medianFloat(downs),
			UpMbps:         medianFloat(ups),
			LatencyMS:      medianFloat(latencies),
			JitterMS:       medianFloat(jitters),
			LossPct:        medianFloat(losses),
			RSRPDBm:        medianInt(signals),
			Confidence:     confidence,
			LastCapturedAt: last,
		})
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

func ratMatches(filter, value domain.RAT) bool {
	switch filter {
	case "", domain.RATAll:
		return true
	case domain.RATNRAll:
		return value == domain.RATNRNSA || value == domain.RATNRSA
	default:
		return filter == value
	}
}

func appendFloat(dst *[]float64, v *float64) {
	if v != nil {
		*dst = append(*dst, *v)
	}
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	c := append([]float64(nil), values...)
	sort.Float64s(c)
	if len(c) == 1 {
		return c[0]
	}
	pos := p * float64(len(c)-1)
	lo := int(pos)
	hi := lo + 1
	if hi >= len(c) {
		return c[len(c)-1]
	}
	frac := pos - float64(lo)
	return c[lo]*(1-frac) + c[hi]*frac
}

func medianFloat(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	v := percentile(values, 0.5)
	return &v
}

func medianInt(values []float64) *int {
	if len(values) == 0 {
		return nil
	}
	v := int(percentile(values, 0.5))
	return &v
}
