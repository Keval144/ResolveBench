package dns

import (
	"math"
	"sort"
	"time"

	"resolvebench/internal/models"
)

// Percentile returns the nearest-rank interpolated percentile from a sorted non-empty slice.
func Percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	pos := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	diff := float64(sorted[hi] - sorted[lo])
	return sorted[lo] + time.Duration(diff*frac)
}

// ComputeMAD computes Median Absolute Deviation around the median of a sorted non-empty slice.
func ComputeMAD(sorted []time.Duration) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	med := Percentile(sorted, 50)
	devs := make([]time.Duration, len(sorted))
	for i, d := range sorted {
		diff := d - med
		if diff < 0 {
			diff = -diff
		}
		devs[i] = diff
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i] < devs[j] })
	return Percentile(devs, 50)
}

func summarizeSamples(domain string, samples []models.QuerySample) models.DomainResult {
	res := models.DomainResult{
		Domain:   domain,
		Attempts: 0,
		Rcodes:   make(map[string]int),
	}
	if len(samples) == 0 {
		return res
	}

	lats := make([]time.Duration, 0, len(samples))
	okCount := 0
	ipSeen := make(map[string]bool)
	var minTTL uint32
	hasTTL := false

	for _, s := range samples {
		// Never count cancelled or circuit-skipped entries against success rate.
		if s.ErrClass == models.ErrCancelled || s.ErrClass == models.ErrSkipped {
			continue
		}
		res.Attempts++
		if s.RcodeName != "" {
			res.Rcodes[s.RcodeName]++
		}
		if s.ErrClass == models.ErrTimeout {
			res.Timeouts++
		}
		if s.OK {
			okCount++
			lats = append(lats, s.Latency)
			if s.MinTTL > 0 && (!hasTTL || s.MinTTL < minTTL) {
				minTTL = s.MinTTL
				hasTTL = true
			}
			for _, ip := range s.AnswerIPs {
				if !ipSeen[ip] && len(res.SampleIPs) < 4 {
					ipSeen[ip] = true
					res.SampleIPs = append(res.SampleIPs, ip)
				}
			}
		}
	}

	if res.Attempts > 0 {
		res.SuccessRate = (float64(okCount) / float64(res.Attempts)) * 100.0
	}
	res.MinTTL = minTTL

	if len(lats) == 0 {
		return res
	}

	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	var sum int64
	for _, l := range lats {
		sum += l.Nanoseconds()
	}

	res.Latencies = lats
	res.AvgLatency = time.Duration(sum / int64(len(lats)))
	res.MinLatency = lats[0]
	res.MaxLatency = lats[len(lats)-1]
	res.P50Latency = Percentile(lats, 50)
	res.P95Latency = Percentile(lats, 95)
	return res
}

func aggregateProviderSamples(r *models.ProviderResult, allSamples []time.Duration) {
	if len(allSamples) == 0 {
		r.AvgLatency = 0
		r.MinLatency = 0
		r.MaxLatency = 0
		r.P50Latency = 0
		r.P90Latency = 0
		r.P95Latency = 0
		r.P99Latency = 0
		r.JitterIQR = 0
		r.JitterMAD = 0
		return
	}

	sorted := make([]time.Duration, len(allSamples))
	copy(sorted, allSamples)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	var sum int64
	for _, d := range sorted {
		sum += d.Nanoseconds()
	}

	r.AvgLatency = time.Duration(sum / int64(len(sorted)))
	r.MinLatency = sorted[0]
	r.MaxLatency = sorted[len(sorted)-1]
	r.P50Latency = Percentile(sorted, 50)
	r.P90Latency = Percentile(sorted, 90)
	r.P95Latency = Percentile(sorted, 95)
	r.P99Latency = Percentile(sorted, 99)
	p25 := Percentile(sorted, 25)
	p75 := Percentile(sorted, 75)
	r.JitterIQR = p75 - p25
	r.JitterMAD = ComputeMAD(sorted)
}
