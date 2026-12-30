package export

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"resolvebench/internal/models"
)

func FormatDur(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	if d < time.Millisecond {
		return fmt.Sprintf("%.2fµs", float64(d)/float64(time.Microsecond))
	}
	return fmt.Sprintf("%.2fms", float64(d)/float64(time.Millisecond))
}

func ToJSON(summary models.BenchSummary) ([]byte, error) {
	return json.MarshalIndent(summary, "", "  ")
}

func ToCSV(summary models.BenchSummary) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"rank", "id", "name", "target", "is_secondary", "protocol",
		"p50_ms", "p95_ms", "p99_ms", "avg_ms", "par_ms", "min_ms", "max_ms",
		"jitter_iqr_ms", "connect_ms", "cold_nxdomain_ms", "neg_cache_ms",
		"success_rate", "attempts", "timeouts", "truncated", "low_confidence",
		"dnssec", "dnssec_ad", "hijack", "hijack_detail", "score",
	})
	for i, r := range summary.Results {
		ms := func(d time.Duration) string {
			return fmt.Sprintf("%.3f", float64(d)/1e6)
		}
		_ = w.Write([]string{
			strconv.Itoa(i + 1),
			r.ID,
			r.Name,
			r.TestedTarget,
			strconv.FormatBool(r.IsSecondary),
			string(r.Protocol),
			ms(r.P50Latency),
			ms(r.P95Latency),
			ms(r.P99Latency),
			ms(r.AvgLatency),
			ms(r.PARLatency),
			ms(r.MinLatency),
			ms(r.MaxLatency),
			ms(r.JitterIQR),
			ms(r.ConnectTime),
			ms(r.ColdNXDomain),
			ms(r.NegCache),
			fmt.Sprintf("%.2f", r.OverallRate),
			strconv.Itoa(r.Attempts),
			strconv.Itoa(r.Timeouts),
			strconv.Itoa(r.TruncatedCount),
			strconv.FormatBool(r.LowConfidence),
			string(r.DNSSEC),
			strconv.FormatBool(r.DNSSECADFlag),
			string(r.Hijack),
			r.HijackDetail,
			fmt.Sprintf("%.1f", r.Score),
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func ToMarkdown(summary models.BenchSummary) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## ResolveBench Report (%s · %s · %s)\n\n",
		strings.ToUpper(string(summary.Protocol)),
		summary.Profile,
		summary.ScoreProfile,
	))
	b.WriteString(fmt.Sprintf("- **Domains:** %d  |  **Duration:** %s  |  **Schema:** v%s\n",
		summary.DomainCount,
		summary.Duration.Round(10*time.Millisecond),
		summary.SchemaVersion,
	))
	if summary.SystemDNSInfo != nil && summary.SystemDNSInfo.IsStub && len(summary.SystemDNSInfo.Upstream) > 0 {
		b.WriteString(fmt.Sprintf("- **System DNS:** unwrapped local stub `%s` → `%s`\n",
			strings.Join(summary.SystemDNSInfo.Raw, ", "),
			strings.Join(summary.SystemDNSInfo.Upstream, ", "),
		))
	}
	b.WriteString("\n| # | Provider | Endpoint | p50 | p95 | Jitter | PAR | OK% | DNSSEC | Score |\n")
	b.WriteString("|---:|---|---|---:|---:|---:|---:|---:|---|---:|\n")
	for i, r := range summary.Results {
		secLbl := string(r.DNSSEC)
		if r.DNSSECADFlag {
			secLbl += " (AD)"
		}
		b.WriteString(fmt.Sprintf("| %d | %s | `%s` | %s | %s | %s | %s | %.0f%% | %s | **%.1f** |\n",
			i+1, r.Name, r.TestedTarget,
			FormatDur(r.P50Latency), FormatDur(r.P95Latency), FormatDur(r.JitterIQR), FormatDur(r.PARLatency),
			r.OverallRate, secLbl, r.Score,
		))
	}
	if summary.CDNReport != nil && len(summary.CDNReport.Summaries) > 0 {
		b.WriteString("\n### CDN Edge Routing Check (ECS Impact)\n")
		b.WriteString(fmt.Sprintf("%s\n\n", summary.CDNReport.Note))
		b.WriteString("| Provider | Endpoint | DNS p50 | CDN TLS p50 | Combined p50 | IPs |\n")
		b.WriteString("|---|---|---:|---:|---:|---:|\n")
		for _, cs := range summary.CDNReport.Summaries {
			b.WriteString(fmt.Sprintf("| %s | `%s` | %s | %s | **%s** | %d |\n",
				cs.ProviderName, cs.TestedTarget,
				FormatDur(cs.DNSP50), FormatDur(cs.CDNP50), FormatDur(cs.CombinedP50), cs.IPsSampled,
			))
		}
	}
	if summary.Recommendation.Primary != nil {
		b.WriteString("\n### Recommendation\n")
		b.WriteString(fmt.Sprintf("- **Primary:** %s (`%s`)\n",
			summary.Recommendation.Primary.Name, summary.Recommendation.Primary.TestedTarget))
		if summary.Recommendation.Secondary != nil {
			b.WriteString(fmt.Sprintf("- **Secondary:** %s (`%s`) *(%s)*\n",
				summary.Recommendation.Secondary.Name, summary.Recommendation.Secondary.TestedTarget, summary.Recommendation.Mode))
		}
		if summary.Recommendation.Rationale != "" {
			b.WriteString(fmt.Sprintf("- **Why:** %s\n", summary.Recommendation.Rationale))
		}
		if summary.Recommendation.Note != "" {
			b.WriteString(fmt.Sprintf("- **Note:** %s\n", summary.Recommendation.Note))
		}
	}
	if summary.LimitsNote != "" {
		b.WriteString(fmt.Sprintf("\n> **Scope & Limits:** %s\n", summary.LimitsNote))
	}
	return b.String()
}

func ToPlainTable(summary models.BenchSummary) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("ResolveBench %s  |  protocol=%s  profile=%s  scoring=%s  domains=%d  duration=%s\n",
		summary.Version, summary.Protocol, summary.Profile, summary.ScoreProfile,
		summary.DomainCount, summary.Duration.Round(10*time.Millisecond)))
	if summary.SystemDNSInfo != nil && summary.SystemDNSInfo.IsStub && len(summary.SystemDNSInfo.Upstream) > 0 {
		b.WriteString(fmt.Sprintf("System DNS stub unwrapped: %s -> %s\n",
			strings.Join(summary.SystemDNSInfo.Raw, ", "),
			strings.Join(summary.SystemDNSInfo.Upstream, ", "),
		))
	}
	b.WriteString("\n")

	fmtStr := "%-3s %-16s %-16s %9s %9s %9s %9s %6s %12s %6s\n"
	b.WriteString(fmt.Sprintf(fmtStr, "#", "Provider", "Endpoint", "p50", "p95", "Jitter", "PAR", "OK%", "DNSSEC", "Score"))
	b.WriteString(strings.Repeat("─", 104) + "\n")
	for i, r := range summary.Results {
		secLbl := string(r.DNSSEC)
		if r.DNSSECADFlag {
			secLbl += "(AD)"
		}
		b.WriteString(fmt.Sprintf(fmtStr,
			fmt.Sprintf("%d.", i+1),
			trunc(r.Name, 16),
			trunc(r.TestedTarget, 16),
			FormatDur(r.P50Latency),
			FormatDur(r.P95Latency),
			FormatDur(r.JitterIQR),
			FormatDur(r.PARLatency),
			fmt.Sprintf("%.0f%%", r.OverallRate),
			trunc(secLbl, 12),
			fmt.Sprintf("%.1f", r.Score),
		))
	}
	if summary.CDNReport != nil && len(summary.CDNReport.Summaries) > 0 {
		b.WriteString("\nCDN Edge Routing (ECS Impact):\n")
		b.WriteString("  " + summary.CDNReport.Note + "\n")
		cfmt := "  %-16s %-16s %9s %11s %12s %4s\n"
		b.WriteString(fmt.Sprintf(cfmt, "Provider", "Endpoint", "DNS p50", "CDN TLS p50", "Combined p50", "IPs"))
		for _, cs := range summary.CDNReport.Summaries {
			b.WriteString(fmt.Sprintf(cfmt,
				trunc(cs.ProviderName, 16), trunc(cs.TestedTarget, 16),
				FormatDur(cs.DNSP50), FormatDur(cs.CDNP50), FormatDur(cs.CombinedP50), strconv.Itoa(cs.IPsSampled)))
		}
	}
	if summary.Recommendation.Primary != nil {
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("Primary:   %s (%s)\n", summary.Recommendation.Primary.Name, summary.Recommendation.Primary.TestedTarget))
		if summary.Recommendation.Secondary != nil {
			b.WriteString(fmt.Sprintf("Secondary: %s (%s) [%s]\n", summary.Recommendation.Secondary.Name, summary.Recommendation.Secondary.TestedTarget, summary.Recommendation.Mode))
		}
		if summary.Recommendation.Rationale != "" {
			b.WriteString(fmt.Sprintf("Reason:    %s\n", summary.Recommendation.Rationale))
		}
		if summary.Recommendation.Note != "" {
			b.WriteString(fmt.Sprintf("Note:      %s\n", summary.Recommendation.Note))
		}
	}
	if len(summary.Results) > 0 && summary.Results[0].LowConfidence {
		b.WriteString(fmt.Sprintf("Confidence: low (n=%d < 30; use --profile standard or deep for tighter p95/p99)\n", summary.Results[0].Attempts))
	}
	if summary.LimitsNote != "" {
		b.WriteString(fmt.Sprintf("Limits:    %s\n", summary.LimitsNote))
	}
	return b.String()
}

// OSApplyGuide returns safe copyable DNS configuration commands without mutating the OS.
func OSApplyGuide(rec models.Recommendation) string {
	if rec.Primary == nil {
		return "Run a benchmark first to generate setup commands."
	}
	pri := rec.Primary.TestedTarget
	sec := rec.Primary.SecondaryDNS
	if rec.Secondary != nil {
		sec = rec.Secondary.TestedTarget
	}
	pairSpace := pri
	if sec != "" {
		pairSpace = pri + " " + sec
	}
	pairComma := pri
	if sec != "" {
		pairComma = pri + "," + sec
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Safe Apply Guide (Recommended: %s)\n\n", pairSpace))
	switch runtime.GOOS {
	case "linux":
		b.WriteString("Linux (systemd-resolved):\n")
		b.WriteString(fmt.Sprintf("  sudo resolvectl dns <IFACE> %s\n\n", pairSpace))
		b.WriteString("Linux (NetworkManager):\n")
		b.WriteString(fmt.Sprintf("  nmcli con mod \"<CONN>\" ipv4.dns \"%s\" ipv4.ignore-auto-dns yes\n", pairSpace))
		b.WriteString("  nmcli con up \"<CONN>\"\n\n")
	case "darwin":
		b.WriteString("macOS (replace \"Wi-Fi\" with your active service):\n")
		b.WriteString(fmt.Sprintf("  networksetup -setdnsservers \"Wi-Fi\" %s\n\n", pairSpace))
	case "windows":
		b.WriteString("Windows (Admin PowerShell):\n")
		b.WriteString(fmt.Sprintf("  Set-DnsClientServerAddress -InterfaceAlias \"Wi-Fi\" -ServerAddresses %s\n\n", pairComma))
	default:
		b.WriteString(fmt.Sprintf("Configure DNS servers in your OS/router to: %s\n\n", pairSpace))
	}

	if rec.Primary.DoTHost != "" {
		b.WriteString("Encrypted DoT / Android Private DNS hostname:\n")
		b.WriteString(fmt.Sprintf("  %s\n\n", rec.Primary.DoTHost))
	}
	if rec.Primary.DoHURL != "" {
		b.WriteString("Encrypted DoH URL (browsers / OS):\n")
		b.WriteString(fmt.Sprintf("  %s\n", rec.Primary.DoHURL))
	}
	return b.String()
}

func trunc(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}
