package netdiag

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/models"
	"resolvebench/internal/routing"
)

// RunDiagnostics executes fast, low-resource network bottleneck diagnostics.
// Phase 1 runs idle RTT, gateway RTT, DNS benchmark, IPv6 check, and path-MTU in parallel.
// Phase 2 runs bounded bufferbloat download load AFTER idle probes so it never skews DNS/RTT!
func RunDiagnostics(ctx context.Context, opts DiagOptions) DiagReport {
	start := time.Now()
	report := DiagReport{
		Timestamp:    start,
		GatewayIP:    opts.GatewayIP,
		OverallGrade: GradeUnknown,
	}

	upstreamHost := "1.1.1.1"
	upstreamPort := "443"
	if opts.UpstreamTarget != "" {
		if h, p, err := net.SplitHostPort(opts.UpstreamTarget); err == nil {
			upstreamHost, upstreamPort = h, p
		} else {
			upstreamHost = opts.UpstreamTarget
		}
	}

	notify := func(phase, detail string, pct int) {
		if opts.OnPhase != nil {
			opts.OnPhase(phase, detail, pct)
		}
	}

	notify("Idle Probes", "Checking gateway, upstream RTT, DNS & path MTU...", 15)

	var wg sync.WaitGroup
	var gwStats, upStats RTTStats
	var mtuRes MTUResult
	var dnsResults []models.ProviderResult
	var dnsRec models.Recommendation
	var ipv6OK, ipv6Tested bool

	wg.Add(3)
	go func() {
		defer wg.Done()
		gwStats = ProbeGateway(ctx, opts.GatewayIP, nil)
	}()
	go func() {
		defer wg.Done()
		upStats = ProbeRTTSeries(ctx, "Upstream", upstreamHost, upstreamPort, 8, 900*time.Millisecond, 30*time.Millisecond, nil)
	}()
	go func() {
		defer wg.Done()
		mtuRes = ProbePathMTU(ctx, upstreamHost, opts.InterfaceMTU)
	}()

	if opts.SkipDNS && len(opts.PreDNSResults) > 0 {
		dnsResults = opts.PreDNSResults
		dnsRec = opts.PreDNSRec
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sysInfo := dns.DetectSystemDNSInfo(true)
			providers := dns.DefaultProviders()
			if len(sysInfo.Upstream) > 0 {
				sec := ""
				if len(sysInfo.Upstream) > 1 {
					sec = sysInfo.Upstream[1]
				}
				providers = append([]dns.Provider{{
					ID:           "system",
					Name:         "System DNS",
					PrimaryDNS:   sysInfo.Upstream[0],
					SecondaryDNS: sec,
					SupportsECS:  "unknown",
					Category:     "system",
					UseCase:      "Current OS Baseline",
					IsSystem:     true,
					Default:      true,
				}}, providers...)
			}
			prof := models.ProfileQuick
			if opts.Quick {
				prof = models.ProfileFlash
			}
			dnsResults, dnsRec = dns.RunBenchmarkWithOptions(ctx, dns.BenchOptions{
				Providers:    providers,
				Domains:      dns.BenchDomains,
				Protocol:     models.ProtocolUDP,
				Profile:      prof,
				ScoreProfile: models.ScoreBalanced,
			}, nil, nil)
		}()
	}

	// Quick IPv6 reachability probe (no error if host has no IPv6 route).
	wg.Add(1)
	go func() {
		defer wg.Done()
		d := &net.Dialer{Timeout: 600 * time.Millisecond}
		pCtx, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
		defer cancel()
		ipv6Tested = true
		conn, err := d.DialContext(pCtx, "tcp6", "[2606:4700:4700::1111]:443")
		if err == nil {
			_ = conn.Close()
			ipv6OK = true
		}
	}()

	wg.Wait()

	report.Gateway = gwStats
	report.Upstream = upStats
	report.MTU = mtuRes
	report.DNSResults = dnsResults
	report.DNSRec = dnsRec
	report.IPv6Healthy = ipv6OK
	report.IPv6Tested = ipv6Tested

	if opts.IncludeCDN && len(dnsResults) > 0 && ctx.Err() == nil {
		notify("CDN Routing", "Checking edge TCP/TLS latency for resolved IPs...", 62)
		report.CDNReport = routing.VerifyCDNRouting(ctx, dnsResults, routing.DefaultCDNDomains, 1400*time.Millisecond, nil)
	}

	if !opts.Quick && ctx.Err() == nil {
		notify("Bufferbloat", "Measuring loaded latency under short download burst...", 78)
		report.Bufferbloat = ProbeBufferbloat(ctx, opts.LoadURL, upstreamHost, upstreamPort, upStats.P50, 2600*time.Millisecond, nil)
	} else {
		report.Bufferbloat = BufferbloatResult{IdleP50: upStats.P50, Grade: GradeUnknown}
	}

	notify("Analysis", "Scoring bottlenecks and building optimization plan...", 95)
	AnalyzeReport(&report)
	report.Duration = time.Since(start)
	notify("Done", "Diagnostics complete", 100)
	return report
}

// AnalyzeReport derives concrete issues, primary bottleneck, and overall grade.
func AnalyzeReport(r *DiagReport) {
	r.Issues = nil

	// 1. DNS hijacking / failure / slowness
	var sysDNS *models.ProviderResult
	for i := range r.DNSResults {
		if r.DNSResults[i].Hijack == models.HijackDetected {
			r.Issues = append(r.Issues, Issue{
				Code:     "dns_hijack",
				Severity: "high",
				Title:    "Transparent DNS / NXDOMAIN hijacking detected",
				Detail:   fmt.Sprintf("%s returned hijacked responses over UDP/53", r.DNSResults[i].Name),
				FixHint:  "Switch to DoT/DoH encrypted DNS to bypass ISP/router interception",
			})
			break
		}
	}
	for i := range r.DNSResults {
		if r.DNSResults[i].IsSystem {
			sysDNS = &r.DNSResults[i]
			break
		}
	}
	if sysDNS != nil && r.DNSRec.Primary != nil && !r.DNSRec.Primary.IsSystem {
		if sysDNS.OverallRate < 98 {
			r.Issues = append(r.Issues, Issue{
				Code:     "dns_flaky",
				Severity: "high",
				Title:    fmt.Sprintf("Current System DNS drops queries (%.0f%% OK)", sysDNS.OverallRate),
				Detail:   fmt.Sprintf("%s is unreliable compared to %s (%.0f%% OK)", sysDNS.TestedTarget, r.DNSRec.Primary.Name, r.DNSRec.Primary.OverallRate),
				FixHint:  fmt.Sprintf("Switch DNS to %s (%s)", r.DNSRec.Primary.Name, r.DNSRec.Primary.TestedTarget),
			})
		} else if diff := sysDNS.P50Latency - r.DNSRec.Primary.P50Latency; diff >= 8*time.Millisecond {
			r.Issues = append(r.Issues, Issue{
				Code:     "dns_slow",
				Severity: "medium",
				Title:    fmt.Sprintf("Faster DNS available (%s faster p50)", diff.Round(time.Millisecond)),
				Detail:   fmt.Sprintf("System DNS %s (%s) vs %s (%s)", sysDNS.TestedTarget, sysDNS.P50Latency.Round(time.Millisecond), r.DNSRec.Primary.Name, r.DNSRec.Primary.P50Latency.Round(time.Millisecond)),
				FixHint:  fmt.Sprintf("Switch DNS to %s", r.DNSRec.Primary.Name),
			})
		}
		if sysDNS.DNSSEC == models.DNSSECUnvalidated {
			r.Issues = append(r.Issues, Issue{
				Code:     "dns_no_dnssec",
				Severity: "low",
				Title:    "System DNS does not validate DNSSEC",
				Detail:   fmt.Sprintf("%s passed bogus DNSSEC signatures", sysDNS.TestedTarget),
				FixHint:  "Use a validating resolver (Cloudflare, Quad9, Google, or AdGuard)",
			})
		}
	}

	// 2. Local gateway / Wi-Fi jitter
	if r.Gateway.Received > 0 && (r.Gateway.Jitter >= 5*time.Millisecond || r.Gateway.P50 >= 12*time.Millisecond || r.Gateway.LossPct > 0) {
		sev := "medium"
		if r.Gateway.Jitter >= 15*time.Millisecond || r.Gateway.LossPct >= 5 {
			sev = "high"
		}
		r.Issues = append(r.Issues, Issue{
			Code:     "wifi_jitter",
			Severity: sev,
			Title:    fmt.Sprintf("Local router/Wi-Fi latency spikes (p50 %s, jitter %s)", r.Gateway.P50.Round(time.Millisecond), r.Gateway.Jitter.Round(time.Millisecond)),
			Detail:   "Spikes originate between your device and your router, not your ISP",
			FixHint:  "Disable Wi-Fi power-save on AC power, prefer 5/6 GHz or Ethernet",
		})
	}

	// 3. Bufferbloat under load
	if r.Bufferbloat.Samples > 0 && r.Bufferbloat.DeltaP50 >= 30*time.Millisecond {
		sev := "medium"
		if r.Bufferbloat.DeltaP50 >= 100*time.Millisecond {
			sev = "high"
		}
		r.Issues = append(r.Issues, Issue{
			Code:     "bufferbloat",
			Severity: sev,
			Title:    fmt.Sprintf("Bufferbloat under load (+%s latency)", r.Bufferbloat.DeltaP50.Round(time.Millisecond)),
			Detail:   fmt.Sprintf("RTT rose from %s idle to %s under download load (%.1f Mbps)", r.Bufferbloat.IdleP50.Round(time.Millisecond), r.Bufferbloat.LoadedP50.Round(time.Millisecond), r.Bufferbloat.ThroughputMbp),
			FixHint:  "Enable BBR/fq on Linux, check TCP auto-tuning on Windows, and enable SQM (fq_codel/CAKE) on your router",
		})
	}

	// 4. Path MTU blackhole / PPPoE overhead
	if r.MTU.Tested && !r.MTU.Optimal && r.MTU.DetectedMTU >= 1280 {
		sev := "high"
		if r.MTU.InterfaceMTU-r.MTU.DetectedMTU <= 20 {
			sev = "medium"
		}
		r.Issues = append(r.Issues, Issue{
			Code:     "mtu_blackhole",
			Severity: sev,
			Title:    fmt.Sprintf("Path MTU mismatch (%d vs interface %d)", r.MTU.DetectedMTU, r.MTU.InterfaceMTU),
			Detail:   r.MTU.Detail,
			FixHint:  fmt.Sprintf("Lower interface MTU to %d to avoid fragmentation/stalls", r.MTU.DetectedMTU),
		})
	}

	// 5. Primary bottleneck & overall grade
	r.PrimaryBottleneck = "Healthy — no major local bottleneck detected"
	for _, iss := range r.Issues {
		if iss.Severity == "high" {
			r.PrimaryBottleneck = iss.Title
			break
		}
	}
	if r.PrimaryBottleneck == "Healthy — no major local bottleneck detected" && len(r.Issues) > 0 {
		r.PrimaryBottleneck = r.Issues[0].Title
	}

	r.OverallGrade = combineGrades(r.Upstream.Grade, r.Gateway.Grade, r.Bufferbloat.Grade, r.MTU)
}

func combineGrades(up, gw, bb Grade, mtu MTUResult) Grade {
	score := func(g Grade) int {
		switch g {
		case GradeAPlus:
			return 6
		case GradeA:
			return 5
		case GradeB:
			return 4
		case GradeC:
			return 3
		case GradeD:
			return 2
		case GradeF:
			return 1
		default:
			return 0
		}
	}
	worst := 6
	seen := 0
	for _, g := range []Grade{up, gw, bb} {
		s := score(g)
		if s == 0 {
			continue
		}
		seen++
		if s < worst {
			worst = s
		}
	}
	if mtu.Tested && !mtu.Optimal {
		gap := mtu.InterfaceMTU - mtu.DetectedMTU
		if gap > 20 && worst > 2 {
			worst = 2 // Severe MTU blackhole
		} else if worst > 4 {
			worst = 4 // Minor PPPoE/tunnel overhead (e.g. 1492/1500) -> B max
		}
	}
	if seen == 0 {
		return GradeUnknown
	}
	switch worst {
	case 6:
		return GradeAPlus
	case 5:
		return GradeA
	case 4:
		return GradeB
	case 3:
		return GradeC
	case 2:
		return GradeD
	default:
		return GradeF
	}
}
