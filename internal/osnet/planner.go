package osnet

import (
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/models"
	"resolvebench/internal/netdiag"
)

// PlanOptions controls which optimization tiers are included.
type PlanOptions struct {
	IncludeOSTuning bool // Tier B: Linux fq+bbr / Windows TCP Auto-Tuning
	ForceEncrypt    bool // Suggest DoT/DoH even if no hijacking detected
	ForceBattery    bool // Allow disabling Wi-Fi power-save on battery
	ForceVPN        bool // Enable changes even when VPN/Tailscale detected
	MinDNSSavingMs  int  // Minimum p50 improvement to recommend switching DNS (default 3ms)
}

// BuildPlan produces an exact, honest, reversible change plan from OS state + diagnostics.
func BuildPlan(state StateSnapshot, diag netdiag.DiagReport, opts PlanOptions) []NetworkChange {
	var changes []NetworkChange
	minSaving := time.Duration(opts.MinDNSSavingMs) * time.Millisecond
	if minSaving <= 0 {
		minSaving = 3 * time.Millisecond
	}

	vpnSkip := state.VPNDetected && !opts.ForceVPN

	// 1. Optimal DNS switch (only when meaningfully better, flaky, hijacked, or unvalidated).
	var sysDNS *models.ProviderResult
	for i := range diag.DNSResults {
		if diag.DNSResults[i].IsSystem {
			sysDNS = &diag.DNSResults[i]
			break
		}
	}
	hijacked := false
	for _, iss := range diag.Issues {
		if iss.Code == "dns_hijack" {
			hijacked = true
			break
		}
	}

	if diag.DNSRec.Primary != nil && !diag.DNSRec.Primary.IsSystem {
		p := diag.DNSRec.Primary
		servers := []string{p.TestedTarget}
		if diag.DNSRec.Secondary != nil && diag.DNSRec.Secondary.TestedTarget != p.TestedTarget {
			servers = append(servers, diag.DNSRec.Secondary.TestedTarget)
		}

		shouldRecommend := true
		impact := fmt.Sprintf("p50 %s · %.0f%% OK (%s)", p.P50Latency.Round(100*time.Microsecond), p.OverallRate, diag.DNSRec.Mode)
		reason := fmt.Sprintf("Switch to %s (%s)", p.Name, strings.Join(servers, ", "))

		if sysDNS != nil {
			diff := sysDNS.P50Latency - p.P50Latency
			sameTarget := sysDNS.TestedTarget == p.TestedTarget
			if sameTarget && !hijacked {
				shouldRecommend = false
			} else if sysDNS.OverallRate >= 99 && diff < minSaving && !hijacked && sysDNS.DNSSEC != models.DNSSECUnvalidated {
				shouldRecommend = false
			} else if diff >= minSaving {
				impact = fmt.Sprintf("~%s faster p50 lookup", diff.Round(100*time.Microsecond))
			} else if sysDNS.OverallRate < 99 {
				impact = fmt.Sprintf("Fixes DNS reliability (%.0f%% → %.0f%% OK)", sysDNS.OverallRate, p.OverallRate)
			} else if hijacked {
				impact = "Avoids hijacked ISP UDP/53 resolver"
			}
		}

		if shouldRecommend && len(state.DNSServers) > 0 && sameStringSlice(state.DNSServers, servers) {
			shouldRecommend = false
		}

		if shouldRecommend {
			before := "Auto / DHCP"
			if len(state.DNSServers) > 0 {
				before = strings.Join(state.DNSServers, ", ")
			}
			c := NetworkChange{
				Kind:        ChangeDNS,
				Title:       fmt.Sprintf("Set DNS to %s", p.Name),
				Description: reason,
				Before:      before,
				After:       strings.Join(servers, ", "),
				Impact:      impact,
				Risk:        RiskSafe,
				Enabled:     !vpnSkip,
				DNSServers:  servers,
				DoTHost:     p.DoTHost,
				DoHURL:      p.DoHURL,
			}
			if vpnSkip {
				c.SkippedNote = "VPN/Tailscale detected — disabled by default to avoid breaking split DNS"
			}
			changes = append(changes, c)

			// 2. Encrypted DNS (DoT on Linux / DoH on Windows) if hijacking detected or requested.
			if hijacked || opts.ForceEncrypt {
				if state.OS == "linux" && p.DoTHost != "" && state.DoTMode != "yes" {
					beforeDoT := state.DoTMode
					if beforeDoT == "" {
						beforeDoT = "off"
					}
					changes = append(changes, NetworkChange{
						Kind:        ChangeDoT,
						Title:       "Enable DNS-over-TLS (DoT)",
						Description: fmt.Sprintf("Encrypt DNS to %s via systemd-resolved/NetworkManager", p.DoTHost),
						Before:      beforeDoT,
						After:       "yes (" + p.DoTHost + ")",
						Impact:      "Stops transparent port-53 hijacking & ISP snooping",
						Risk:        RiskSafe,
						Enabled:     !vpnSkip,
						DNSServers:  servers,
						DoTHost:     p.DoTHost,
					})
				} else if state.OS == "windows" && p.DoHURL != "" && !state.DoHEnabled {
					changes = append(changes, NetworkChange{
						Kind:        ChangeDoH,
						Title:       "Enable DNS-over-HTTPS (DoH)",
						Description: fmt.Sprintf("Register DoH template %s in Windows DNS client", p.DoHURL),
						Before:      "off (plaintext UDP/53)",
						After:       "auto-upgrade (" + p.DoHURL + ")",
						Impact:      "Stops transparent port-53 hijacking & ISP snooping",
						Risk:        RiskSafe,
						Enabled:     !vpnSkip,
						DNSServers:  servers,
						DoHURL:      p.DoHURL,
					})
				}
			}
		}
	}

	// 3. Flush DNS cache (paired whenever DNS changes or hijack detected).
	if hasChange(changes, ChangeDNS) || hijacked {
		changes = append(changes, NetworkChange{
			Kind:        ChangeFlushCache,
			Title:       "Flush OS DNS cache",
			Description: "Clear stale or hijacked cached entries immediately",
			Before:      "cached entries",
			After:       "clean cache",
			Impact:      "New resolver takes effect immediately",
			Risk:        RiskSafe,
			Enabled:     hasEnabledChange(changes, ChangeDNS),
		})
	}

	// 4. Path MTU blackhole fix (only when DF probe measured a real mismatch).
	if diag.MTU.Tested && !diag.MTU.Optimal && diag.MTU.DetectedMTU >= 1280 && state.MTU > 0 && diag.MTU.DetectedMTU <= state.MTU-8 {
		changes = append(changes, NetworkChange{
			Kind:        ChangeMTU,
			Title:       fmt.Sprintf("Fix Path MTU (%d bytes)", diag.MTU.DetectedMTU),
			Description: fmt.Sprintf("Match %s MTU to measured non-fragmenting path size", ifaceLabel(state)),
			Before:      fmt.Sprintf("%d", state.MTU),
			After:       fmt.Sprintf("%d", diag.MTU.DetectedMTU),
			Impact:      "Eliminates silent packet fragmentation & TLS stalls",
			Risk:        RiskSafe,
			Enabled:     true,
			MTU:         diag.MTU.DetectedMTU,
		})
	}

	// 5. Wi-Fi power-save off (smart battery guard!).
	if state.IsWiFi && state.WifiPowerSave == "on" {
		onBat := state.BatteryKnown && state.OnBattery
		enabled := !onBat || opts.ForceBattery
		c := NetworkChange{
			Kind:        ChangeWifiPS,
			Title:       "Disable Wi-Fi power-save",
			Description: fmt.Sprintf("Stop radio sleep cycles on %s that cause periodic latency spikes", ifaceLabel(state)),
			Before:      "power_save: on",
			After:       "power_save: off",
			Impact:      "Eliminates 30–150ms wake-up jitter spikes",
			Risk:        RiskSafe,
			Enabled:     enabled,
		}
		if onBat && !opts.ForceBattery {
			c.SkippedNote = "On battery — kept disabled to preserve battery life (--force-battery to override)"
		}
		changes = append(changes, c)
	}

	// 6. Tier B: Advanced OS TCP/Queueing tuning.
	if state.OS == "linux" && state.LinuxBBRAvail && (state.LinuxCC != "bbr" || state.LinuxQdisc != "fq") {
		changes = append(changes, NetworkChange{
			Kind:        ChangeLinuxBBR,
			Title:       "Enable TCP BBR + fq queueing",
			Description: "Write reversible /etc/sysctl.d/99-resolvebench.conf",
			Before:      fmt.Sprintf("qdisc=%s, cc=%s", emptyDash(state.LinuxQdisc), emptyDash(state.LinuxCC)),
			After:       "qdisc=fq, cc=bbr",
			Impact:      "Lower tail latency & better throughput on lossy/high-BDP links",
			Risk:        RiskTune,
			Enabled:     opts.IncludeOSTuning,
		})
	}
	if state.OS == "windows" && state.WinAutoTuning != "" && !strings.EqualFold(state.WinAutoTuning, "normal") {
		changes = append(changes, NetworkChange{
			Kind:        ChangeWinAutoTun,
			Title:       "Restore TCP Receive Auto-Tuning",
			Description: "Set Windows TCP autotuning level back to normal",
			Before:      state.WinAutoTuning,
			After:       "normal",
			Impact:      "Fixes throttled throughput & slow high-latency downloads",
			Risk:        RiskTune,
			Enabled:     opts.IncludeOSTuning,
		})
	}

	return changes
}

func hasChange(list []NetworkChange, k ChangeKind) bool {
	for _, c := range list {
		if c.Kind == k {
			return true
		}
	}
	return false
}

func hasEnabledChange(list []NetworkChange, k ChangeKind) bool {
	for _, c := range list {
		if c.Kind == k && c.Enabled {
			return true
		}
	}
	return false
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ifaceLabel(s StateSnapshot) string {
	if s.Interface != "" {
		return s.Interface
	}
	if s.Connection != "" {
		return s.Connection
	}
	return "active interface"
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
