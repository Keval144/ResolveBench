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
the fastest, most reliable DNS for your network.

Reports p50/p95/p99 latency, jitter, DNSSEC validation, hijack detection,
both primary and secondary endpoints, and bounded [0-100] scores.`,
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
	rootCmd.AddCommand(versionCmd)
}
