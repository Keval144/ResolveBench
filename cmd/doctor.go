package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/models"

	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Run quick DNS health diagnostics (OS DNS, stub unwrap, DNSSEC, hijack, cache tiers, DoT/DoH)",
	Long: `Checks your current effective OS DNS resolver (unwrapping local stubs like
systemd-resolved), tests DNSSEC validation (AD flag + bogus signature rejection),
checks for NXDOMAIN hijacking, reads cache tier timing, and verifies whether
encrypted transports (DoT/853 and DoH/443) are reachable.

Note:
  Read-only command — never modifies OS settings.

Warning:
  Sends a few live DNS queries (including sigok/sigfail DNSSEC probes) to your
  current upstream resolver and Cloudflare. Results may be inconclusive offline
  or behind strict corporate firewalls.`,
	Example: `  resolvebench doctor`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
		defer cancel()

		info := dns.DetectSystemDNSInfo(true)
		if len(info.Raw) == 0 {
			fmt.Println("System DNS:  (could not detect)")
		} else if info.IsStub && len(info.Upstream) > 0 {
			fmt.Printf("System DNS:  %s (unwrapped from local stub %s)\n",
				strings.Join(info.Upstream, ", "), strings.Join(info.Raw, ", "))
			if len(info.DoTHints) > 0 {
				fmt.Printf("DoT Hints:   %s\n", strings.Join(info.DoTHints, ", "))
			}
		} else {
			fmt.Printf("System DNS:  %s (%s)\n", strings.Join(info.Upstream, ", "), info.Source)
		}

		// Check effective upstream DNSSEC, AD flag, NXDOMAIN hijack, server ID, and cache tiers.
		if len(info.Upstream) > 0 {
			target := info.Upstream[0]
			p := dns.Provider{ID: "system", Name: "System DNS", PrimaryDNS: target}
			ec := dns.NewEndpointClient(p, target, models.ProtocolUDP, 2*time.Second)
			defer ec.Close()
			secStatus, adFlag := dns.ProbeDNSSEC(ctx, ec)
			fmt.Printf("DNSSEC:      %s (AD=%t)\n", secStatus, adFlag)
			fmt.Printf("NXDOMAIN:    %s\n", dns.ProbeNXDOMAINHijack(ctx, ec))
			if id := dns.ProbeServerIdentity(ctx, ec); id != "" {
				fmt.Printf("Server ID:   %s\n", id)
			}
			cold, neg := dns.ProbeCacheTiers(ctx, ec)
			if cold > 0 {
				fmt.Printf("Cache Tiers: cold=%s  neg-cache=%s\n",
					cold.Round(100*time.Microsecond), neg.Round(100*time.Microsecond))
			}
		}

		// Quick reachability check on encrypted transports (Cloudflare UDP/DoT/DoH) with cold connect time.
		cf := dns.Providers[0]
		for _, proto := range []models.Protocol{models.ProtocolUDP, models.ProtocolDoT, models.ProtocolDoH} {
			ec := dns.NewEndpointClient(cf, cf.PrimaryDNS, proto, 2*time.Second)
			s := ec.Query(ctx, "cloudflare.com", 1, false)
			connT := ec.ConnectTime()
			ec.Close()
			if s.OK {
				extra := ""
				if connT > 0 {
					extra = fmt.Sprintf("  cold-connect=%s", connT.Round(100*time.Microsecond))
				}
				fmt.Printf("%-12s ok (%s)%s\n", strings.ToUpper(string(proto))+":", s.Latency.Round(100*time.Microsecond), extra)
			} else {
				fmt.Printf("%-12s failed (%s)\n", strings.ToUpper(string(proto))+":", s.ErrClass)
			}
		}
		return nil
	},
}
