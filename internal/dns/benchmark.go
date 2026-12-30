package dns

import (
	"context"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"resolvebench/internal/models"

	"github.com/miekg/dns"
)

type BenchOptions struct {
	Providers     []Provider
	Domains       []string
	Protocol      models.Protocol
	Profile       models.BenchProfile
	ScoreProfile  models.ScoreProfile
	Timeout       time.Duration
	Adaptive      bool
	IncludeCold   bool
	IncludeQTypes bool
	IncludeFilter bool
}

type progressFn func(current, total int, label string)

// ProgressTracker provides lock-free counters for throttled 30 FPS TUI snapshots.
type ProgressTracker struct {
	Total        int
	Current      atomic.Int64
	QueriesSent  atomic.Int64
	QueriesOK    atomic.Int64
	QueriesFail  atomic.Int64
	CircuitOpens atomic.Int64
	mu           sync.RWMutex
	phase        string
	label        string
	leaders      []models.ProviderResult
}

func (pt *ProgressTracker) SetStatus(phase, label string) {
	pt.mu.Lock()
	pt.phase = phase
	pt.label = label
	pt.mu.Unlock()
}

func (pt *ProgressTracker) SetLeaders(l []models.ProviderResult) {
	cp := make([]models.ProviderResult, len(l))
	copy(cp, l)
	pt.mu.Lock()
	pt.leaders = cp
	pt.mu.Unlock()
}

func (pt *ProgressTracker) Snapshot(elapsed time.Duration) models.ProgressSnapshot {
	pt.mu.RLock()
	phase, label := pt.phase, pt.label
	var leaders []models.ProviderResult
	if len(pt.leaders) > 0 {
		leaders = make([]models.ProviderResult, len(pt.leaders))
		copy(leaders, pt.leaders)
	}
	pt.mu.RUnlock()

	return models.ProgressSnapshot{
		Current:      int(pt.Current.Load()),
		Total:        pt.Total,
		Phase:        phase,
		Label:        label,
		Elapsed:      elapsed,
		QueriesSent:  pt.QueriesSent.Load(),
		QueriesOK:    pt.QueriesOK.Load(),
		QueriesFail:  pt.QueriesFail.Load(),
		CircuitOpens: pt.CircuitOpens.Load(),
		LiveLeaders:  leaders,
	}
}

// RunBenchmark preserves compatibility with older callers.
func RunBenchmark(ctx context.Context, prog progressFn) []models.ProviderResult {
	res, _ := RunBenchmarkWithOptions(ctx, BenchOptions{
		Providers:    DefaultProviders(),
		Domains:      BenchDomains,
		Protocol:     models.ProtocolUDP,
		Profile:      models.ProfileStandard,
		ScoreProfile: models.ScoreBalanced,
	}, nil, prog)
	return res
}

type endpointState struct {
	provider        Provider
	target          string
	isSecondary     bool
	client          *EndpointClient
	domainSamples   [][]models.QuerySample
	allOK           []time.Duration
	rcodes          map[string]int
	attempts        int
	successes       int
	timeouts        int
	consecTimeouts  int
	circuitOpened   bool
	converged       bool
	dnssec          models.DNSSECStatus
	dnssecAD        bool
	hijack          models.HijackStatus
	hijackDetail    string
	serverIdentity  string
	truncatedCount  int
	coldNXDomain    time.Duration
	negCache        time.Duration
	qtypes          []models.QTypeStats
	filterInfo      *models.FilterProbeResult
	timeoutCap      time.Duration
	mu              sync.Mutex
}

// RunBenchmarkWithOptions executes an interleaved, jitter-aware, circuit-breaker-protected
// wire-level DNS benchmark across all selected providers (and secondary IPs in standard/deep profiles).
func RunBenchmarkWithOptions(
	ctx context.Context,
	opts BenchOptions,
	tracker *ProgressTracker,
	prog progressFn,
) ([]models.ProviderResult, models.Recommendation) {
	if opts.Protocol == "" {
		opts.Protocol = models.ProtocolUDP
	}
	if opts.Profile == "" {
		opts.Profile = models.ProfileStandard
	}
	if opts.ScoreProfile == "" {
		opts.ScoreProfile = models.ScoreBalanced
	}
	spec := ResolveProfileSpec(opts.Profile)
	if opts.Timeout > 0 {
		spec.Timeout = opts.Timeout
	}

	providers := opts.Providers
	if len(providers) == 0 {
		providers = DefaultProviders()
	}
	domains := opts.Domains
	if len(domains) == 0 {
		domains = BenchDomains
	}
	if spec.MaxDomains > 0 && len(domains) > spec.MaxDomains {
		domains = domains[:spec.MaxDomains]
	}

	// Build endpoint list (filter to providers supporting requested protocol).
	var endpoints []*endpointState
	for _, p := range providers {
		if !SupportsProtocol(p, opts.Protocol) {
			continue
		}
		endpoints = append(endpoints, newEndpointState(p, p.PrimaryDNS, false, opts.Protocol, spec.Timeout, len(domains)))
		if spec.TestSecondary && p.SecondaryDNS != "" && p.SecondaryDNS != p.PrimaryDNS && opts.Protocol != models.ProtocolDoH {
			endpoints = append(endpoints, newEndpointState(p, p.SecondaryDNS, true, opts.Protocol, spec.Timeout, len(domains)))
		}
	}
	defer func() {
		for _, ep := range endpoints {
			ep.client.Close()
		}
	}()

	if len(endpoints) == 0 {
		return nil, models.Recommendation{}
	}

	totalSteps := len(endpoints) * (spec.Warmups + spec.Rounds*len(domains))
	if spec.RunProbes {
		totalSteps += len(endpoints)
	}
	if tracker != nil {
		tracker.Total = totalSteps
		tracker.SetStatus("Warm-up", fmt.Sprintf("Warming %d endpoints (%s)", len(endpoints), opts.Protocol))
	}

	var step atomic.Int64
	advance := func(phase, label string) {
		cur := int(step.Add(1))
		if tracker != nil {
			tracker.Current.Store(int64(cur))
			tracker.SetStatus(phase, label)
		}
		if prog != nil {
			prog(cur, totalSteps, label)
		}
	}

	// 1. Warm-up pass (discarded from latency stats) in parallel across endpoints.
	var wg sync.WaitGroup
	for _, ep := range endpoints {
		wg.Add(1)
		go func(e *endpointState) {
			defer wg.Done()
			for w := 0; w < spec.Warmups && ctx.Err() == nil; w++ {
				_ = e.client.Query(ctx, domains[0], dns.TypeA, false)
			}
		}(ep)
	}
	wg.Wait()
	warmDone := step.Add(int64(len(endpoints) * spec.Warmups))
	if tracker != nil {
		tracker.Current.Store(warmDone)
	}

	// 2. Interleaved randomized rounds — every provider sees the same network conditions!
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	order := make([]int, len(endpoints))
	for i := range order {
		order[i] = i
	}

	for round := 0; round < spec.Rounds && ctx.Err() == nil; round++ {
		rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		phase := fmt.Sprintf("Round %d/%d", round+1, spec.Rounds)

		for di, domain := range domains {
			if ctx.Err() != nil {
				break
			}
			// Execute current domain across endpoints concurrently (capped safely to <= 4)
			sem := make(chan struct{}, min(len(endpoints), 4))
			var dWg sync.WaitGroup

			for _, ei := range order {
				ep := endpoints[ei]
				if ep.isCircuitOpen() || ep.isConverged() {
					advance(phase, ep.label()+" (fast-done)")
					continue
				}
				dWg.Add(1)
				go func(e *endpointState, idx int, dom string) {
					defer dWg.Done()
					select {
					case sem <- struct{}{}:
					case <-ctx.Done():
						return
					}
					defer func() { <-sem }()

					sample := e.client.Query(ctx, dom, dns.TypeA, false)
					if tracker != nil {
						tracker.QueriesSent.Add(1)
						if sample.OK {
							tracker.QueriesOK.Add(1)
						} else if sample.ErrClass != models.ErrCancelled {
							tracker.QueriesFail.Add(1)
						}
					}

					e.record(idx, sample, spec.CircuitFailures, tracker)
					advance(phase, fmt.Sprintf("%s · %s", e.label(), dom))
				}(ep, di, domain)
			}
			dWg.Wait()

			if spec.Spacing > 0 && ctx.Err() == nil {
				select {
				case <-time.After(spec.Spacing):
				case <-ctx.Done():
				}
			}
		}

		// Adaptive early-stopping: after >= 24 clean samples, stop polling endpoints
		// whose median latency has tightly converged (saves ~40-60% runtime on deep runs).
		if opts.Adaptive && round >= 2 {
			for _, ep := range endpoints {
				ep.checkConvergence(24)
			}
		}

		// Publish live provisional leaderboard after each round for 30 FPS TUI!
		if tracker != nil {
			live := buildResults(endpoints, domains, opts.Protocol, opts.ScoreProfile)
			tracker.SetLeaders(live)
		}
	}

	// 3. Security, cache-tier, record-type & filtering probes (run concurrently per endpoint).
	runCold := opts.IncludeCold || opts.Profile == models.ProfileStandard || opts.Profile == models.ProfileDeep
	runQTypes := opts.IncludeQTypes || opts.Profile == models.ProfileDeep
	runFilter := opts.IncludeFilter
	if (spec.RunProbes || runCold || runQTypes || runFilter) && ctx.Err() == nil {
		var pWg sync.WaitGroup
		sem := make(chan struct{}, min(len(endpoints), 4))
		for _, ep := range endpoints {
			if ep.isCircuitOpen() {
				advance("Probes", ep.label()+" (skipped)")
				continue
			}
			pWg.Add(1)
			go func(e *endpointState) {
				defer pWg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-sem }()

				var (
					dnssec   models.DNSSECStatus = models.DNSSECUnknown
					dnssecAD bool
					hijack   models.HijackStatus = models.HijackUnknown
					hDetail  string
					identity string
					coldRTT  time.Duration
					negRTT   time.Duration
					qtypes   []models.QTypeStats
					fInfo    *models.FilterProbeResult
				)
				if spec.RunProbes {
					dnssec, dnssecAD = ProbeDNSSEC(ctx, e.client)
					hijack = ProbeNXDOMAINHijack(ctx, e.client)
					if hijack == models.HijackDetected {
						hDetail = "nxdomain"
					}
					if opts.Protocol == models.ProtocolUDP || opts.Protocol == models.ProtocolTCP {
						identity = ProbeServerIdentity(ctx, e.client)
					}
				}
				if runCold {
					coldRTT, negRTT = ProbeCacheTiers(ctx, e.client)
				}
				if runQTypes {
					qtypes = ProbeRecordTypes(ctx, e.client, domains[0])
				}
				if runFilter {
					fInfo = ProbeFiltering(ctx, e.client, DefaultFilterCanaries)
				}

				e.mu.Lock()
				e.dnssec = dnssec
				e.dnssecAD = dnssecAD
				e.hijack = hijack
				e.hijackDetail = hDetail
				e.serverIdentity = identity
				e.coldNXDomain = coldRTT
				e.negCache = negRTT
				e.qtypes = qtypes
				e.filterInfo = fInfo
				e.mu.Unlock()
				advance("Probes", "Security · "+e.label())
			}(ep)
		}
		pWg.Wait()
	}

	results := buildResults(endpoints, domains, opts.Protocol, opts.ScoreProfile)
	if DetectCrossProviderHijack(results) {
		for i := range results {
			if !results[i].IsSystem && results[i].ServerIdentity != "" {
				results[i].Hijack = models.HijackDetected
				if results[i].HijackDetail == "" {
					results[i].HijackDetail = "transparent"
				} else if results[i].HijackDetail != "transparent" {
					results[i].HijackDetail = "both"
				}
			}
		}
	}
	rec := BuildRecommendation(results)
	return results, rec
}

func newEndpointState(p Provider, target string, isSecondary bool, proto models.Protocol, timeout time.Duration, domainCount int) *endpointState {
	return &endpointState{
		provider:      p,
		target:        target,
		isSecondary:   isSecondary,
		client:        NewEndpointClient(p, target, proto, timeout),
		domainSamples: make([][]models.QuerySample, domainCount),
		rcodes:        make(map[string]int),
		dnssec:        models.DNSSECUnknown,
		hijack:        models.HijackUnknown,
		timeoutCap:    timeout,
	}
}

func (e *endpointState) label() string {
	if e.isSecondary {
		return e.provider.Name + " #2"
	}
	return e.provider.Name
}

func (e *endpointState) isCircuitOpen() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.circuitOpened
}

func (e *endpointState) isConverged() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.converged
}

// checkConvergence marks an endpoint converged once it has enough clean samples
// and very tight jitter (MAD <= 1.5ms or <= 8% of median).
func (e *endpointState) checkConvergence(minSamples int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.converged || e.circuitOpened || e.timeouts > 0 || len(e.allOK) < minSamples {
		return
	}
	if e.successes != e.attempts {
		return
	}
	sorted := make([]time.Duration, len(e.allOK))
	copy(sorted, e.allOK)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	med := Percentile(sorted, 50)
	mad := ComputeMAD(sorted)
	if mad <= 1500*time.Microsecond || (med > 0 && float64(mad)/float64(med) <= 0.08) {
		e.converged = true
	}
}

func (e *endpointState) record(domainIdx int, s models.QuerySample, threshold int, tracker *ProgressTracker) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.ErrClass == models.ErrCancelled {
		return
	}
	e.domainSamples[domainIdx] = append(e.domainSamples[domainIdx], s)
	e.attempts++
	if s.RcodeName != "" {
		e.rcodes[s.RcodeName]++
	}
	if s.Truncated {
		e.truncatedCount++
	}
	if s.OK {
		e.successes++
		e.consecTimeouts = 0
		e.allOK = append(e.allOK, s.Latency)
	} else if s.ErrClass == models.ErrTimeout {
		e.timeouts++
		e.consecTimeouts++
		if threshold > 0 && e.successes == 0 && e.consecTimeouts >= threshold && !e.circuitOpened {
			e.circuitOpened = true
			if tracker != nil {
				tracker.CircuitOpens.Add(1)
			}
		}
	}
}

func buildResults(endpoints []*endpointState, domains []string, proto models.Protocol, scoreProfile models.ScoreProfile) []models.ProviderResult {
	results := make([]models.ProviderResult, len(endpoints))
	for i, ep := range endpoints {
		ep.mu.Lock()
		domainRes := make([]models.DomainResult, len(domains))
		for di, d := range domains {
			domainRes[di] = summarizeSamples(d, ep.domainSamples[di])
		}
		rate := 0.0
		if ep.attempts > 0 {
			rate = (float64(ep.successes) / float64(ep.attempts)) * 100.0
		}
		rcodes := make(map[string]int, len(ep.rcodes))
		for k, v := range ep.rcodes {
			rcodes[k] = v
		}
		name := ep.provider.Name
		if ep.isSecondary {
			name += " (2)"
		}
		r := models.ProviderResult{
			ID:             ep.provider.ID,
			Name:           name,
			PrimaryDNS:     ep.provider.PrimaryDNS,
			SecondaryDNS:   ep.provider.SecondaryDNS,
			TestedTarget:   ep.target,
			Protocol:       proto,
			UseCase:        ep.provider.UseCase,
			Category:       ep.provider.Category,
			IsSystem:       ep.provider.IsSystem,
			IsSecondary:    ep.isSecondary,
			SupportsECS:    ep.provider.SupportsECS,
			DoTHost:        ep.provider.DoTHost,
			DoHURL:         ep.provider.DoHURL,
			Domains:        domainRes,
			ConnectTime:    ep.client.ConnectTime(),
			ColdNXDomain:   ep.coldNXDomain,
			NegCache:       ep.negCache,
			QTypes:         ep.qtypes,
			OverallRate:    rate,
			Attempts:       ep.attempts,
			Successes:      ep.successes,
			Timeouts:       ep.timeouts,
			TruncatedCount: ep.truncatedCount,
			LowConfidence:  ep.attempts > 0 && ep.attempts < 30,
			CircuitOpened:  ep.circuitOpened,
			DNSSEC:         ep.dnssec,
			DNSSECADFlag:   ep.dnssecAD,
			Hijack:         ep.hijack,
			HijackDetail:   ep.hijackDetail,
			ServerIdentity: ep.serverIdentity,
			FilterInfo:     ep.filterInfo,
			Rcodes:         rcodes,
		}
		timeoutCap := ep.timeoutCap
		allOK := append([]time.Duration(nil), ep.allOK...)
		ep.mu.Unlock()

		aggregateProviderSamples(&r, allOK)
		// Compute Penalized Average Response (PAR): failed/timed-out queries count at timeout cap.
		if r.Attempts > 0 {
			var sumOK int64
			for _, d := range allOK {
				sumOK += d.Nanoseconds()
			}
			failed := r.Attempts - r.Successes
			if timeoutCap <= 0 {
				timeoutCap = 1200 * time.Millisecond
			}
			r.PARLatency = time.Duration((sumOK + int64(failed)*timeoutCap.Nanoseconds()) / int64(r.Attempts))
		}
		results[i] = r
	}

	scoreResultsWithProfile(results, scoreProfile)
	sortResults(results)
	return results
}

// BuildRecommendation selects tested primary and secondary endpoints.
// Uses provider diversity by default for outage resilience, or single-provider pairing
// when the winning provider performs filtering/ad-blocking (mixing breaks filtering!).
func BuildRecommendation(results []models.ProviderResult) models.Recommendation {
	var viable []models.ProviderResult
	for _, r := range results {
		if r.Score > 0 && r.OverallRate > 0 && !r.IsSystem {
			viable = append(viable, r)
		}
	}
	if len(viable) == 0 {
		return models.Recommendation{Rationale: "No reachable DNS endpoints found."}
	}

	primary := viable[0]
	rec := models.Recommendation{
		Primary: &primary,
		Mode:    "diversity",
	}

	// If primary is a filtering provider (adblock/family), prefer its own tested secondary.
	if primary.Category == "adblock" || primary.Category == "family" {
		for i := 1; i < len(viable); i++ {
			if viable[i].ID == primary.ID && viable[i].TestedTarget != primary.TestedTarget {
				sec := viable[i]
				rec.Secondary = &sec
				rec.Mode = "single_provider"
				rec.Note = "Paired with same provider's secondary IP to preserve consistent DNS filtering."
				break
			}
		}
	}

	if rec.Secondary == nil {
		for i := 1; i < len(viable); i++ {
			if viable[i].ID != primary.ID {
				sec := viable[i]
				rec.Secondary = &sec
				break
			}
		}
	}
	if rec.Secondary == nil && len(viable) > 1 {
		sec := viable[1]
		rec.Secondary = &sec
		rec.Mode = "single_provider"
	}

	rec.Rationale = fmt.Sprintf(
		"Best score (%.1f) with %s p50, %.0f%% reliability, %s jitter.",
		primary.Score,
		primary.P50Latency.Round(100*time.Microsecond),
		primary.OverallRate,
		primary.JitterIQR.Round(100*time.Microsecond),
	)

	// Compare against System DNS baseline if tested (avoid telling user to switch to the exact same IP!).
	for _, r := range results {
		if r.IsSystem && r.OverallRate >= 99 && r.P50Latency > 0 {
			if r.TestedTarget == primary.TestedTarget {
				rec.Note = fmt.Sprintf("Your System DNS already uses the top resolver (%s).", primary.TestedTarget)
				break
			}
			diff := r.P50Latency - primary.P50Latency
			if diff < 3*time.Millisecond && diff > -3*time.Millisecond {
				rec.Note = "Your current System DNS is already within 3ms of the top provider — switch only for privacy, encryption, or filtering."
			} else if diff >= 3*time.Millisecond {
				rec.Note = fmt.Sprintf("Switching could save ~%s median DNS lookup time vs System DNS (%s).",
					diff.Round(100*time.Microsecond), r.P50Latency.Round(100*time.Microsecond))
			}
			break
		}
	}

	// Detect hijack warning across any tested endpoint.
	for _, r := range results {
		if r.Hijack == models.HijackDetected {
			rec.Note = "Possible DNS/NXDOMAIN hijacking detected on UDP/53 — consider DoH or DoT."
			break
		}
	}

	return rec
}

func SortByKey(results []models.ProviderResult, key string) {
	sort.Slice(results, func(i, j int) bool {
		switch key {
		case "p50":
			return compareLatency(results[i].P50Latency, results[j].P50Latency)
		case "p95":
			return compareLatency(results[i].P95Latency, results[j].P95Latency)
		case "jitter":
			return compareLatency(results[i].JitterIQR, results[j].JitterIQR)
		case "rate":
			return results[i].OverallRate > results[j].OverallRate
		default:
			return results[i].Score > results[j].Score
		}
	})
}

func compareLatency(a, b time.Duration) bool {
	if a == 0 && b == 0 {
		return false
	}
	if a == 0 {
		return false
	}
	if b == 0 {
		return true
	}
	return a < b
}
