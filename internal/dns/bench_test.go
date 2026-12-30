package dns

import (
	"context"
	"net"
	"sort"
	"testing"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

func BenchmarkComputeScore(b *testing.B) {
	r := models.ProviderResult{
		P50Latency:  12 * time.Millisecond,
		P95Latency:  20 * time.Millisecond,
		JitterIQR:   4 * time.Millisecond,
		OverallRate: 100,
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ComputeScore(r, models.ScoreBalanced)
	}
}

func BenchmarkPercentileAndMAD(b *testing.B) {
	lats := make([]time.Duration, 64)
	for i := range lats {
		lats[i] = time.Duration(10+i%15) * time.Millisecond
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Percentile(lats, 50)
		_ = Percentile(lats, 95)
		_ = ComputeMAD(lats)
	}
}

func BenchmarkPrepackAndQueryUDP(b *testing.B) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	srv := &dns.Server{
		PacketConn: pc,
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
			m := new(dns.Msg)
			m.SetReply(r)
			m.Answer = append(m.Answer, &dns.A{
				Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
				A:   net.ParseIP("203.0.113.1"),
			})
			_ = w.WriteMsg(m)
		}),
	}
	go func() { _ = srv.ActivateAndServe() }()
	defer srv.Shutdown()
	time.Sleep(10 * time.Millisecond)

	addr := pc.LocalAddr().String()
	ec := NewEndpointClient(Provider{PrimaryDNS: addr}, addr, models.ProtocolUDP, time.Second)
	defer ec.Close()
	// Warm socket + prepack cache
	_ = ec.Query(context.Background(), "example.com", dns.TypeA, false)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := ec.Query(context.Background(), "example.com", dns.TypeA, false)
		if !s.OK {
			b.Fatalf("query failed: %+v", s)
		}
	}
}
