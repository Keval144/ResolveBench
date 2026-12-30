package dns

import (
	"context"
	"net"
	"testing"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

func TestScoreResults_empty(t *testing.T) {
	scoreResults(nil)
	scoreResults([]models.ProviderResult{})
}

func TestComputeScore_deadProviderMustBeZero(t *testing.T) {
	dead := models.ProviderResult{
		Name:        "Dead DNS",
		AvgLatency:  0,
		P50Latency:  0,
		OverallRate: 0.0,
	}
	if got := ComputeScore(dead, models.ScoreBalanced); got != 0.0 {
		t.Fatalf("expected dead provider score 0.0, got %.2f", got)
	}
}

func TestComputeScore_goldenBands(t *testing.T) {
	fast := models.ProviderResult{
		Name:        "Fast DNS",
		P50Latency:  12 * time.Millisecond,
		P95Latency:  18 * time.Millisecond,
		JitterIQR:   4 * time.Millisecond,
		OverallRate: 100.0,
	}
	slow := models.ProviderResult{
		Name:        "Slow DNS",
		P50Latency:  95 * time.Millisecond,
		P95Latency:  140 * time.Millisecond,
		JitterIQR:   22 * time.Millisecond,
		OverallRate: 100.0,
	}
	flaky := models.ProviderResult{
		Name:        "Flaky DNS",
		P50Latency:  10 * time.Millisecond,
		P95Latency:  20 * time.Millisecond,
		JitterIQR:   5 * time.Millisecond,
		OverallRate: 80.0,
	}

	fs := ComputeScore(fast, models.ScoreBalanced)
	ss := ComputeScore(slow, models.ScoreBalanced)
	fls := ComputeScore(flaky, models.ScoreBalanced)

	if fs < 92.0 || fs > 99.0 {
		t.Errorf("expected fast healthy DNS score in [92, 99], got %.1f", fs)
	}
	if ss < 55.0 || ss > 72.0 {
		t.Errorf("expected slow healthy DNS score in [55, 72], got %.1f", ss)
	}
	if fls >= fs {
		t.Errorf("expected flaky DNS (%.1f) < fast healthy DNS (%.1f)", fls, fs)
	}
	if fls >= 70.0 {
		t.Errorf("expected 80%%-success flaky DNS to be penalized < 70, got %.1f", fls)
	}
}

func TestSortResults(t *testing.T) {
	results := []models.ProviderResult{
		{Name: "A", Score: 50.0},
		{Name: "B", Score: 90.0},
		{Name: "C", Score: 70.0},
	}
	sortResults(results)

	if results[0].Name != "B" || results[1].Name != "C" || results[2].Name != "A" {
		t.Fatalf("unexpected sort order: %+v", results)
	}
}

func TestBuildRecommendation_diversityAndFiltering(t *testing.T) {
	results := []models.ProviderResult{
		{ID: "cf", Name: "Cloudflare", TestedTarget: "1.1.1.1", Category: "speed", OverallRate: 100, Score: 95, P50Latency: 12 * time.Millisecond},
		{ID: "cf", Name: "Cloudflare (2)", TestedTarget: "1.0.0.1", Category: "speed", IsSecondary: true, OverallRate: 100, Score: 94, P50Latency: 13 * time.Millisecond},
		{ID: "quad9", Name: "Quad9", TestedTarget: "9.9.9.9", Category: "security", OverallRate: 100, Score: 91, P50Latency: 18 * time.Millisecond},
	}
	rec := BuildRecommendation(results)
	if rec.Mode != "diversity" {
		t.Errorf("expected diversity mode, got %s", rec.Mode)
	}
	if rec.Primary == nil || rec.Primary.TestedTarget != "1.1.1.1" {
		t.Fatalf("unexpected primary: %+v", rec.Primary)
	}
	if rec.Secondary == nil || rec.Secondary.ID != "quad9" {
		t.Fatalf("expected diverse secondary quad9, got %+v", rec.Secondary)
	}

	// Filtering provider should pair with its own secondary IP to preserve filtering.
	filterResults := []models.ProviderResult{
		{ID: "adguard", Name: "AdGuard DNS", TestedTarget: "94.140.14.14", Category: "adblock", OverallRate: 100, Score: 95, P50Latency: 12 * time.Millisecond},
		{ID: "cf", Name: "Cloudflare", TestedTarget: "1.1.1.1", Category: "speed", OverallRate: 100, Score: 94, P50Latency: 13 * time.Millisecond},
		{ID: "adguard", Name: "AdGuard DNS (2)", TestedTarget: "94.140.15.15", Category: "adblock", IsSecondary: true, OverallRate: 100, Score: 92, P50Latency: 15 * time.Millisecond},
	}
	frec := BuildRecommendation(filterResults)
	if frec.Mode != "single_provider" {
		t.Errorf("expected single_provider mode for adblock winner, got %s", frec.Mode)
	}
	if frec.Secondary == nil || frec.Secondary.TestedTarget != "94.140.15.15" {
		t.Fatalf("expected same-provider secondary 94.140.15.15, got %+v", frec.Secondary)
	}
}

func startMockUDPServer(t *testing.T, handler dns.HandlerFunc) (string, func()) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock udp: %v", err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: handler}
	go func() { _ = srv.ActivateAndServe() }()
	// Brief wait for server loop to start serving
	time.Sleep(10 * time.Millisecond)
	return pc.LocalAddr().String(), func() {
		_ = srv.Shutdown()
	}
}

func TestRunBenchmarkWithOptions_mockServerAndCircuitBreaker(t *testing.T) {
	addr, stop := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
			A:   net.ParseIP("203.0.113.10"),
		})
		_ = w.WriteMsg(m)
	})
	defer stop()

	// Allocate a blackhole UDP port that never replies (no ICMP port-unreachable on Linux).
	blackhole, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blackhole: %v", err)
	}
	defer blackhole.Close()
	deadAddr := blackhole.LocalAddr().String()

	tracker := &ProgressTracker{}
	start := time.Now()
	results, rec := RunBenchmarkWithOptions(context.Background(), BenchOptions{
		Providers: []Provider{
			{ID: "mock-ok", Name: "Mock OK", PrimaryDNS: addr, Default: true, Category: "speed"},
			{ID: "mock-dead", Name: "Mock Dead", PrimaryDNS: deadAddr, Default: true, Category: "speed"},
		},
		Domains:      []string{"example.com", "example.org", "example.net"},
		Protocol:     models.ProtocolUDP,
		Profile:      models.ProfileFlash,
		ScoreProfile: models.ScoreBalanced,
		Timeout:      120 * time.Millisecond,
	}, tracker, nil)
	elapsed := time.Since(start)

	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].ID != "mock-ok" || results[0].OverallRate != 100.0 || results[0].Score < 90 {
		t.Fatalf("expected mock-ok winner with 100%% & score>=90, got %+v", results[0])
	}
	if results[1].ID != "mock-dead" || results[1].Score != 0.0 || !results[1].CircuitOpened {
		t.Fatalf("expected mock-dead score=0 & circuit opened, got %+v", results[1])
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected fast circuit-breaker completion <2s, took %v", elapsed)
	}
	if rec.Primary == nil || rec.Primary.ID != "mock-ok" {
		t.Fatalf("unexpected recommendation: %+v", rec)
	}
}
