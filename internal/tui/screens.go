package tui

import (
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/export"
	"resolvebench/internal/models"

	"github.com/charmbracelet/lipgloss"
)

// crysknifeCrestLines is the D4 Crysknife Crest (71 cols × 8 rows) with the
// Eye of Ibad core at runes 34:37 on row 3.
var crysknifeCrestLines = []string{
	"⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⢤⣤⣤⣀⣀⣀⣀⡀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⣤⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⢀⣀⣀⣀⣀⣤⣤⡤⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
	"⠀⠀⠀⠀⠀⠀⠀⠀⢠⡄⠀⠀⠀⠀⠀⠀⠀⠈⠉⠙⠛⠻⠿⣿⣿⣶⣶⣤⣄⣀⠀⠀⠀⠀⢀⣿⡀⠀⠀⠀⠀⣀⣠⣤⣶⣶⣿⣿⠿⠿⠛⠋⠉⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
	"⠀⠀⠀⠀⠀⠀⠀⠀⢀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣠⣤⣤⣤⣤⣄⣈⣉⣛⣻⣿⣿⣿⣶⣤⣠⣼⠛⣧⣄⣤⣶⣿⣿⣿⣟⣛⣉⣁⣠⣤⣤⣤⣤⣄⣀⣀⣀⣀⣀⣀⣀⣀⣀⡀⠀⠀⠀⠀⠀⠀⠀⠀",
	"⠀⠒⠒⠻⠿⠿⢿⣯⣭⣭⣭⣭⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣩⣿⣿⣿⣿⣿⡱⣿⢎⣿⣿⣿⣿⣿⣍⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣉⣭⣭⣭⣭⣽⡿⠿⠿⠟⠒⠒⠀",
	"⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⢉⣉⣭⣽⣿⣿⣿⠿⠛⠙⢻⣤⡟⠋⠛⠿⣿⣿⣿⣯⣭⣉⡉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠉⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
	"⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⢀⣀⣠⣤⣴⣶⣿⣿⠿⠿⠛⠋⠉⠀⠀⠀⠀⠈⣿⠁⠀⠀⠀⠀⠉⠙⠛⠿⠿⣿⣿⣶⣶⣤⣄⣀⡀⠀⠀⠀⠀⠀⠀⠀⠘⠃⠀⠀⠀⠀⠀⠀⠀⠀",
	"⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠚⠛⠛⠉⠉⠉⠉⠁⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠛⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠈⠉⠉⠉⠉⠛⠛⠓⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀⠀",
	"────────────────────⟨ R E S O L V E  ·  B E N C H ⟩────────────────────",
}

func renderCrysknifeCrest() string {
	var b strings.Builder
	b.Grow(1024)
	for i, line := range crysknifeCrestLines {
		style := lipgloss.NewStyle().Foreground(bannerGradient[i])
		if i == 3 {
			runes := []rune(line)
			left := style.Render(string(runes[:34]))
			eye := lipgloss.NewStyle().Foreground(eyeColor).Render(string(runes[34:37]))
			right := style.Render(string(runes[37:]))
			b.WriteString(left + eye + right)
		} else {
			b.WriteString(style.Render(line))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (m *Model) header() string {
	w := m.width
	if w <= 0 {
		w = 88
	}
	key := fmt.Sprintf("%d|%d|%s|%s|%s|%s", w, m.height, m.version, m.protocol, m.profile, m.scoreProfile)
	if m.cachedHdrKey == key && m.cachedHdrVal != "" {
		return m.cachedHdrVal
	}
	meta := fmt.Sprintf("v%s · %s · %s · %s",
		m.version,
		strings.ToUpper(string(m.protocol)),
		m.profile,
		m.scoreProfile,
	)

	var out string
	switch {
	case w >= 74 && (m.height == 0 || m.height >= 24):
		var b strings.Builder
		b.Grow(1280)
		b.WriteString(renderCrysknifeCrest())
		pad := max(0, (71-len(meta))/2)
		b.WriteString(strings.Repeat(" ", pad))
		b.WriteString(DimStyle.Render(meta))
		b.WriteString("\n\n")
		out = b.String()
	case w < 62:
		out = lipgloss.NewStyle().Foreground(eyeColor).Render("⟨◆⟩ ") + TitleStyle.Render("RESOLVEBENCH") + " " + DimStyle.Render("v"+m.version) + "\n\n"
	default:
		var b strings.Builder
		b.Grow(256)
		b.WriteString(lipgloss.NewStyle().Foreground(eyeColor).Render("⟨◆⟩ "))
		b.WriteString(WordmarkStyle.Render("RESOLVE"))
		b.WriteString(TitleStyle.Render("BENCH"))
		b.WriteString("   ")
		b.WriteString(DimStyle.Render(meta))
		b.WriteString("\n")
		sepLen := min(w-2, 86)
		b.WriteString(DimStyle.Render(strings.Repeat("─", sepLen)))
		b.WriteString("\n\n")
		out = b.String()
	}
	m.cachedHdrKey = key
	m.cachedHdrVal = out
	return out
}

func (m *Model) welcomeView() string {
	var b strings.Builder
	b.Grow(1024)
	b.WriteString(m.header())
	b.WriteString(DimStyle.Render("Find the fastest, most reliable DNS resolver for your network"))
	b.WriteString("\n\n")

	spec := dns.ResolveProfileSpec(m.profile)
	domCount := min(len(dns.BenchDomains), spec.MaxDomains)
	b.WriteString(fmt.Sprintf("  %s %s    %s %s    %s %s    %s %d domains\n\n",
		DimStyle.Render("Protocol [p]:"), HighlightStyle.Render(strings.ToUpper(string(m.protocol))),
		DimStyle.Render("Profile [f]:"), HighlightStyle.Render(string(m.profile)),
		DimStyle.Render("Weights [w]:"), HighlightStyle.Render(string(m.scoreProfile)),
		DimStyle.Render("Suite:"), domCount,
	))

	b.WriteString(TableHeader.Render("Select DNS Providers (↑/↓ move · Space toggle):"))
	b.WriteString("\n")

	enabledCount := 0
	for i, c := range m.choices {
		if c.enabled {
			enabledCount++
		}
		cursor := "  "
		if i == m.cursor {
			cursor = HighlightStyle.Render("▸ ")
		}
		check := DimStyle.Render("[ ]")
		if c.enabled {
			check = SuccessStyle.Render("[✓]")
		}
		supported := dns.SupportsProtocol(c.provider, m.protocol)
		name := fmt.Sprintf("%-15s", c.provider.Name)
		addr := fmt.Sprintf("%-15s", c.provider.PrimaryDNS)
		tag := c.provider.UseCase
		if !supported {
			tag = "n/a on " + strings.ToUpper(string(m.protocol))
		}
		line := fmt.Sprintf("%s%s %s %s %s", cursor, check, name, addr, DimStyle.Render(tag))
		if !supported {
			line = fmt.Sprintf("%s%s %s %s %s", cursor, DimStyle.Render("[-]"), DimStyle.Render(name), DimStyle.Render(addr), WarnStyle.Render(tag))
		} else if i == m.cursor {
			line = fmt.Sprintf("%s%s %s %s %s", cursor, check, SelectedRow.Render(name), addr, DimStyle.Render(tag))
		}
		b.WriteString(line)
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(HighlightStyle.Render("Enter"))
	b.WriteString(DimStyle.Render(fmt.Sprintf(" start (%d selected)  ·  o optimize  ·  p protocol  ·  f profile  ·  w weights  ·  q quit", enabledCount)))
	return b.String()
}

func (m *Model) runningView() string {
	var b strings.Builder
	b.Grow(1024)
	b.WriteString(m.header())

	spin := TitleStyle.Render(spinnerFrames[m.spinIdx])
	phase := m.snap.Phase
	if phase == "" {
		phase = "Running"
	}
	b.WriteString(fmt.Sprintf("%s %s   %s\n\n",
		spin,
		TableHeader.Render(phase),
		DimStyle.Render(fmt.Sprintf("elapsed %s", m.snap.Elapsed.Round(100*time.Millisecond))),
	))

	barW := 38
	if m.width > 0 && m.width < 60 {
		barW = 20
	}
	b.WriteString("  ")
	b.WriteString(progressBar(m.snap.Current, m.snap.Total, barW))
	pct := 0
	if m.snap.Total > 0 {
		pct = min(100, int(float64(m.snap.Current)/float64(m.snap.Total)*100))
	}
	b.WriteString(fmt.Sprintf("  %3d%%  %s\n", pct, DimStyle.Render(fmt.Sprintf("(%d/%d)", m.snap.Current, m.snap.Total))))

	if m.snap.Label != "" {
		b.WriteString("  ")
		b.WriteString(DimStyle.Render(m.snap.Label))
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("\n  %s %d   %s %d   %s %d",
		DimStyle.Render("Sent:"), m.snap.QueriesSent,
		SuccessStyle.Render("OK:"), m.snap.QueriesOK,
		WarnStyle.Render("Fail:"), m.snap.QueriesFail,
	))
	if m.snap.CircuitOpens > 0 {
		b.WriteString(fmt.Sprintf("   %s %d fast-failed", WarnStyle.Render("Skipped:"), m.snap.CircuitOpens))
	}
	b.WriteString("\n")

	if len(m.snap.LiveLeaders) > 0 {
		b.WriteString("\n")
		b.WriteString(TableHeader.Render("Live Provisional Ranking"))
		b.WriteString("\n")
		b.WriteString(DimStyle.Render(strings.Repeat("─", 62)))
		b.WriteString("\n")
		limit := min(len(m.snap.LiveLeaders), 6)
		for i := 0; i < limit; i++ {
			r := m.snap.LiveLeaders[i]
			bar := inlineBar(r.Score, 100, 14)
			b.WriteString(fmt.Sprintf("  %d. %-16s %8s  %s  %5.1f\n",
				i+1,
				truncStr(r.Name, 16),
				export.FormatDur(r.P50Latency),
				bar,
				r.Score,
			))
		}
	}

	b.WriteString("\n")
	b.WriteString(DimStyle.Render("q / Esc cancel"))
	return b.String()
}

func (m *Model) resultsView() string {
	var b strings.Builder
	b.Grow(2048)
	b.WriteString(m.header())

	sysP50 := time.Duration(0)
	for _, r := range m.results {
		if r.IsSystem && r.P50Latency > 0 {
			sysP50 = r.P50Latency
			break
		}
	}

	b.WriteString(fmt.Sprintf("%s  %s\n\n",
		SubtitleStyle.Render("DNS Benchmark Results"),
		DimStyle.Render(fmt.Sprintf("sorted by %s · %s", m.sortKey, m.lastDur.Round(10*time.Millisecond))),
	))

	compact := m.width > 0 && m.width < 92
	if compact {
		b.WriteString(TableHeader.Render(fmt.Sprintf("  %-2s %-14s %9s %9s %5s %5s", "#", "Provider", "p50", "p95", "OK%", "Score")))
		b.WriteString("\n")
		b.WriteString(DimStyle.Render(strings.Repeat("─", 54)))
		b.WriteString("\n")
	} else {
		b.WriteString(TableHeader.Render(fmt.Sprintf("  %-2s %-16s %-15s %9s %9s %9s %5s %-9s %-10s %5s",
			"#", "Provider", "Endpoint", "p50", "p95", "Jitter", "OK%", "DNSSEC", "Perf", "Score")))
		b.WriteString("\n")
		b.WriteString(DimStyle.Render(strings.Repeat("─", 98)))
		b.WriteString("\n")
	}

	for i, r := range m.results {
		prefix := "  "
		if i == m.resultCursor {
			prefix = HighlightStyle.Render("▸ ")
		}
		var line string
		if compact {
			line = fmt.Sprintf("%-2s %-14s %9s %9s %4.0f%% %5.1f",
				fmt.Sprintf("%d.", i+1),
				truncStr(r.Name, 14),
				export.FormatDur(r.P50Latency),
				export.FormatDur(r.P95Latency),
				r.OverallRate,
				r.Score,
			)
		} else {
			dnssecLbl := shortDNSSEC(r.DNSSEC)
			bar := inlineBar(r.Score, 100, 10)
			line = fmt.Sprintf("%-2s %-16s %-15s %9s %9s %9s %4.0f%% %-9s %s %5.1f",
				fmt.Sprintf("%d.", i+1),
				truncStr(r.Name, 16),
				truncStr(r.TestedTarget, 15),
				export.FormatDur(r.P50Latency),
				export.FormatDur(r.P95Latency),
				export.FormatDur(r.JitterIQR),
				r.OverallRate,
				dnssecLbl,
				bar,
				r.Score,
			)
		}

		styled := line
		switch {
		case r.CircuitOpened || r.OverallRate == 0:
			styled = ErrorStyle.Render(line)
		case r.Score >= 85:
			styled = SuccessStyle.Render(line)
		case r.Score < 65:
			styled = DimStyle.Render(line)
		}
		if i == m.resultCursor {
			styled = SelectedRow.Render(line)
		}
		b.WriteString(prefix + styled)
		if !compact && sysP50 > 0 && !r.IsSystem && r.P50Latency > 0 {
			diff := r.P50Latency - sysP50
			if diff <= -2*time.Millisecond {
				b.WriteString(" " + SuccessStyle.Render(fmt.Sprintf("(%s faster)", export.FormatDur(-diff))))
			} else if diff >= 2*time.Millisecond {
				b.WriteString(" " + WarnStyle.Render(fmt.Sprintf("(+%s)", export.FormatDur(diff))))
			}
		}
		b.WriteString("\n")
	}

	b.WriteString(BorderStyle.Render(m.renderRecommendation()))
	b.WriteString("\n\n")
	b.WriteString(DimStyle.Render("↑/↓ select · Enter details · o optimize · s sort · n network · a apply · c config · r rerun · q quit"))
	return b.String()
}

func (m *Model) renderRecommendation() string {
	if m.rec.Primary == nil {
		return "Insufficient reachable DNS data for recommendations."
	}
	var b strings.Builder
	p := m.rec.Primary
	b.WriteString(PrimaryStyle.Render(fmt.Sprintf("★ Primary:   %s (%s)", p.Name, p.TestedTarget)))
	b.WriteString(fmt.Sprintf("  p50 %s · %.0f%% OK · score %.1f\n", export.FormatDur(p.P50Latency), p.OverallRate, p.Score))
	if m.rec.Secondary != nil {
		s := m.rec.Secondary
		b.WriteString(SecondaryStyle.Render(fmt.Sprintf("◆ Secondary: %s (%s)", s.Name, s.TestedTarget)))
		b.WriteString(fmt.Sprintf("  p50 %s · %.0f%% OK · [%s]\n", export.FormatDur(s.P50Latency), s.OverallRate, m.rec.Mode))
	}
	if m.rec.Note != "" {
		b.WriteString(WarnStyle.Render("→ " + m.rec.Note))
	} else if m.rec.Rationale != "" {
		b.WriteString(DimStyle.Render(m.rec.Rationale))
	}
	return b.String()
}

func (m *Model) detailView() string {
	if len(m.results) == 0 || m.resultCursor >= len(m.results) {
		return m.resultsView()
	}
	r := m.results[m.resultCursor]
	var b strings.Builder
	b.Grow(1536)
	b.WriteString(m.header())
	b.WriteString(SubtitleStyle.Render(fmt.Sprintf("%s (%s)", r.Name, r.TestedTarget)))
	b.WriteString("   ")
	b.WriteString(DimStyle.Render(fmt.Sprintf("%s · ECS: %s · DNSSEC: %s (AD=%t) · Hijack: %s",
		strings.ToUpper(string(r.Protocol)), r.SupportsECS, r.DNSSEC, r.DNSSECADFlag, r.Hijack)))
	if r.HijackDetail != "" {
		b.WriteString(WarnStyle.Render(" [" + r.HijackDetail + "]"))
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("p50 %s · p90 %s · p95 %s · p99 %s · PAR %s · IQR %s · MAD %s\n",
		export.FormatDur(r.P50Latency), export.FormatDur(r.P90Latency),
		export.FormatDur(r.P95Latency), export.FormatDur(r.P99Latency),
		export.FormatDur(r.PARLatency),
		export.FormatDur(r.JitterIQR), export.FormatDur(r.JitterMAD),
	))
	var extras []string
	if r.ConnectTime > 0 {
		extras = append(extras, "cold-connect "+export.FormatDur(r.ConnectTime))
	}
	if r.ColdNXDomain > 0 {
		extras = append(extras, "cold-nxdomain "+export.FormatDur(r.ColdNXDomain))
	}
	if r.NegCache > 0 {
		extras = append(extras, "neg-cache "+export.FormatDur(r.NegCache))
	}
	if r.TruncatedCount > 0 {
		extras = append(extras, fmt.Sprintf("TC=1 %d", r.TruncatedCount))
	}
	if r.FilterInfo != nil {
		extras = append(extras, fmt.Sprintf("filter=%s (%d/%d)", r.FilterInfo.Classification, r.FilterInfo.Blocked, r.FilterInfo.Tested))
	}
	if r.LowConfidence {
		extras = append(extras, fmt.Sprintf("low-confidence (n=%d<30)", r.Attempts))
	}
	if len(extras) > 0 {
		b.WriteString(DimStyle.Render(strings.Join(extras, " · ")) + "\n")
	}
	b.WriteString("\n")

	b.WriteString(TableHeader.Render(fmt.Sprintf("%-20s %9s %9s %6s %7s %-24s", "Domain", "p50", "p95", "OK%", "TTL", "Sample IPs")))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render(strings.Repeat("─", 80)))
	b.WriteString("\n")
	for _, d := range r.Domains {
		ips := strings.Join(d.SampleIPs, ", ")
		if len(ips) > 24 {
			ips = ips[:23] + "…"
		}
		if ips == "" {
			ips = "-"
		}
		b.WriteString(fmt.Sprintf("%-20s %9s %9s %5.0f%% %6ds %-24s\n",
			truncStr(d.Domain, 20),
			export.FormatDur(d.P50Latency),
			export.FormatDur(d.P95Latency),
			d.SuccessRate,
			d.MinTTL,
			ips,
		))
	}
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("Esc / Enter back to results · a apply guide · r rerun · q quit"))
	return b.String()
}

func (m *Model) applyGuideView() string {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString(SubtitleStyle.Render("Safe DNS Apply Commands"))
	b.WriteString("\n\n")
	b.WriteString(BorderStyle.Render(export.OSApplyGuide(m.rec)))
	b.WriteString("\n\n")
	b.WriteString(DimStyle.Render("Manual guide (no changes made). Press o to use safe auto-apply + rollback · Esc / Enter back · q quit"))
	return b.String()
}

func (m *Model) networkView() string {
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString(SubtitleStyle.Render("TCP Reachability Tests (Parallel)"))
	b.WriteString("\n\n")
	b.WriteString(TableHeader.Render(fmt.Sprintf("%-3s %-18s %-6s %10s %14s", "#", "Target", "Port", "Latency", "Status")))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render(strings.Repeat("─", 56)))
	b.WriteString("\n")

	for i, r := range m.networkRezs {
		status := "✓ reachable"
		style := SuccessStyle
		if !r.Reachable {
			status = "✗ unreachable"
			style = ErrorStyle
		}
		line := fmt.Sprintf("%-3s %-18s %-6s %10s %14s",
			fmt.Sprintf("%d.", i+1), r.Target, r.Port, export.FormatDur(r.Latency), status)
		b.WriteString(style.Render(line))
		b.WriteString("\n")
	}

	b.WriteString(BorderStyle.Render(m.renderRecommendation()))
	b.WriteString("\n\n")
	b.WriteString(DimStyle.Render("Esc / Enter back to results · a apply guide · c config · r rerun · q quit"))
	return b.String()
}

func gradientBar(filled, width int) string {
	if width <= 0 {
		return ""
	}
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	var b strings.Builder
	b.Grow(width * 16)
	stops := len(barGradient)
	for i := 0; i < filled; i++ {
		idx := 0
		if width > 1 {
			idx = i * (stops - 1) / (width - 1)
		}
		b.WriteString(lipgloss.NewStyle().Foreground(barGradient[idx]).Render("█"))
	}
	if filled < width {
		b.WriteString(DimStyle.Render(strings.Repeat("░", width-filled)))
	}
	return b.String()
}

func progressBar(current, total, width int) string {
	if total <= 0 {
		return ""
	}
	if current < 0 {
		current = 0
	}
	filled := int(float64(current) / float64(total) * float64(width))
	return gradientBar(filled, width)
}

func inlineBar(val, maxVal float64, width int) string {
	if maxVal <= 0 || val <= 0 {
		return DimStyle.Render(strings.Repeat("░", width))
	}
	filled := int((val / maxVal) * float64(width))
	if filled < 1 {
		filled = 1
	}
	return gradientBar(filled, width)
}

func shortDNSSEC(s models.DNSSECStatus) string {
	switch s {
	case models.DNSSECValidating:
		return "valid"
	case models.DNSSECUnvalidated:
		return "NO!"
	case models.DNSSECInconclusive:
		return "?"
	default:
		return "-"
	}
}

func truncStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}
