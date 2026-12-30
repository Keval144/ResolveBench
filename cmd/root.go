package cmd

import (
	"fmt"
	"os"

	"resolvebench/internal/tui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:     "resolvebench",
	Short:   "DNS benchmark & resolver lab with TUI and headless CLI",
	Version: Version,
	Long: `ResolveBench benchmarks DNS resolvers across UDP, TCP, DoT, and DoH to find
the fastest, most reliable DNS for your network, and includes a safe
cross-platform Network Optimizer (Windows & Linux) with snapshots and rollback.

Reports p50/p95/p99 latency, jitter, DNSSEC validation, hijack detection,
both primary and secondary endpoints, path MTU, bufferbloat, and [0-100] scores.

Note:
  Running ResolveBench without --apply is strictly read-only and never changes
  your OS settings. Only "optimize --apply" and "rollback" modify system state.`,
	Example: `  resolvebench                          # Open interactive TUI
  resolvebench run --profile flash      # ~2s headless DNS benchmark
  resolvebench doctor                   # Quick OS DNS, DNSSEC, hijack & DoT/DoH check
  resolvebench optimize                 # Safe dry-run latency diagnosis & fix plan
  resolvebench optimize --tui           # Interactive Bubble Tea Network Optimizer
  resolvebench rollback --list          # List saved network snapshots
  resolvebench list-dns                 # Show built-in DNS provider catalog`,
	RunE: func(cmd *cobra.Command, args []string) error {
		m := tui.NewModel(Version)
		p := tea.NewProgram(&m, tea.WithAltScreen())
		m.Program = p

		if _, err := p.Run(); err != nil {
			return err
		}
		return nil
	},
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.Version = Version
	rootCmd.AddCommand(listDNSCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(doctorCmd)
	rootCmd.AddCommand(optimizeCmd)
	rootCmd.AddCommand(rollbackCmd)
	rootCmd.AddCommand(versionCmd)
}
