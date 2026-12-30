package dns

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/miekg/dns"
)

const (
	resolveTimeout = 2 * time.Second
)

type LookupResult struct {
	Latency time.Duration
	OK      bool
	Error   error
}

// ResolveDomain performs a direct wire-level UDP/53 A-record lookup using miekg/dns.
func ResolveDomain(ctx context.Context, domain, dnsServer string) LookupResult {
	ec := NewEndpointClient(Provider{PrimaryDNS: dnsServer}, dnsServer, "udp", resolveTimeout)
	defer ec.Close()
	s := ec.Query(ctx, domain, dns.TypeA, false)
	if !s.OK {
		return LookupResult{Latency: s.Latency, OK: false}
	}
	return LookupResult{Latency: s.Latency, OK: true}
}

// BatchResolve performs bounded concurrent lookups without unnecessary locks
// and skips unattempted slots on context cancellation.
func BatchResolve(ctx context.Context, domain, dnsServer string, count int, workers int) []LookupResult {
	if count <= 0 {
		return nil
	}
	if workers <= 0 {
		workers = 1
	}

	raw := make([]LookupResult, count)
	attempted := make([]bool, count)
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)

	for i := range count {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			// Each goroutine writes strictly to its own disjoint slot idx (lock-free).
			raw[idx] = ResolveDomain(ctx, domain, dnsServer)
			attempted[idx] = true
		}(i)
	}
	wg.Wait()

	out := make([]LookupResult, 0, count)
	for i := range count {
		if attempted[i] {
			out = append(out, raw[i])
		}
	}
	return out
}

type DomainStats struct {
	Domain      string
	Latencies   []time.Duration
	AvgLatency  time.Duration
	MinLatency  time.Duration
	MaxLatency  time.Duration
	SuccessRate float64
}

// ComputeStats calculates success rate and latency stats over successful lookups only.
// Guarded against empty slices (never returns NaN).
func ComputeStats(domain string, results []LookupResult) DomainStats {
	if len(results) == 0 {
		return DomainStats{Domain: domain}
	}

	lats := make([]time.Duration, 0, len(results))
	success := 0
	for _, r := range results {
		if r.OK {
			lats = append(lats, r.Latency)
			success++
		}
	}

	rate := (float64(success) / float64(len(results))) * 100.0
	if len(lats) == 0 {
		return DomainStats{
			Domain:      domain,
			SuccessRate: rate,
		}
	}

	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	var totalNs int64
	for _, l := range lats {
		totalNs += l.Nanoseconds()
	}

	return DomainStats{
		Domain:      domain,
		Latencies:   lats,
		AvgLatency:  time.Duration(totalNs / int64(len(lats))),
		MinLatency:  lats[0],
		MaxLatency:  lats[len(lats)-1],
		SuccessRate: rate,
	}
}
