package network

import (
	"context"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/models"
)

const defaultDialTimeout = 1500 * time.Millisecond

// DialFunc allows deterministic offline mocking in unit tests.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// RunLatencyTests checks TCP reachability to all configured targets in parallel
// with context cancellation and a tight 1.5s timeout (vs old 5x5s=25s sequential).
func RunLatencyTests(ctx context.Context, prog func(current, total int, label string)) []models.NetworkResult {
	return RunLatencyTestsWithDialer(ctx, dns.NetworkTargets, defaultDialTimeout, nil, prog)
}

// RunLatencyTestsWithDialer runs parallel TCP probes using an optional custom dialer.
func RunLatencyTestsWithDialer(
	ctx context.Context,
	targets []string,
	timeout time.Duration,
	dial DialFunc,
	prog func(current, total int, label string),
) []models.NetworkResult {
	if len(targets) == 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = defaultDialTimeout
	}
	if dial == nil {
		d := &net.Dialer{Timeout: timeout}
		dial = d.DialContext
	}

	results := make([]models.NetworkResult, len(targets))
	var done atomic.Int64
	var wg sync.WaitGroup

	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t string) {
			defer wg.Done()
			// Disjoint slot write: lock-free and race-free.
			results[idx] = pingTargetCtx(ctx, t, timeout, dial)
			if prog != nil {
				prog(int(done.Add(1)), len(targets), t)
			}
		}(i, target)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		if results[i].Reachable != results[j].Reachable {
			return results[i].Reachable
		}
		return results[i].Latency < results[j].Latency
	})
	return results
}

func pingTarget(target string) models.NetworkResult {
	d := &net.Dialer{Timeout: defaultDialTimeout}
	return pingTargetCtx(context.Background(), target, defaultDialTimeout, d.DialContext)
}

func pingTargetCtx(ctx context.Context, target string, timeout time.Duration, dial DialFunc) models.NetworkResult {
	port := "80"
	if net.ParseIP(target) != nil {
		port = "53"
	}

	if ctx.Err() != nil {
		return models.NetworkResult{Target: target, Port: port, Reachable: false, Error: ctx.Err().Error()}
	}

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	conn, err := dial(dialCtx, "tcp", net.JoinHostPort(target, port))
	if err != nil {
		return models.NetworkResult{
			Target:    target,
			Port:      port,
			Reachable: false,
			Error:     err.Error(),
		}
	}
	elapsed := time.Since(start)
	_ = conn.Close()

	return models.NetworkResult{
		Target:    target,
		Port:      port,
		Latency:   elapsed,
		Reachable: true,
	}
}
