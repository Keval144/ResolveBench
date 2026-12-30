package dns

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestComputeStats_empty(t *testing.T) {
	stats := ComputeStats("empty.com", nil)
	if math.IsNaN(stats.SuccessRate) || stats.SuccessRate != 0 {
		t.Fatalf("expected 0.0 success rate without NaN, got %v", stats.SuccessRate)
	}
}

func TestComputeStats_allSuccess(t *testing.T) {
	results := []LookupResult{
		{Latency: 10 * time.Millisecond, OK: true},
		{Latency: 20 * time.Millisecond, OK: true},
		{Latency: 30 * time.Millisecond, OK: true},
	}
	stats := ComputeStats("example.com", results)

	if stats.Domain != "example.com" || stats.SuccessRate != 100.0 {
		t.Fatalf("unexpected domain/rate: %+v", stats)
	}
	if stats.AvgLatency != 20*time.Millisecond || stats.MinLatency != 10*time.Millisecond || stats.MaxLatency != 30*time.Millisecond {
		t.Fatalf("unexpected latencies: %+v", stats)
	}
}

func TestComputeStats_partialSuccess(t *testing.T) {
	results := []LookupResult{
		{Latency: 10 * time.Millisecond, OK: true},
		{Latency: 999 * time.Millisecond, OK: false},
		{Latency: 30 * time.Millisecond, OK: true},
	}
	stats := ComputeStats("example.com", results)
	if math.Abs(stats.SuccessRate-66.66666666666666) > 1e-9 {
		t.Errorf("expected ~66.67%%, got %f", stats.SuccessRate)
	}
	if stats.AvgLatency != 20*time.Millisecond {
		t.Errorf("expected failed sample excluded from avg (20ms), got %v", stats.AvgLatency)
	}
}

func TestComputeStats_allFailed(t *testing.T) {
	results := []LookupResult{
		{Latency: 5 * time.Second, OK: false},
		{Latency: 5 * time.Second, OK: false},
	}
	stats := ComputeStats("fail.com", results)
	if stats.SuccessRate != 0.0 || stats.AvgLatency != 0 {
		t.Fatalf("expected 0%% & 0 avg, got %+v", stats)
	}
}

func TestPercentileAndMAD(t *testing.T) {
	sorted := []time.Duration{
		10 * time.Millisecond,
		12 * time.Millisecond,
		14 * time.Millisecond,
		16 * time.Millisecond,
		100 * time.Millisecond,
	}
	if p50 := Percentile(sorted, 50); p50 != 14*time.Millisecond {
		t.Errorf("expected p50 14ms, got %v", p50)
	}
	if mad := ComputeMAD(sorted); mad != 2*time.Millisecond {
		t.Errorf("expected MAD 2ms, got %v", mad)
	}
}

func TestBatchResolve_cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := BatchResolve(ctx, "example.com", "127.0.0.1:53", 5, 2)
	if len(got) != 0 {
		t.Fatalf("expected 0 results for pre-cancelled context, got %d", len(got))
	}
}
