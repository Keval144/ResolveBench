package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/osnet"

	"github.com/spf13/cobra"
)

var rollbackList bool

var rollbackCmd = &cobra.Command{
	Use:   "rollback [snapshot-id]",
	Short: "List or restore saved network optimization snapshots",
	Long: `List or restore OS network settings captured before ResolveBench applied
optimizations (DNS, DoT, MTU, Wi-Fi power-save, and Linux sysctl / Windows TCP
auto-tuning).

Warnings:
  - --list is strictly read-only.
  - Restoring a snapshot requests sudo automatically on Linux; on Windows run in
    an Administrator terminal.
  - Restoring DNS via NetworkManager (nmcli) briefly reconnects the active
    interface (1–3s drop).
  - If you switched Wi-Fi networks or VPNs since the snapshot was taken, inspect
    the snapshot details with --list before restoring.`,
	Example: `  resolvebench rollback --list                 # List saved snapshots
  resolvebench rollback                        # Linux: prompts for sudo, restores latest
  resolvebench rollback 20261230-184500        # Linux: restore specific snapshot
  resolvebench rollback                        # Windows (Admin): restore latest`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if rollbackList {
			snaps, err := osnet.ListSnapshots()
			if err != nil {
				return err
			}
			if len(snaps) == 0 {
				fmt.Println("No saved network snapshots found.")
				return nil
			}
			fmt.Println("Saved ResolveBench Network Snapshots:")
			for _, s := range snaps {
				dnsStr := "auto/DHCP"
				if len(s.DNSServers) > 0 {
					dnsStr = strings.Join(s.DNSServers, ", ")
				}
				fmt.Printf("  %-22s  %s  iface=%-10s  dns=%s  mtu=%d\n",
					s.ID, s.Timestamp.Local().Format("2006-01-02 15:04:05"), s.Interface, dnsStr, s.MTU)
			}
			return nil
		}

		if err := ensureLinuxElevation(); err != nil {
			return err
		}

		target := "latest"
		if len(args) > 0 {
			target = args[0]
		}
		snap, err := osnet.LoadSnapshot(target)
		if err != nil {
			return err
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		fmt.Printf("Restoring snapshot %s (%s / %s)...\n", snap.ID, snap.OS, snap.Interface)
		if err := osnet.RestoreSnapshotWithRunner(ctx, snap, nil); err != nil {
			return fmt.Errorf("rollback failed: %w", err)
		}
		fmt.Println("✓ Network settings restored.")
		return nil
	},
}

func init() {
	rollbackCmd.Flags().BoolVar(&rollbackList, "list", false, "List saved snapshots instead of restoring")
}
