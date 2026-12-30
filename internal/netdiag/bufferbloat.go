package netdiag

import (
	"context"
	"io"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"
)

const defaultLoadURL = "https://speed.cloudflare.com/__down?bytes=10000000" // 10 MB cap, streamed to io.Discard

// ProbeBufferbloat runs a short, memory-free HTTPS download stream (capped by time and bytes)
// while sampling TCP RTT to measure latency inflation under load (bufferbloat).
func ProbeBufferbloat(
	ctx context.Context,
	loadURL, rttTarget, rttPort string,
	idleP50 time.Duration,
	maxDur time.Duration,
	dial DialFunc,
) BufferbloatResult {
	res := BufferbloatResult{
		IdleP50: idleP50,
		Grade:   GradeUnknown,
	}
	if loadURL == "" {
		loadURL = defaultLoadURL
	}
	if rttTarget == "" {
		rttTarget = "1.1.1.1"
	}
	if rttPort == "" {
		rttPort = "443"
	}
	if maxDur <= 0 {
		maxDur = 2800 * time.Millisecond
	}
	if dial == nil {
		d := &net.Dialer{Timeout: 800 * time.Millisecond}
		dial = d.DialContext
	}

	bCtx, cancel := context.WithTimeout(ctx, maxDur)
	defer cancel()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		samples []time.Duration
		nBytes  int64
		dlErr   error
	)

	dlStart := time.Now()
	dlDone := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(dlDone)

		client := &http.Client{
			Timeout: maxDur,
			Transport: &http.Transport{
				DisableCompression: true,
			},
		}
		req, err := http.NewRequestWithContext(bCtx, http.MethodGet, loadURL, nil)
		if err != nil {
			dlErr = err
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			dlErr = err
			return
		}
		defer resp.Body.Close()

		// Stream directly into io.Discard: zero heap buffering.
		n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 12*1024*1024))
		mu.Lock()
		nBytes = n
		if err != nil && bCtx.Err() == nil {
			dlErr = err
		}
		mu.Unlock()
	}()

	// Let TCP slow-start ramp briefly before measuring loaded latency.
	select {
	case <-bCtx.Done():
	case <-dlDone:
	case <-time.After(300 * time.Millisecond):
	}

	addr := net.JoinHostPort(rttTarget, rttPort)
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-bCtx.Done():
			break loop
		case <-dlDone:
			break loop
		case <-ticker.C:
			pCtx, pCancel := context.WithTimeout(bCtx, 650*time.Millisecond)
			s := time.Now()
			conn, err := dial(pCtx, "tcp", addr)
			elapsed := time.Since(s)
			pCancel()
			if err == nil {
				_ = conn.Close()
				mu.Lock()
				samples = append(samples, elapsed)
				mu.Unlock()
			}
		}
	}

	cancel()
	wg.Wait()
	elapsed := time.Since(dlStart)

	if nBytes > 0 && elapsed > 0 {
		res.ThroughputMbp = (float64(nBytes) * 8.0) / elapsed.Seconds() / 1_000_000.0
	}
	res.Samples = len(samples)
	if len(samples) == 0 {
		if dlErr != nil {
			res.Error = dlErr.Error()
		} else {
			res.Error = "no loaded latency samples collected"
		}
		return res
	}

	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	res.LoadedP50 = percentile(samples, 0.50)
	res.LoadedP95 = percentile(samples, 0.95)
	if res.LoadedP50 > res.IdleP50 && res.IdleP50 > 0 {
		res.DeltaP50 = res.LoadedP50 - res.IdleP50
	}
	res.Grade = GradeBufferbloat(res.DeltaP50)
	return res
}

// GradeBufferbloat uses Waveform-aligned loaded latency delta thresholds.
func GradeBufferbloat(delta time.Duration) Grade {
	switch {
	case delta < 5*time.Millisecond:
		return GradeAPlus
	case delta < 30*time.Millisecond:
		return GradeA
	case delta < 60*time.Millisecond:
		return GradeB
	case delta < 200*time.Millisecond:
		return GradeC
	case delta < 400*time.Millisecond:
		return GradeD
	default:
		return GradeF
	}
}
