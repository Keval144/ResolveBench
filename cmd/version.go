package cmd

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

var (
	// Injected via GoReleaser -ldflags at build time.
	Version = "3.0.0-dev"
	Commit  = "local"
	Date    = "unknown"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version and build metadata",
	Long: `Print the ResolveBench version, git commit, build date, OS, and CPU architecture.

Note:
  Read-only & offline — makes no network requests.`,
	Example: `  resolvebench version`,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("resolvebench %s (%s, %s, %s/%s)\n", Version, Commit, Date, runtime.GOOS, runtime.GOARCH)
	},
}
