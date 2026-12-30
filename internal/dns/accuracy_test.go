package dns

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

func TestParseResolvectlStatus_unwrapsStubAndSkipsFallback(t *testing.T) {
	sample := `Global
           Protocols: -LLMNR -mDNS DNSOverTLS=opportunistic
    resolv.conf mode: stub
  Current DNS Server: 1.1.1.1#cloudflare-dns.com
         DNS Servers: 1.1.1.1#cloudflare-dns.com 1.0.0.1#cloudflare-dns.com
                      2606:4700:4700::1111#cloudflare-dns.com
                      2606:4700:4700::1001#cloudflare-dns.com
Fallback DNS Servers: 9.9.9.9#dns.quad9.net 149.112.112.112#dns.quad9.net

Link 2 (wlp2s0)
    Current Scopes: none
`
	ips, hints := parseResolvectlStatus(sample)
	if len(ips) != 4 {
		t.Fatalf("expected 4 upstream IPs (excluding fallback 9.9.9.9), got %v", ips)
	}
	if ips[0] != "1.1.1.1" || ips[1] != "1.0.0.1" {
		t.Errorf("unexpected primary/secondary IPs: %v", ips)
	}
	for _, ip := range ips {
		if ip == "9.9.9.9" || ip == "149.112.112.112" {
			t.Errorf("fallback DNS server leaked into active upstreams: %v", ips)
		}
	}
	if len(hints) != 1 || hints[0] != "cloudflare-dns.com" {
		t.Errorf("expected DoT hint cloudflare-dns.com, got %v", hints)
	}
}

func TestDetectCrossProviderHijack(t *testing.T) {
	clean := []models.ProviderResult{
		{ID: "cloudflare", Protocol: models.ProtocolUDP, ServerIdentity: "iad01"},
		{ID: "google", Protocol: models.ProtocolUDP, ServerIdentity: "g-dns-east"},
	}
	if DetectCrossProviderHijack(clean) {
		t.Fatal("expected clean distinct identities not to trigger hijack warning")
	}

	hijacked := []models.ProviderResult{
		{ID: "cloudflare", Protocol: models.ProtocolUDP, ServerIdentity: "isp-proxy-01"},
		{ID: "quad9", Protocol: models.ProtocolUDP, ServerIdentity: "isp-proxy-01"},
	}
	if !DetectCrossProviderHijack(hijacked) {
		t.Fatal("expected identical id.server across distinct providers to trigger hijack warning")
	}
}

func TestProbeDNSSEC_validatingAndUnvalidated(t *testing.T) {
	validAddr, stopValid := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		if r.Question[0].Name == dns.Fqdn(dnssecBogusDomain) {
			m.Rcode = dns.RcodeServerFailure
		} else {
			m.AuthenticatedData = true
			m.Answer = append(m.Answer, &dns.A{
				Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
				A:   net.ParseIP("192.0.2.1"),
			})
		}
		_ = w.WriteMsg(m)
	})
	defer stopValid()

	ec1 := NewEndpointClient(Provider{PrimaryDNS: validAddr}, validAddr, models.ProtocolUDP, 500*time.Millisecond)
	defer ec1.Close()
	st, ad := ProbeDNSSEC(context.Background(), ec1)
	if st != models.DNSSECValidating || !ad {
		t.Fatalf("expected validating + AD=true, got (%s, AD=%t)", st, ad)
	}

	badAddr, stopBad := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.ParseIP("192.0.2.99"),
		})
		_ = w.WriteMsg(m)
	})
	defer stopBad()

	ec2 := NewEndpointClient(Provider{PrimaryDNS: badAddr}, badAddr, models.ProtocolUDP, 500*time.Millisecond)
	defer ec2.Close()
	st2, ad2 := ProbeDNSSEC(context.Background(), ec2)
	if st2 != models.DNSSECUnvalidated || ad2 {
		t.Fatalf("expected unvalidated + AD=false, got (%s, AD=%t)", st2, ad2)
	}
}

func TestProbeNXDOMAINHijack_andCacheTiers(t *testing.T) {
	cleanAddr, stopClean := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		if len(r.Question) > 0 && strings.HasPrefix(r.Question[0].Name, "rb-cold-") {
			// Ensure measurable RTT even with coarse Windows timer resolution (~15.6ms).
			time.Sleep(20 * time.Millisecond)
		}
		m := new(dns.Msg)
		m.SetReply(r)
		m.Rcode = dns.RcodeNameError
		_ = w.WriteMsg(m)
	})
	defer stopClean()

	ecClean := NewEndpointClient(Provider{PrimaryDNS: cleanAddr}, cleanAddr, models.ProtocolUDP, 500*time.Millisecond)
	defer ecClean.Close()
	if got := ProbeNXDOMAINHijack(context.Background(), ecClean); got != models.HijackClean {
		t.Fatalf("expected clean NXDOMAIN, got %s", got)
	}
	cold, neg := ProbeCacheTiers(context.Background(), ecClean)
	if cold <= 0 || neg <= 0 {
		t.Fatalf("expected positive cold/neg RTTs, got cold=%v neg=%v", cold, neg)
	}

	hijackAddr, stopHijack := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 10},
			A:   net.ParseIP("198.51.100.55"),
		})
		_ = w.WriteMsg(m)
	})
	defer stopHijack()

	ecHijack := NewEndpointClient(Provider{PrimaryDNS: hijackAddr}, hijackAddr, models.ProtocolUDP, 500*time.Millisecond)
	defer ecHijack.Close()
	if got := ProbeNXDOMAINHijack(context.Background(), ecHijack); got != models.HijackDetected {
		t.Fatalf("expected hijack detected, got %s", got)
	}
}

func TestProbeFiltering(t *testing.T) {
	blockAddr, stopBlock := startMockUDPServer(t, func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.ParseIP("0.0.0.0"),
		})
		_ = w.WriteMsg(m)
	})
	defer stopBlock()

	ec := NewEndpointClient(Provider{PrimaryDNS: blockAddr}, blockAddr, models.ProtocolUDP, 500*time.Millisecond)
	defer ec.Close()
	res := ProbeFiltering(context.Background(), ec, []string{"ads.example.com"})
	if res.Classification != "ad_blocking" || res.Blocked != 1 {
		t.Fatalf("expected ad_blocking (1/1), got %+v", res)
	}
}
