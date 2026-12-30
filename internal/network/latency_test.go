package network

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunLatencyTestsWithDialer_parallelAndSorted(t *testing.T) {
	targets := []string{"slow.example", "dead.example", "fast.example"}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		switch addr {
		case "dead.example:80":
			return nil, errors.New("refused")
		case "slow.example:80":
			time.Sleep(40 * time.Millisecond)
		case "fast.example:80":
			time.Sleep(5 * time.Millisecond)
		}
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	var calls atomic.Int64
	start := time.Now()
	results := RunLatencyTestsWithDialer(context.Background(), targets, 500*time.Millisecond, dial, func(current, total int, label string) {
		calls.Add(1)
	})
	elapsed := time.Since(start)

	if calls.Load() != 3 {
		t.Fatalf("expected 3 progress callbacks, got %d", calls.Load())
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	if results[0].Target != "fast.example" || !results[0].Reachable {
		t.Fatalf("expected fast.example first, got %+v", results[0])
	}
	if results[1].Target != "slow.example" || !results[1].Reachable {
		t.Fatalf("expected slow.example second, got %+v", results[1])
	}
	if results[2].Target != "dead.example" || results[2].Reachable {
		t.Fatalf("expected dead.example last & unreachable, got %+v", results[2])
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected parallel execution, took %v", elapsed)
	}
}

func TestRunLatencyTestsWithDialer_respectsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results := RunLatencyTestsWithDialer(ctx, []string{"1.1.1.1", "8.8.8.8"}, 5*time.Second, func(ctx context.Context, network, addr string) (net.Conn, error) {
		t.Fatal("dial should not be called for pre-cancelled context")
		return nil, nil
	}, nil)

	for _, r := range results {
		if r.Reachable {
			t.Fatalf("expected unreachable on cancelled context, got %+v", r)
		}
	}
}
