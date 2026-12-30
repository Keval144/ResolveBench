package routing

import (
	"context"
	"crypto/tls"
	"net"
	"sort"
	"sync"
	"time"

	"resolvebench/internal/models"
)

// DefaultCDNDomains are major CDN-backed hosts where ECS/geo-DNS can yield different edge IPs.
var DefaultCDNDomains = []string{
	"amazon.com",
	"apple.com",
	"microsoft.com",
	"github.com",
	"cloudflare.com",
}

// TLSProbeFunc performs a TCP+TLS handshake to addr with the given SNI serverName
// and returns elapsed handshake duration (no HTTP body downloaded).
type TLSProbeFunc func(ctx context.Context, addr, serverName string, timeout time.Duration) (time.Duration, error)

func defaultTLSProbe(ctx context.Context, addr, serverName string, timeout time.Duration) (time.Duration, error) {
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: timeout},
		Config: &tls.Config{
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		},
	}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", addr)
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	_ = conn.Close()
	return elapsed, nil
}

// VerifyCDNRouting measures real TCP+TLS handshake latency to the actual A/AAAA IPs
// returned by each DNS provider (deduplicating IPs so every edge IP is probed fairly).
// Reveals whether ECS vs non-ECS routing changes end-to-end connection speed!
func VerifyCDNRouting(
	ctx context.Context,
	results []models.ProviderResult,
	domains []string,
	timeout time.Duration,
	probe TLSProbeFunc,
) *models.CDNReport {
	if len(results) == 0 {
		return nil
	}
	if len(domains) == 0 {
		domains = DefaultCDNDomains
	}
	if timeout <= 0 {
		timeout = 1800 * time.Millisecond
	}
	if probe == nil {
		probe = defaultTLSProbe
	}

	domainSet := make(map[string]bool, len(domains))
	for _, d := range domains {
		domainSet[d] = true
	}

	type edgeKey struct {
		domain string
		ip     string
	}
	uniqueEdges := make(map[edgeKey]bool)
	providerEdges := make([][]edgeKey, len(results))
	domainIPClusters := make(map[string]map[string]bool)

	for i, r := range results {
		for _, dr := range r.Domains {
			if !domainSet[dr.Domain] || len(dr.SampleIPs) == 0 {
				continue
			}
			// Use first returned IP for each CDN domain.
			ip := dr.SampleIPs[0]
			ek := edgeKey{domain: dr.Domain, ip: ip}
			uniqueEdges[ek] = true
			providerEdges[i] = append(providerEdges[i], ek)
			if domainIPClusters[dr.Domain] == nil {
				domainIPClusters[dr.Domain] = make(map[string]bool)
			}
			domainIPClusters[dr.Domain][ip] = true
		}
	}

	if len(uniqueEdges) == 0 {
		return nil
	}

	differs := false
	for _, ips := range domainIPClusters {
		if len(ips) > 1 {
			differs = true
			break
		}
	}

	// Probe each unique (domain, ip) pair in parallel (capped concurrency).
	edgeList := make([]edgeKey, 0, len(uniqueEdges))
	for ek := range uniqueEdges {
		edgeList = append(edgeList, ek)
	}
	probeLat := make(map[edgeKey]time.Duration, len(edgeList))
	probes := make([]models.CDNRouteProbe, len(edgeList))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, min(len(edgeList), 6))

	for idx, ek := range edgeList {
		wg.Add(1)
		go func(i int, e edgeKey) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				probes[i] = models.CDNRouteProbe{Domain: e.domain, ResolvedIP: e.ip, Error: ctx.Err().Error()}
				return
			}
			defer func() { <-sem }()

			addr := net.JoinHostPort(e.ip, "443")
			lat, err := probe(ctx, addr, e.domain, timeout)
			if err != nil {
				probes[i] = models.CDNRouteProbe{Domain: e.domain, ResolvedIP: e.ip, Error: err.Error()}
				return
			}
			probes[i] = models.CDNRouteProbe{Domain: e.domain, ResolvedIP: e.ip, TCPTLSHandshake: lat, Reachable: true}
			mu.Lock()
			probeLat[e] = lat
			mu.Unlock()
		}(idx, ek)
	}
	wg.Wait()

	summaries := make([]models.CDNProviderSummary, 0, len(results))
	for i, r := range results {
		var lats []time.Duration
		for _, ek := range providerEdges[i] {
			if l, ok := probeLat[ek]; ok {
				lats = append(lats, l)
			}
		}
		if len(lats) == 0 {
			continue
		}
		sort.Slice(lats, func(a, b int) bool { return lats[a] < lats[b] })
		cdnP50 := lats[len(lats)/2]
		summaries = append(summaries, models.CDNProviderSummary{
			ProviderID:   r.ID,
			ProviderName: r.Name,
			TestedTarget: r.TestedTarget,
			DNSP50:       r.P50Latency,
			CDNP50:       cdnP50,
			CombinedP50:  r.P50Latency + cdnP50,
			IPsSampled:   len(lats),
		})
	}

	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].CombinedP50 < summaries[j].CombinedP50
	})

	note := "All tested providers returned the same CDN IPs for these domains (ECS had no observable difference)."
	if differs {
		note = "Providers returned different CDN edge IPs — compare Combined P50 (DNS + TCP/TLS) to see real ECS routing impact."
	}

	return &models.CDNReport{
		Domains:                domains,
		DiffersAcrossProviders: differs,
		Note:                   note,
		Summaries:              summaries,
		Probes:                 probes,
	}
}
