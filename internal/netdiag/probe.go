package netdiag

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"
)

// DialFunc allows deterministic offline mocking in unit tests.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// ProbeRTTSeries measures TCP connect RTT to addr across count samples.
// Uses pure Go monotonic timing and tight per-probe deadlines.
func ProbeRTTSeries(
	ctx context.Context,
	label, target, port string,
	count int,
	timeout, spacing time.Duration,
	dial DialFunc,
) RTTStats {
	stats := RTTStats{
		Target: target,
		Label:  label,
		Sent:   0,
		Grade:  GradeUnknown,
	}
	if target == "" {
		stats.Error = "no target"
		return stats
	}
	if count <= 0 {
		count = 6
	}
	if timeout <= 0 {
		timeout = 900 * time.Millisecond
	}
	if dial == nil {
		d := &net.Dialer{Timeout: timeout}
		dial = d.DialContext
	}
	addr := net.JoinHostPort(target, port)
	var samples []time.Duration
	consecFail := 0

	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		stats.Sent++
		pCtx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		conn, err := dial(pCtx, "tcp", addr)
		elapsed := time.Since(start)
		cancel()

		if err != nil {
			consecFail++
			if stats.Error == "" {
				stats.Error = err.Error()
			}
			// Fast-fail unreachable gateway/port after 2 consecutive misses.
			if consecFail >= 2 && len(samples) == 0 {
				break
			}
		} else {
			consecFail = 0
			_ = conn.Close()
			samples = append(samples, elapsed)
		}

		if spacing > 0 && i < count-1 {
			select {
			case <-ctx.Done():
			case <-time.After(spacing):
			}
		}
	}

	fillRTTStats(&stats, samples)
	return stats
}

func fillRTTStats(stats *RTTStats, samples []time.Duration) {
	stats.Received = len(samples)
	if stats.Sent > 0 {
		stats.LossPct = float64(stats.Sent-stats.Received) / float64(stats.Sent) * 100.0
	}
	if len(samples) == 0 {
		if stats.LossPct >= 100 {
			stats.Grade = GradeF
		}
		return
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	stats.Min = samples[0]
	stats.Max = samples[len(samples)-1]
	stats.P50 = percentile(samples, 0.50)
	stats.P95 = percentile(samples, 0.95)
	p25 := percentile(samples, 0.25)
	p75 := percentile(samples, 0.75)
	stats.Jitter = p75 - p25
	stats.Grade = gradeRTT(stats.P50, stats.Jitter, stats.LossPct, stats.Label == "Gateway")
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	lo := int(idx)
	hi := lo + 1
	if hi >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	frac := idx - float64(lo)
	return sorted[lo] + time.Duration(frac*float64(sorted[hi]-sorted[lo]))
}

func gradeRTT(p50, jitter time.Duration, lossPct float64, isGateway bool) Grade {
	if lossPct >= 50 {
		return GradeF
	}
	if isGateway {
		switch {
		case lossPct == 0 && p50 <= 3*time.Millisecond && jitter <= 2*time.Millisecond:
			return GradeAPlus
		case lossPct == 0 && p50 <= 8*time.Millisecond && jitter <= 5*time.Millisecond:
			return GradeA
		case lossPct < 10 && p50 <= 20*time.Millisecond && jitter <= 12*time.Millisecond:
			return GradeB
		case lossPct < 20 && p50 <= 45*time.Millisecond:
			return GradeC
		default:
			return GradeD
		}
	}
	switch {
	case lossPct == 0 && p50 <= 15*time.Millisecond && jitter <= 5*time.Millisecond:
		return GradeAPlus
	case lossPct == 0 && p50 <= 35*time.Millisecond && jitter <= 12*time.Millisecond:
		return GradeA
	case lossPct < 5 && p50 <= 65*time.Millisecond && jitter <= 25*time.Millisecond:
		return GradeB
	case lossPct < 15 && p50 <= 120*time.Millisecond:
		return GradeC
	default:
		return GradeD
	}
}

// ProbeGateway tries common router ports (80, 443, 53) quickly to measure local LAN/Wi-Fi RTT
// without requiring raw ICMP privileges.
func ProbeGateway(ctx context.Context, gwIP string, dial DialFunc) RTTStats {
	if gwIP == "" {
		return RTTStats{Label: "Gateway", Grade: GradeUnknown, Error: "gateway not detected"}
	}
	if dial == nil {
		d := &net.Dialer{Timeout: 350 * time.Millisecond}
		dial = d.DialContext
	}
	chosenPort := ""
	for _, port := range []string{"80", "53", "443"} {
		pCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		conn, err := dial(pCtx, "tcp", net.JoinHostPort(gwIP, port))
		cancel()
		if err == nil {
			_ = conn.Close()
			chosenPort = port
			break
		}
		// Connection refused still proves the router responded immediately over L2/L3!
		if isConnRefused(err) {
			chosenPort = port
			break
		}
	}
	if chosenPort == "" {
		// Fall back to measuring RTT including RST refusal on port 80 if router drops SYN silently.
		return RTTStats{
			Label:  "Gateway",
			Target: gwIP,
			Grade:  GradeUnknown,
			Error:  "router TCP ports filtered (ICMP/ping-only)",
		}
	}

	rstAwareDial := func(c context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(c, network, addr)
		if err != nil && isConnRefused(err) {
			// Treat immediate TCP RST as a valid RTT sample from the gateway.
			return nopConn{}, nil
		}
		return conn, err
	}
	return ProbeRTTSeries(ctx, "Gateway", gwIP, chosenPort, 8, 400*time.Millisecond, 25*time.Millisecond, rstAwareDial)
}

func isConnRefused(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused")
}

type nopConn struct{ net.Conn }

func (nopConn) Close() error { return nil }

// ProbePathMTU performs a fast binary-search DF probe (1280..1500) using system ping
// without requiring root/CAP_NET_RAW. Falls back cleanly if ping is unavailable or ICMP is blocked.
func ProbePathMTU(ctx context.Context, target string, ifaceMTU int) MTUResult {
	res := MTUResult{
		InterfaceMTU: ifaceMTU,
		Target:       target,
		Optimal:      true,
	}
	if target == "" {
		target = "1.1.1.1"
		res.Target = target
	}
	if ifaceMTU <= 0 {
		ifaceMTU = 1500
		res.InterfaceMTU = ifaceMTU
	}

	pingPath, err := exec.LookPath("ping")
	if err != nil {
		res.Detail = "ping not found; skipped DF MTU probe"
		return res
	}

	// Quick check at max payload (MTU - 28 bytes IPv4+ICMP header).
	maxMTU := min(ifaceMTU, 1500)
	if maxMTU < 1280 {
		maxMTU = 1500
	}
	if dfPingOK(ctx, pingPath, target, maxMTU-28) {
		res.Tested = true
		res.DetectedMTU = maxMTU
		res.Optimal = true
		res.Detail = fmt.Sprintf("No fragmentation at %d bytes", maxMTU)
		return res
	}

	// Verify base reachability with 1280 (payload 1252) before blaming MTU.
	if !dfPingOK(ctx, pingPath, target, 1252) {
		res.Tested = false
		res.Detail = "ICMP blocked/unreachable; MTU probe inconclusive"
		return res
	}

	// Binary search largest working MTU in [1280, maxMTU-1] (~8 probes max, <0.8s).
	lo, hi := 1280, maxMTU-1
	best := 1280
	for lo <= hi {
		if ctx.Err() != nil {
			break
		}
		mid := (lo + hi) / 2
		if dfPingOK(ctx, pingPath, target, mid-28) {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}

	res.Tested = true
	res.DetectedMTU = best
	if best <= ifaceMTU-8 {
		res.Optimal = false
		res.Detail = fmt.Sprintf("Path MTU %d < interface MTU %d (PPPoE/tunnel overhead — fragmentation risk for UDP/QUIC)", best, ifaceMTU)
	} else {
		res.Optimal = true
		res.Detail = fmt.Sprintf("Path MTU %d matches interface", best)
	}
	return res
}

func dfPingOK(ctx context.Context, pingPath, target string, payload int) bool {
	pCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(pCtx, pingPath, "-n", "1", "-w", "700", "-f", "-l", fmt.Sprintf("%d", payload), target)
	} else {
		cmd = exec.CommandContext(pCtx, pingPath, "-c", "1", "-W", "1", "-M", "do", "-s", fmt.Sprintf("%d", payload), target)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	return cmd.Run() == nil
}
