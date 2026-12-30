package osnet

import (
	"context"
	"fmt"
	"net"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/models"
	"resolvebench/internal/netdiag"
)

// ApplyAndVerify snapshots the current OS state atomically, applies enabled changes,
// runs a fast A/B check, and automatically rolls back if DNS or internet breaks.
func ApplyAndVerify(
	ctx context.Context,
	state StateSnapshot,
	changes []NetworkChange,
	before netdiag.DiagReport,
	runner CmdRunner,
) ApplyReport {
	start := time.Now()
	if runner == nil {
		runner = DefaultRunner
	}
	report := ApplyReport{}

	var selected []NetworkChange
	for _, c := range changes {
		if c.Enabled {
			selected = append(selected, c)
		}
	}
	if len(selected) == 0 {
		report.Duration = time.Since(start)
		return report
	}

	// Capture atomic rollback snapshot BEFORE first mutation.
	snap := state
	snap.ID = time.Now().UTC().Format("20060102-150405.000")
	snap.Timestamp = time.Now().UTC()
	if _, err := SaveSnapshot(&snap); err != nil {
		report.SnapshotErr = err.Error()
		report.Duration = time.Since(start)
		return report
	}
	report.SnapshotID = snap.ID

	appliedAny := false
	for _, ch := range selected {
		res := applyOneChange(ctx, &snap, ch, runner)
		report.Results = append(report.Results, res)
		if res.Applied {
			appliedAny = true
		}
	}

	if !appliedAny {
		report.Duration = time.Since(start)
		return report
	}

	// Quick post-apply verification (DNS lookup + upstream RTT).
	v := verifyAfterApply(ctx, before)
	report.Verify = v

	if !v.Passed {
		if err := RestoreSnapshotWithRunner(ctx, &snap, runner); err != nil {
			report.RollbackMsg = fmt.Sprintf("auto-rollback FAILED: %v (run: resolvebench rollback %s)", err, snap.ID)
		} else {
			report.RolledBack = true
			report.RollbackMsg = fmt.Sprintf("Auto-rolled back to snapshot %s (%s)", snap.ID, v.FailureReason)
		}
	}
	report.Duration = time.Since(start)
	return report
}

func verifyAfterApply(ctx context.Context, before netdiag.DiagReport) VerifyResult {
	v := VerifyResult{
		UpBeforeP50: before.Upstream.P50,
	}
	for _, r := range before.DNSResults {
		if r.IsSystem && r.P50Latency > 0 {
			v.DNSBeforeP50 = r.P50Latency
			break
		}
	}

	// Allow brief OS resolver transition before probing.
	select {
	case <-ctx.Done():
		v.FailureReason = "cancelled"
		return v
	case <-time.After(250 * time.Millisecond):
	}

	// Verify DNS resolution using OS stub / system resolver.
	resolver := &net.Resolver{}
	var dnsLat []time.Duration
	for _, host := range []string{"cloudflare.com", "google.com", "github.com"} {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		s := time.Now()
		addrs, err := resolver.LookupHost(qCtx, host)
		elapsed := time.Since(s)
		cancel()
		if err == nil && len(addrs) > 0 {
			v.DNSOK = true
			dnsLat = append(dnsLat, elapsed)
		}
	}
	if len(dnsLat) > 0 {
		var sum time.Duration
		for _, d := range dnsLat {
			sum += d
		}
		v.DNSAfterP50 = sum / time.Duration(len(dnsLat))
	}

	// Verify direct upstream TCP connectivity.
	up := netdiag.ProbeRTTSeries(ctx, "Upstream", "1.1.1.1", "443", 3, 900*time.Millisecond, 25*time.Millisecond, nil)
	v.UpAfterP50 = up.P50

	if !v.DNSOK {
		// Secondary check against raw DNS engine in case OS stub is slow to refresh.
		sys := dns.DetectSystemDNS()
		if len(sys) > 0 {
			ec := dns.NewEndpointClient(dns.Provider{ID: "verify", PrimaryDNS: sys[0]}, sys[0], models.ProtocolUDP, 1500*time.Millisecond)
			sample := ec.Query(ctx, "cloudflare.com", 1, false)
			ec.Close()
			if sample.OK {
				v.DNSOK = true
				v.DNSAfterP50 = sample.Latency
			}
		}
	}

	if !v.DNSOK {
		v.Passed = false
		v.FailureReason = "DNS resolution failed after apply"
		return v
	}
	if up.Received == 0 && before.Upstream.Received > 0 {
		v.Passed = false
		v.FailureReason = "upstream TCP reachability lost"
		return v
	}
	if before.Upstream.P50 > 0 && up.P50 > before.Upstream.P50*3 && up.P50-before.Upstream.P50 > 80*time.Millisecond {
		v.Passed = false
		v.FailureReason = fmt.Sprintf("latency regressed severely (%s → %s)", before.Upstream.P50.Round(time.Millisecond), up.P50.Round(time.Millisecond))
		return v
	}

	v.Passed = true
	return v
}
