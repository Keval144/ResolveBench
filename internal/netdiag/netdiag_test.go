package netdiag

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"resolvebench/internal/models"
)

func TestProbeRTTSeriesAndFastFail(t *testing.T) {
	// Healthy mock dialer
	okDial := func(_ context.Context, _, _ string) (net.Conn, error) {
		time.Sleep(2 * time.Millisecond)
		return nopConn{}, nil
	}
	res := ProbeRTTSeries(context.Background(), "Upstream", "127.0.0.1", "443", 5, 200*time.Millisecond, 0, okDial)
	if res.Received != 5 || res.LossPct != 0 {
		t.Fatalf("expected 5/5 ok, got %d/%d (loss=%.1f)", res.Received, res.Sent, res.LossPct)
	}
	if res.P50 < time.Millisecond {
		t.Fatalf("expected measurable p50, got %s", res.P50)
	}
	if res.Grade != GradeAPlus && res.Grade != GradeA {
		t.Fatalf("expected A+/A grade, got %s", res.Grade)
	}

	// Unreachable mock should fast-fail after 2 consecutive failures
	failDial := func(_ context.Context, _, _ string) (net.Conn, error) {
		return nil, errors.New("timeout")
	}
	dead := ProbeRTTSeries(context.Background(), "Upstream", "127.0.0.1", "443", 10, 50*time.Millisecond, 0, failDial)
	if dead.Sent != 2 {
		t.Fatalf("expected fast-fail at 2 attempts, got %d", dead.Sent)
	}
	if dead.Grade != GradeF {
		t.Fatalf("expected F grade for 100%% loss, got %s", dead.Grade)
	}
}

func TestProbeGatewayRSTAware(t *testing.T) {
	rstDial := func(_ context.Context, _, _ string) (net.Conn, error) {
		return nil, errors.New("connect: connection refused")
	}
	res := ProbeGateway(context.Background(), "192.168.1.1", rstDial)
	if res.Received == 0 || res.LossPct != 0 {
		t.Fatalf("expected RST-aware gateway probe to succeed, got received=%d err=%s", res.Received, res.Error)
	}
}

func TestProbeBufferbloatLocalServer(t *testing.T) {
	payload := strings.Repeat("x", 128*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 6; i++ {
			_, _ = w.Write([]byte(payload))
		}
	}))
	defer srv.Close()

	mockDial := func(_ context.Context, _, _ string) (net.Conn, error) {
		time.Sleep(15 * time.Millisecond)
		return nopConn{}, nil
	}
	bb := ProbeBufferbloat(context.Background(), srv.URL, "127.0.0.1", "443", 5*time.Millisecond, 800*time.Millisecond, mockDial)
	if bb.ThroughputMbp <= 0 {
		t.Fatalf("expected positive throughput, got %.2f", bb.ThroughputMbp)
	}
	if bb.Grade == GradeUnknown {
		t.Logf("no samples collected quickly on fast loopback (ok): err=%s", bb.Error)
	}
}

func TestGradeBufferbloat(t *testing.T) {
	cases := []struct {
		delta time.Duration
		want  Grade
	}{
		{2 * time.Millisecond, GradeAPlus},
		{15 * time.Millisecond, GradeA},
		{45 * time.Millisecond, GradeB},
		{120 * time.Millisecond, GradeC},
		{280 * time.Millisecond, GradeD},
		{500 * time.Millisecond, GradeF},
	}
	for _, tc := range cases {
		if got := GradeBufferbloat(tc.delta); got != tc.want {
			t.Fatalf("delta %s: want %s, got %s", tc.delta, tc.want, got)
		}
	}
}

func TestAnalyzeReportDetectsBottlenecks(t *testing.T) {
	primary := models.ProviderResult{ID: "cloudflare", Name: "Cloudflare", TestedTarget: "1.1.1.1", P50Latency: 10 * time.Millisecond, OverallRate: 100}
	r := DiagReport{
		Gateway:     RTTStats{Label: "Gateway", Received: 8, P50: 14 * time.Millisecond, Jitter: 16 * time.Millisecond, Grade: GradeD},
		Upstream:    RTTStats{Label: "Upstream", Received: 8, P50: 22 * time.Millisecond, Jitter: 4 * time.Millisecond, Grade: GradeA},
		Bufferbloat: BufferbloatResult{Samples: 6, IdleP50: 22 * time.Millisecond, LoadedP50: 160 * time.Millisecond, DeltaP50: 138 * time.Millisecond, Grade: GradeC},
		MTU:         MTUResult{Tested: true, InterfaceMTU: 1500, DetectedMTU: 1420, Optimal: false, Detail: "Path MTU 1420 < 1500"},
		DNSResults: []models.ProviderResult{
			{ID: "system", Name: "System DNS", TestedTarget: "192.168.1.1", IsSystem: true, P50Latency: 40 * time.Millisecond, OverallRate: 95, Hijack: models.HijackDetected},
			primary,
		},
		DNSRec: models.Recommendation{Primary: &primary},
	}
	AnalyzeReport(&r)
	if len(r.Issues) < 4 {
		t.Fatalf("expected >=4 issues detected, got %d: %+v", len(r.Issues), r.Issues)
	}
	if r.OverallGrade != GradeD {
		t.Fatalf("expected worst grade D, got %s", r.OverallGrade)
	}
}
