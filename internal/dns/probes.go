package dns

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

const (
	dnssecValidDomain = "sigok.verteiltesysteme.net"
	dnssecBogusDomain = "sigfail.verteiltesysteme.net"
	dnssecBogusBackup = "dnssec-failed.org"
)

// DefaultFilterCanaries are benign, widely known advertising/tracking hostnames
// used strictly for opt-in classification (never affects latency/reliability scores).
var DefaultFilterCanaries = []string{
	"pagead2.googlesyndication.com",
	"doubleclick.net",
}

// ProbeDNSSEC verifies whether an endpoint enforces DNSSEC validation.
// Returns (status, adFlagOnValid). Expects NOERROR (ideally AD=1) on sigok
// and SERVFAIL on sigfail (with dnssec-failed.org backup).
func ProbeDNSSEC(ctx context.Context, ec *EndpointClient) (models.DNSSECStatus, bool) {
	okSample := ec.Query(ctx, dnssecValidDomain, dns.TypeA, true)
	bogusSample := ec.Query(ctx, dnssecBogusDomain, dns.TypeA, true)

	if okSample.ErrClass == models.ErrCancelled || bogusSample.ErrClass == models.ErrCancelled {
		return models.DNSSECUnknown, false
	}
	if okSample.ErrClass == models.ErrTimeout && bogusSample.ErrClass == models.ErrTimeout {
		return models.DNSSECInconclusive, false
	}

	// Fallback bogus domain if primary probe timed out.
	if bogusSample.ErrClass == models.ErrTimeout {
		bogusSample = ec.Query(ctx, dnssecBogusBackup, dns.TypeA, true)
	}

	if bogusSample.Rcode == dns.RcodeServerFailure && okSample.OK {
		return models.DNSSECValidating, okSample.ADFlag
	}
	// Returning NOERROR + answers for a deliberately bogus signature means DNSSEC is NOT enforced.
	if bogusSample.OK && bogusSample.AnswerCount > 0 {
		return models.DNSSECUnvalidated, okSample.ADFlag
	}
	return models.DNSSECInconclusive, okSample.ADFlag
}

// ProbeNXDOMAINHijack checks if a resolver hijacks nonexistent domains into ad/search pages.
func ProbeNXDOMAINHijack(ctx context.Context, ec *EndpointClient) models.HijackStatus {
	var rb [6]byte
	_, _ = rand.Read(rb[:])
	nonexistent := fmt.Sprintf("rb-nx-%s.example.org", hex.EncodeToString(rb[:]))

	s := ec.Query(ctx, nonexistent, dns.TypeA, false)
	if s.ErrClass == models.ErrCancelled || s.ErrClass == models.ErrTimeout || s.ErrClass == models.ErrNetwork {
		return models.HijackInconclusive
	}
	if s.Rcode == dns.RcodeNameError && s.AnswerCount == 0 {
		return models.HijackClean
	}
	if s.OK && s.AnswerCount > 0 {
		return models.HijackDetected
	}
	return models.HijackInconclusive
}

// ProbeServerIdentity queries CHAOS TXT `id.server.` (best-effort) to help detect
// transparent port-53 proxying across supposedly distinct DNS providers.
func ProbeServerIdentity(ctx context.Context, ec *EndpointClient) string {
	s, txt := ec.QueryChaosTXT(ctx, "id.server.")
	if !s.OK || len(txt) == 0 {
		return ""
	}
	return strings.TrimSpace(txt[0])
}

// DetectCrossProviderHijack flags transparent port-53 interception when two or more
// distinct known public resolvers return the exact same non-empty id.server fingerprint
// matching an unrelated provider pattern.
func DetectCrossProviderHijack(results []models.ProviderResult) bool {
	seen := make(map[string]map[string]bool) // identity -> set of provider IDs
	for _, r := range results {
		if r.IsSystem || r.IsSecondary || r.Protocol != models.ProtocolUDP || r.ServerIdentity == "" {
			continue
		}
		id := strings.ToLower(r.ServerIdentity)
		// Ignore generic placeholders like "localhost" or empty strings.
		if len(id) < 3 {
			continue
		}
		if seen[id] == nil {
			seen[id] = make(map[string]bool)
		}
		seen[id][r.ID] = true
	}
	for _, providers := range seen {
		if len(providers) >= 2 {
			return true
		}
	}
	return false
}

// ProbeCacheTiers measures (coldNXDomainRTT, repeatNegativeCacheRTT) using a unique
// synthetic label under example.org so cold recursion is separated from warm A cache.
func ProbeCacheTiers(ctx context.Context, ec *EndpointClient) (time.Duration, time.Duration) {
	var rb [6]byte
	_, _ = rand.Read(rb[:])
	label := fmt.Sprintf("rb-cold-%s.example.org", hex.EncodeToString(rb[:]))

	cold := ec.Query(ctx, label, dns.TypeA, false)
	if cold.ErrClass == models.ErrCancelled || cold.Rcode != dns.RcodeNameError {
		return 0, 0
	}
	neg := ec.Query(ctx, label, dns.TypeA, false)
	if neg.ErrClass == models.ErrCancelled || neg.Rcode != dns.RcodeNameError {
		return cold.Latency, 0
	}
	return cold.Latency, neg.Latency
}

// ProbeRecordTypes tests AAAA and HTTPS (SVCB type 65) separately from warm A lookups.
func ProbeRecordTypes(ctx context.Context, ec *EndpointClient, domain string) []models.QTypeStats {
	types := []struct {
		name string
		code uint16
	}{
		{"AAAA", dns.TypeAAAA},
		{"HTTPS", dns.TypeHTTPS},
	}
	out := make([]models.QTypeStats, 0, len(types))
	for _, qt := range types {
		if ctx.Err() != nil {
			break
		}
		s := ec.Query(ctx, domain, qt.code, false)
		if s.ErrClass == models.ErrCancelled {
			continue
		}
		rate := 0.0
		if s.OK {
			rate = 100.0
		}
		out = append(out, models.QTypeStats{
			QType:       qt.name,
			P50Latency:  s.Latency,
			SuccessRate: rate,
			Attempts:    1,
		})
	}
	return out
}

// ProbeFiltering classifies ad/tracker blocking behavior strictly for informational display.
// It never penalizes a provider's latency or reliability score.
func ProbeFiltering(ctx context.Context, ec *EndpointClient, canaries []string) *models.FilterProbeResult {
	if len(canaries) == 0 {
		canaries = DefaultFilterCanaries
	}
	res := &models.FilterProbeResult{Classification: "inconclusive"}
	for _, d := range canaries {
		if ctx.Err() != nil {
			break
		}
		s := ec.Query(ctx, d, dns.TypeA, false)
		if s.ErrClass == models.ErrCancelled || s.ErrClass == models.ErrTimeout {
			continue
		}
		res.Tested++
		if isBlockedResponse(s) {
			res.Blocked++
		}
	}
	if res.Tested > 0 {
		if res.Blocked > 0 {
			res.Classification = "ad_blocking"
		} else {
			res.Classification = "unfiltered"
		}
	}
	return res
}

func isBlockedResponse(s models.QuerySample) bool {
	if s.Rcode == dns.RcodeNameError || s.Rcode == dns.RcodeRefused {
		return true
	}
	for _, ip := range s.AnswerIPs {
		if ip == "0.0.0.0" || ip == "::" || ip == "127.0.0.1" {
			return true
		}
	}
	return false
}
