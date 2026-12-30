package dns

import (
	"math"
	"sort"

	"resolvebench/internal/models"
)

const (
	refLatencyMs = 60.0
	latencyPower = 1.6
	refJitterMs  = 25.0
	jitterPower  = 1.4
	relGatePower = 2.0
)

type profileWeights struct {
	reliability float64
	latency     float64
	jitter      float64
}

func weightsForProfile(p models.ScoreProfile) profileWeights {
	switch p {
	case models.ScoreSpeed:
		return profileWeights{reliability: 0.25, latency: 0.60, jitter: 0.15}
	case models.ScoreReliability:
		return profileWeights{reliability: 0.70, latency: 0.15, jitter: 0.15}
	default: // balanced
		return profileWeights{reliability: 0.45, latency: 0.40, jitter: 0.15}
	}
}

// ComputeScore calculates a bounded, absolute [0, 100] score that is comparable across runs.
// Fixes the old v2.1.1 precedence bug, 0%-success free points bug, and relative-to-max distortion.
func ComputeScore(r models.ProviderResult, profile models.ScoreProfile) float64 {
	rel := r.OverallRate / 100.0
	if rel <= 0 || (r.P50Latency == 0 && r.AvgLatency == 0) {
		return 0.0
	}
	if rel > 1 {
		rel = 1
	}

	p50 := r.P50Latency
	if p50 == 0 {
		p50 = r.AvgLatency
	}
	p95 := r.P95Latency
	if p95 == 0 {
		p95 = p50
	}

	blendedMs := 0.7*(float64(p50)/1e6) + 0.3*(float64(p95)/1e6)
	latScore := 1.0 / (1.0 + math.Pow(blendedMs/refLatencyMs, latencyPower))

	jitMs := float64(r.JitterIQR) / 1e6
	if jitMs <= 0 && r.MaxLatency > r.MinLatency {
		jitMs = float64(r.MaxLatency-r.MinLatency) / 1e6
	}
	jitScore := 1.0 / (1.0 + math.Pow(jitMs/refJitterMs, jitterPower))

	w := weightsForProfile(profile)
	raw := 100.0 * math.Pow(rel, relGatePower) * (w.reliability*rel + w.latency*latScore + w.jitter*jitScore)
	if raw < 0 {
		raw = 0
	}
	if raw > 100 {
		raw = 100
	}
	return math.Round(raw*10) / 10
}

func scoreResultsWithProfile(results []models.ProviderResult, profile models.ScoreProfile) {
	for i := range results {
		results[i].Score = ComputeScore(results[i], profile)
	}
}

// scoreResults maintains compatibility with existing callers/tests using the balanced profile.
func scoreResults(results []models.ProviderResult) {
	scoreResultsWithProfile(results, models.ScoreBalanced)
}

func sortResults(results []models.ProviderResult) {
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].OverallRate != results[j].OverallRate {
			return results[i].OverallRate > results[j].OverallRate
		}
		return results[i].P50Latency < results[j].P50Latency
	})
}
