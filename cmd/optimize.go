package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"resolvebench/internal/export"
	"resolvebench/internal/netdiag"
	"resolvebench/internal/osnet"
	"resolvebench/internal/tui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
)

var (
	optApply        bool
	optYes          bool
	optQuick        bool
	optTuneOS       bool
	optEncrypt      bool
	optCDNCheck     bool
	optForceVPN     bool
	optForceBattery bool
	optJSON         bool
	optTUI          bool
	optMinSavingMs  int
)

var optimizeCmd = &cobra.Command{
	Use:   "optimize",
	Short: "Diagnose latency bottlenecks and safely optimize Windows/Linux network settings",
	Long: `Runs fast, zero-daemon diagnostics (gateway/Wi-Fi vs ISP RTT, DNS + hijack,
path MTU, and bounded bufferbloat), builds an exact reversible change plan,
and optionally applies safe optimizations with atomic snapshot, A/B verification,
and automatic rollback on failure.

Warnings:
  - Without --apply, this command is strictly read-only (safe dry-run).
  - With --apply on Linux, sudo is requested automatically (no need to prefix
    the command with sudo); on Windows run in an Administrator terminal.
  - Applying DNS changes via NetworkManager (nmcli) briefly reconnects the active
    interface (1–3s drop). Close critical transfers before running --apply.
  - Active VPN/Tailscale split-DNS can break if overwritten; DNS changes stay
    disabled by default when a VPN is detected (override with --force-vpn).
  - Disabling Wi-Fi power-save on battery increases power draw (override with
    --force-battery).
  - --tune-os writes /etc/sysctl.d/99-resolvebench.conf (Linux BBR+fq) or sets
    Windows TCP Receive Auto-Tuning to normal.
  - Bufferbloat test downloads up to ~10–12 MB (discarded, never saved). Skip it
    on metered connections with --quick.`,
	Example: `  resolvebench optimize                        # Safe dry-run diagnosis + plan
  resolvebench optimize --tui                  # Interactive Bubble Tea Optimizer
  resolvebench optimize --quick                # ~3s check (skip bufferbloat load)
  resolvebench optimize --cdn-check --encrypt  # Include CDN edge + DoT/DoH plan
  resolvebench optimize --json                 # Machine-readable report
  resolvebench optimize --apply                # Linux: prompts for sudo, then applies
  resolvebench optimize --apply --tune-os      # Linux: also enable BBR + fq
  resolvebench optimize --apply -y             # Windows (Admin): apply without prompt`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if optTUI {
			m := tui.NewOptimizeModel(Version)
			p := tea.NewProgram(m, tea.WithAltScreen())
			m.Program = p
			_, err := p.Run()
			return err
		}
		if optApply {
			if err := ensureLinuxElevation(); err != nil {
				return err
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()

		state := osnet.InspectState(ctx, nil)
		diag := netdiag.RunDiagnostics(ctx, netdiag.DiagOptions{
			GatewayIP:    state.GatewayIP,
			InterfaceMTU: state.MTU,
			Quick:        optQuick,
			IncludeCDN:   optCDNCheck,
			OnPhase: func(phase, detail string, pct int) {
				if !optJSON {
					fmt.Fprintf(os.Stderr, "\r[%3d%%] %-12s %s   ", pct, phase, detail)
				}
			},
		})
		if !optJSON {
			fmt.Fprintln(os.Stderr, "\r"+strings.Repeat(" ", 78)+"\r")
		}

		plan := osnet.BuildPlan(state, diag, osnet.PlanOptions{
			IncludeOSTuning: optTuneOS,
			ForceEncrypt:    optEncrypt,
			ForceBattery:    optForceBattery,
			ForceVPN:        optForceVPN,
			MinDNSSavingMs:  optMinSavingMs,
		})

		type jsonOut struct {
			State   osnet.StateSnapshot   `json:"state"`
			Diag    netdiag.DiagReport    `json:"diag"`
			Plan    []osnet.NetworkChange `json:"plan"`
			Applied *osnet.ApplyReport    `json:"applied,omitempty"`
		}

		if !optApply {
			if optJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(jsonOut{State: state, Diag: diag, Plan: plan})
			}
			printOptimizeSummary(state, diag, plan)
			return nil
		}

		if !optJSON {
			printOptimizeSummary(state, diag, plan)
		}

		enabledCount := 0
		for _, c := range plan {
			if c.Enabled {
				enabledCount++
			}
		}
		if enabledCount == 0 {
			if optJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(jsonOut{State: state, Diag: diag, Plan: plan})
			}
			fmt.Println("No enabled changes to apply.")
			return nil
		}

		if !state.IsElevated && (runtime.GOOS == "linux" || runtime.GOOS == "windows") {
			fmt.Println("\nElevation required to modify OS network settings.")
			if runtime.GOOS == "linux" {
				if exe, err := os.Executable(); err == nil {
					fmt.Printf("Re-run with:  sudo %q optimize --apply\n", exe)
				} else {
					fmt.Println("Re-run as root:  resolvebench optimize --apply")
				}
			} else {
				fmt.Println("Re-run in an Administrator terminal:  resolvebench optimize --apply")
			}
			return nil
		}

		if !optYes && !optJSON {
			fmt.Printf("\nApply %d change(s) with automatic snapshot & rollback? [y/N]: ", enabledCount)
			reader := bufio.NewReader(os.Stdin)
			ans, _ := reader.ReadString('\n')
			ans = strings.TrimSpace(strings.ToLower(ans))
			if ans != "y" && ans != "yes" {
				fmt.Println("Cancelled — no changes made.")
				return nil
			}
		}

		applied := osnet.ApplyAndVerify(ctx, state, plan, diag, nil)
		if optJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(jsonOut{State: state, Diag: diag, Plan: plan, Applied: &applied})
		}
		printApplyReport(applied)
		return nil
	},
}

func printOptimizeSummary(state osnet.StateSnapshot, diag netdiag.DiagReport, plan []osnet.NetworkChange) {
	iface := state.Interface
	if iface == "" {
		iface = "(auto)"
	}
	fmt.Printf("ResolveBench Optimize  ·  %s (%s)  ·  backend=%s  ·  %s\n",
		state.OS, iface, state.Backend, diag.Duration.Round(10*time.Millisecond))
	fmt.Println(strings.Repeat("─", 72))

	fmt.Printf("Overall Grade:  %s   |  %s\n", diag.OverallGrade, diag.PrimaryBottleneck)
	if diag.Gateway.Received > 0 {
		fmt.Printf("Gateway/Wi-Fi:  %s   p50=%s  jitter=%s  loss=%.0f%%  (%s)\n",
			diag.Gateway.Grade, export.FormatDur(diag.Gateway.P50), export.FormatDur(diag.Gateway.Jitter), diag.Gateway.LossPct, diag.Gateway.Target)
	} else if diag.Gateway.Error != "" {
		fmt.Printf("Gateway/Wi-Fi:  ?   (%s)\n", diag.Gateway.Error)
	}
	if diag.Upstream.Received > 0 {
		fmt.Printf("Upstream/ISP:   %s   p50=%s  p95=%s  jitter=%s  loss=%.0f%%\n",
			diag.Upstream.Grade, export.FormatDur(diag.Upstream.P50), export.FormatDur(diag.Upstream.P95), export.FormatDur(diag.Upstream.Jitter), diag.Upstream.LossPct)
	}
	if diag.Bufferbloat.Samples > 0 {
		fmt.Printf("Bufferbloat:    %s   idle=%s  loaded=%s  delta=+%s  (%.1f Mbps)\n",
			diag.Bufferbloat.Grade, export.FormatDur(diag.Bufferbloat.IdleP50), export.FormatDur(diag.Bufferbloat.LoadedP50), export.FormatDur(diag.Bufferbloat.DeltaP50), diag.Bufferbloat.ThroughputMbp)
	}
	if diag.MTU.Tested {
		fmt.Printf("Path MTU:       %d / %d  (%s)\n", diag.MTU.DetectedMTU, diag.MTU.InterfaceMTU, diag.MTU.Detail)
	} else if diag.MTU.Detail != "" {
		fmt.Printf("Path MTU:       ?   (%s)\n", diag.MTU.Detail)
	}
	if diag.DNSRec.Primary != nil {
		fmt.Printf("Best DNS:       %s (%s)  p50=%s  %.0f%% OK\n",
			diag.DNSRec.Primary.Name, diag.DNSRec.Primary.TestedTarget, export.FormatDur(diag.DNSRec.Primary.P50Latency), diag.DNSRec.Primary.OverallRate)
	}

	if len(state.Warnings) > 0 {
		fmt.Println("\nNotices:")
		for _, w := range state.Warnings {
			fmt.Printf("  ! %s\n", w)
		}
	}

	fmt.Println("\nProposed Changes (Dry-Run Plan):")
	if len(plan) == 0 {
		fmt.Println("  ✓ Your network settings are already optimal — nothing to change.")
		return
	}
	for _, c := range plan {
		mark := "[✓]"
		if !c.Enabled {
			mark = "[ ]"
		}
		fmt.Printf("  %s [%s] %s\n", mark, strings.ToUpper(string(c.Risk)), c.Title)
		fmt.Printf("       %s  →  %s   (%s)\n", c.Before, c.After, c.Impact)
		if c.SkippedNote != "" {
			fmt.Printf("       note: %s\n", c.SkippedNote)
		}
	}
	if !optApply {
		fmt.Println("\nRun `resolvebench optimize --apply` to apply (auto-snapshot + verify + rollback).")
		if runtime.GOOS == "linux" {
			fmt.Println("Add `--tune-os` to also enable TCP BBR + fq queueing.")
		} else if runtime.GOOS == "windows" {
			fmt.Println("Add `--tune-os` to also restore TCP Receive Auto-Tuning if disabled.")
		}
	}
}

func printApplyReport(r osnet.ApplyReport) {
	fmt.Println("\nApply Result:")
	if r.SnapshotErr != "" {
		fmt.Printf("  ✗ Failed to save safety snapshot (aborted before making changes): %s\n", r.SnapshotErr)
		return
	}
	fmt.Printf("  Snapshot saved: %s  (revert anytime: resolvebench rollback %s)\n", r.SnapshotID, r.SnapshotID)
	for _, cr := range r.Results {
		if cr.Applied {
			fmt.Printf("  ✓ %s\n", cr.Title)
		} else {
			fmt.Printf("  ✗ %s — %s\n", cr.Title, cr.Error)
		}
	}
	if r.Verify.Passed {
		fmt.Printf("\n  ✓ Verified: DNS OK  (before %s → after %s, upstream %s → %s)\n",
			export.FormatDur(r.Verify.DNSBeforeP50), export.FormatDur(r.Verify.DNSAfterP50),
			export.FormatDur(r.Verify.UpBeforeP50), export.FormatDur(r.Verify.UpAfterP50))
	} else if r.RolledBack {
		fmt.Printf("\n  ! %s\n", r.RollbackMsg)
	} else if r.RollbackMsg != "" {
		fmt.Printf("\n  ✗ %s\n", r.RollbackMsg)
	}
}

func init() {
	optimizeCmd.Flags().BoolVar(&optApply, "apply", false, "Apply selected safe changes with snapshot & auto-rollback")
	optimizeCmd.Flags().BoolVarP(&optYes, "yes", "y", false, "Skip interactive confirmation prompt when using --apply")
	optimizeCmd.Flags().BoolVar(&optQuick, "quick", false, "Skip bufferbloat load test for ~3s diagnostics")
	optimizeCmd.Flags().BoolVar(&optTuneOS, "tune-os", false, "Include Tier B OS tuning (Linux BBR+fq / Windows TCP auto-tuning)")
	optimizeCmd.Flags().BoolVar(&optEncrypt, "encrypt", false, "Enable DoT (Linux) or DoH (Windows) even without detected hijacking")
	optimizeCmd.Flags().BoolVar(&optCDNCheck, "cdn-check", false, "Check TCP/TLS edge latency to resolved CDN IPs")
	optimizeCmd.Flags().BoolVar(&optForceVPN, "force-vpn", false, "Enable DNS changes even if a VPN/Tailscale interface is active")
	optimizeCmd.Flags().BoolVar(&optForceBattery, "force-battery", false, "Allow disabling Wi-Fi power-save while on battery")
	optimizeCmd.Flags().BoolVar(&optJSON, "json", false, "Output structured JSON")
	optimizeCmd.Flags().BoolVar(&optTUI, "tui", false, "Open interactive Bubble Tea Network Optimizer")
	optimizeCmd.Flags().IntVar(&optMinSavingMs, "min-saving-ms", 3, "Minimum median DNS improvement (ms) required to suggest switching")
}
