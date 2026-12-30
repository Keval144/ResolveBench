package routing

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"resolvebench/internal/models"
)

func TestVerifyCDNRouting_ecsWinnerAndDedup(t *testing.T) {
	results := []models.ProviderResult{
		{
			ID:           "fast-dns-far-cdn",
			Name:         "No-ECS Resolver",
			TestedTarget: "1.1.1.1",
			P50Latency:   8 * time.Millisecond,
			Domains: []models.DomainResult{
				{Domain: "amazon.com", SampleIPs: []string{"198.51.100.1"}},
			},
		},
		{
			ID:           "slower-dns-near-cdn",
			Name:         "ECS Resolver",
			TestedTarget: "8.8.8.8",
			P50Latency:   18 * time.Millisecond,
			Domains: []models.DomainResult{
				{Domain: "amazon.com", SampleIPs: []string{"203.0.113.1"}},
			},
		},
		{
			ID:           "duplicate-edge",
			Name:         "Dup Resolver",
			TestedTarget: "9.9.9.9",
			P50Latency:   15 * time.Millisecond,
			Domains: []models.DomainResult{
				{Domain: "amazon.com", SampleIPs: []string{"198.51.100.1"}},
			},
		},
	}

	var calls atomic.Int64
	probe := func(ctx context.Context, addr, serverName string, timeout time.Duration) (time.Duration, error) {
		calls.Add(1)
		if addr == "203.0.113.1:443" {
			return 10 * time.Millisecond, nil // local CDN edge
		}
		return 85 * time.Millisecond, nil // distant CDN edge
	}

	report := VerifyCDNRouting(context.Background(), results, []string{"amazon.com"}, 500*time.Millisecond, probe)
	if report == nil {
		t.Fatal("expected non-nil CDNReport")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 deduplicated edge probes, got %d", calls.Load())
	}
	if !report.DiffersAcrossProviders {
		t.Fatal("expected DiffersAcrossProviders=true")
	}
	if len(report.Summaries) != 3 {
		t.Fatalf("expected 3 summaries, got %d", len(report.Summaries))
	}
	// Combined: ECS Resolver = 18+10 = 28ms beats No-ECS = 8+85 = 93ms!
	if report.Summaries[0].ProviderID != "slower-dns-near-cdn" || report.Summaries[0].CombinedP50 != 28*time.Millisecond {
		t.Fatalf("expected ECS resolver first (28ms combined), got %+v", report.Summaries[0])
	}
}
