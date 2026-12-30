package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/export"
	"resolvebench/internal/models"
	"resolvebench/internal/network"
	"resolvebench/internal/routing"

	"github.com/spf13/cobra"
)

var (
	runProtocol     string
	runProfile      string
	runScoreProfile string
	runProviders    string
	runCustomDNS    []string
	runDomainsFile  string
	runAllProviders bool
	runNoSystem     bool
	runNoNetwork    bool
	runCDNCheck     bool
	runColdCheck    bool
	runQTypes       bool
	runFilterCheck  bool
	runAdaptive     bool
	runJSON         bool
	runCSV          bool
	runMD           bool
	runOutput       string
	runTimeout      time.Duration
)

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run a headless DNS benchmark (table, JSON, CSV, or Markdown)",
	Long: `Run ResolveBench non-interactively for scripts, CI, or quick terminal output.

Note:
  Read-only command — sends DNS queries (and optional TCP/TLS probes) without
  changing any OS network settings.

Warning:
  Avoid --profile deep in strict rate-limited networks; it sends many queries
  per resolver (use --adaptive or --profile quick for lighter traffic).`,
	Example: `  resolvebench run
  resolvebench run --profile flash
  resolvebench run --protocol doh --json -o results.json
  resolvebench run --providers cloudflare,google,quad9 --dns "PiHole=192.168.1.50"
  resolvebench run --cdn-check --cold --filter-check --md
  resolvebench run --domains ./sites.txt --score-profile speed --adaptive
  resolvebench run --all --csv -o dns-report.csv`,
	RunE: func(cmd *cobra.Command, args []string) error {
		proto, err := parseProtocol(runProtocol)
		if err != nil {
			return err
		}
		profile, err := parseBenchProfile(runProfile)
		if err != nil {
			return err
		}
		scoreProf, err := parseScoreProfile(runScoreProfile)
		if err != nil {
			return err
		}

		var ids []string
		if strings.TrimSpace(runProviders) != "" {
			ids = strings.Split(runProviders, ",")
		}
		providers, err := dns.SelectProviders(ids, runAllProviders, !runNoSystem)
		if err != nil {
			return err
		}

		for _, raw := range runCustomDNS {
			parts := strings.SplitN(raw, "=", 2)
			if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
				return fmt.Errorf("invalid --dns %q (expected Name=IP)", raw)
			}
			name := strings.TrimSpace(parts[0])
			ip := strings.TrimSpace(parts[1])
			providers = append(providers, dns.Provider{
				ID:          strings.ToLower(strings.ReplaceAll(name, " ", "-")),
				Name:        name,
				PrimaryDNS:  ip,
				SupportsECS: "unknown",
				Category:    "custom",
				UseCase:     "Custom Resolver",
				Default:     true,
			})
		}

		domains := dns.BenchDomains
		if runDomainsFile != "" {
			loaded, err := loadDomainsFile(runDomainsFile)
			if err != nil {
				return err
			}
			domains = loaded
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sysInfo := dns.DetectSystemDNSInfo(true)
		start := time.Now()
		results, rec := dns.RunBenchmarkWithOptions(ctx, dns.BenchOptions{
			Providers:     providers,
			Domains:       domains,
			Protocol:      proto,
			Profile:       profile,
			ScoreProfile:  scoreProf,
			Timeout:       runTimeout,
			Adaptive:      runAdaptive || profile == models.ProfileDeep,
			IncludeCold:   runColdCheck,
			IncludeQTypes: runQTypes,
			IncludeFilter: runFilterCheck,
		}, nil, nil)

		var netRes []models.NetworkResult
		if !runNoNetwork {
			netRes = network.RunLatencyTests(ctx, nil)
		}

		var cdnReport *models.CDNReport
		if runCDNCheck || profile == models.ProfileDeep {
			cdnReport = routing.VerifyCDNRouting(ctx, results, routing.DefaultCDNDomains, 1800*time.Millisecond, nil)
		}

		hijackWarn := false
		for _, r := range results {
			if r.Hijack == models.HijackDetected {
				hijackWarn = true
				break
			}
		}

		spec := dns.ResolveProfileSpec(profile)
		dCount := len(domains)
		if spec.MaxDomains > 0 && dCount > spec.MaxDomains {
			dCount = spec.MaxDomains
		}

		summary := models.BenchSummary{
			SchemaVersion:   "1.1",
			Version:         Version,
			Timestamp:       time.Now().UTC(),
			Duration:        time.Since(start),
			Protocol:        proto,
			Profile:         profile,
			ScoreProfile:    scoreProf,
			DomainCount:     dCount,
			SystemDNS:       sysInfo.Upstream,
			SystemDNSInfo:   &sysInfo,
			Results:         results,
			Network:         netRes,
			CDNReport:       cdnReport,
			Recommendation:  rec,
			HijackWarning:   hijackWarn,
			MethodologyNote: "Interleaved randomized rounds with warm-up discarded; p50/p95/p99/IQR over OK queries, PAR penalizes failures at timeout cap.",
			LimitsNote:      "Measures local latency, reliability, DNSSEC, hijack, and optional sample CDN routing now. Privacy policies, legal jurisdiction, and long-term SLA are metadata only.",
		}

		var out []byte
		switch {
		case runJSON:
			out, err = export.ToJSON(summary)
			if err != nil {
				return err
			}
			out = append(out, '\n')
		case runCSV:
			out, err = export.ToCSV(summary)
			if err != nil {
				return err
			}
		case runMD:
			out = []byte(export.ToMarkdown(summary))
		default:
			out = []byte(export.ToPlainTable(summary))
		}

		if runOutput != "" {
			return os.WriteFile(runOutput, out, 0o644)
		}
		_, err = os.Stdout.Write(out)
		return err
	},
}

func init() {
	runCmd.Flags().StringVarP(&runProtocol, "protocol", "p", "udp", "DNS protocol: udp, tcp, dot, doh")
	runCmd.Flags().StringVar(&runProfile, "profile", "standard", "Benchmark profile: flash, quick, standard, deep")
	runCmd.Flags().StringVar(&runScoreProfile, "score-profile", "balanced", "Scoring weights: balanced, speed, reliability")
	runCmd.Flags().StringVar(&runProviders, "providers", "", "Comma-separated provider IDs (e.g. cloudflare,google,quad9)")
	runCmd.Flags().StringArrayVar(&runCustomDNS, "dns", nil, "Custom DNS resolver as Name=IP (repeatable)")
	runCmd.Flags().StringVar(&runDomainsFile, "domains", "", "Path to newline-delimited domains file")
	runCmd.Flags().BoolVar(&runAllProviders, "all", false, "Include all built-in DNS providers and variants")
	runCmd.Flags().BoolVar(&runNoSystem, "no-system", false, "Exclude current OS System DNS baseline")
	runCmd.Flags().BoolVar(&runNoNetwork, "no-network", false, "Skip informational TCP reachability checks")
	runCmd.Flags().BoolVar(&runCDNCheck, "cdn-check", false, "Verify real TCP/TLS latency to returned CDN IPs (ECS routing impact)")
	runCmd.Flags().BoolVar(&runColdCheck, "cold", false, "Include cold NXDOMAIN vs repeat negative-cache probes")
	runCmd.Flags().BoolVar(&runQTypes, "qtypes", false, "Include AAAA and HTTPS (SVCB) record-type probes")
	runCmd.Flags().BoolVar(&runFilterCheck, "filter-check", false, "Classify ad/tracker blocking (informational only; never affects score)")
	runCmd.Flags().BoolVar(&runAdaptive, "adaptive", false, "Stop polling converged endpoints early to shorten benchmark runtime")
	runCmd.Flags().BoolVar(&runJSON, "json", false, "Output structured JSON")
	runCmd.Flags().BoolVar(&runCSV, "csv", false, "Output CSV")
	runCmd.Flags().BoolVar(&runMD, "md", false, "Output GitHub-ready Markdown report")
	runCmd.Flags().StringVarP(&runOutput, "output", "o", "", "Write output to file instead of stdout")
	runCmd.Flags().DurationVar(&runTimeout, "timeout", 0, "Override per-query timeout (e.g. 1s, 1500ms)")
}

func parseProtocol(s string) (models.Protocol, error) {
	switch models.Protocol(strings.ToLower(strings.TrimSpace(s))) {
	case models.ProtocolUDP, models.ProtocolTCP, models.ProtocolDoT, models.ProtocolDoH:
		return models.Protocol(strings.ToLower(strings.TrimSpace(s))), nil
	default:
		return "", fmt.Errorf("invalid protocol %q (use udp, tcp, dot, or doh)", s)
	}
}

func parseBenchProfile(s string) (models.BenchProfile, error) {
	switch models.BenchProfile(strings.ToLower(strings.TrimSpace(s))) {
	case models.ProfileFlash, models.ProfileQuick, models.ProfileStandard, models.ProfileDeep:
		return models.BenchProfile(strings.ToLower(strings.TrimSpace(s))), nil
	default:
		return "", fmt.Errorf("invalid profile %q (use flash, quick, standard, or deep)", s)
	}
}

func parseScoreProfile(s string) (models.ScoreProfile, error) {
	switch models.ScoreProfile(strings.ToLower(strings.TrimSpace(s))) {
	case models.ScoreBalanced, models.ScoreSpeed, models.ScoreReliability:
		return models.ScoreProfile(strings.ToLower(strings.TrimSpace(s))), nil
	default:
		return "", fmt.Errorf("invalid score-profile %q (use balanced, speed, or reliability)", s)
	}
}

func loadDomainsFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var domains []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		domains = append(domains, line)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(domains) == 0 {
		return nil, fmt.Errorf("no domains found in %s", path)
	}
	return domains, nil
}
