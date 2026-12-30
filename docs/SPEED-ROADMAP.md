# ResolveBench Speed & Performance Roadmap

> **Goal:** Make ResolveBench **blazingly fast** across every layer — **startup time, install time, benchmark wall-clock time, wire-query overhead, timing precision, TUI frame pacing, and test/CI speed** — *without sacrificing statistical accuracy*.

---

## 1. Current Speed Bottlenecks (Codebase Audit)

Every bottleneck below was verified directly in the current repository:

| # | Layer | Location | Current Bottleneck | Worst-Case / Measured Impact |
|---|---|---|---|---|
| S1 | **Dead-endpoint stall** | [`internal/dns/resolver.go:12`](../internal/dns/resolver.go), [`benchmark.go:15-16,45`](../internal/dns/benchmark.go) | `resolveTimeout = 3s`, `11 domains × 10 lookups = 110 queries` per provider, `5` workers, **no circuit breaker**. | **~66 seconds** stall for a single unreachable/blocked DNS provider! |
| S2 | **Sequential network checks** | [`internal/network/latency.go:12-60`](../internal/network/latency.go) | Loops over `dns.NetworkTargets` **sequentially** with `5s` dial timeout and ignores `ctx`. | **~25 seconds** worst case (5 targets × 5s), uninterruptible on cancel. |
| S3 | **Per-lookup resolver & socket churn** | [`internal/dns/resolver.go:22-27`](../internal/dns/resolver.go) | Allocates a brand-new `net.Resolver` and dials a new UDP socket on **every single lookup** (`550+` times/run). | Wastes heap allocations, syscalls (`socket`/`connect`/`close`), and adds socket setup jitter into DNS RTT. |
| S4 | **Unnecessary lock on disjoint writes** | [`internal/dns/resolver.go:42,63-65`](../internal/dns/resolver.go) | Uses `sync.Mutex` to assign `results[idx] = r` even though each goroutine owns a unique slice index `idx`. | Unnecessary lock contention on hot loop (and same pattern in `benchmark.go:86-88`). |
| S5 | **Per-task TUI redraw storm** | [`internal/tui/tui.go:126-140`](../internal/tui/tui.go) | Calls `m.Program.Send(progressUpdateMsg{...})` on every completed task, triggering full `View()` string rebuilds on each event. | Fine at 55 tasks; causes severe event-loop pressure & terminal flicker at 1,000+ samples or high-QPS runs. |
| S6 | **Zero query-time pre-packing / pooling** | [`internal/dns/resolver.go:30-32`](../internal/dns/resolver.go) | High-level `LookupHost` performs encoding, dual A/AAAA logic, parsing, and slice allocations inside the timed region. | Adds heap churn, GC pause risk, and inflates tail latency measurements. |
| S7 | **Slow npm install** | [`package.json:9`](../package.json) | `postinstall: "go build -o resolvebench ."` downloads Go modules and compiles from source on every install. | **10–60s** install (or total failure without Go) vs **<1s** prebuilt binary. |
| S8 | **Node shim cold-start tax** | [`cli.js`](../cli.js) | Spawning Node.js just to spawn a Go binary adds ~35–70ms on every CLI invocation. | Noticeable for scripted calls (`resolvebench run --json`, `watch`). |
| S9 | **Live-network unit tests** | [`internal/network/latency_test.go`](../internal/network/latency_test.go) | Default `go test ./...` connects to live internet (`8.8.8.8`, `198.51.100.1`). | Slow (`5–20s+`), flaky, fails offline in CI. |

---

## 2. Quantitative Speed Budget (Before vs. Target)

| Metric | Current (`v2.1.1`) | Target (`v3.0`) | Improvement |
|---|---|---|---|
| **Cold CLI start** (direct native binary, `--version`) | ~50–80 ms *(via Node shim)* | **< 10 ms** | **5×–8× faster** |
| **Cold CLI start** (`npx` / npm shim) | 10–60 s *(compile)* / ~70 ms | **< 60 ms** warm | Zero compile |
| **Standard benchmark** (all healthy, UDP/53) | ~5–15 s *(bursty, uncalibrated)* | **~6–10 s** *(more accurate!)* | Cleaner & faster |
| **Flash profile** (quick directional check) | N/A | **~2 s** | New instant tier |
| **Dead-provider worst case** | **~66 s** | **< 2.5 s** *(fast-fail)* | **~26× faster** |
| **Network reachability checks** (5 targets, worst case) | **~25 s** *(sequential)* | **< 1.5 s** *(parallel, ctx)* | **~16× faster** |
| **Heap allocations per DNS query** | High (`net.Resolver` + dual A/AAAA) | **~0–2 allocs** *(pooled UDP path)* | Near zero-GC |
| **TUI redraw rate during benchmark** | Unbounded (1 redraw / task) | **Capped at 30 FPS (33 ms tick)** | Zero UI jank |
| **Unit test suite (`go test -race ./...`)** | 5–20 s+ *(live network)* | **< 1.5 s** *(local mock DNS)* | **~10× faster** |
| **npm package download** (compressed binary) | Go modules + source compile | **~2.3–3.5 MB** *(1 platform)* | Instant `npx` |

---

## 3. Seven Speed Engineering Layers

### Layer 1 — Benchmark Wall-Clock Speed (Smart, Not Sloppy)

1. **Circuit Breaker / Dead-Endpoint Fast-Fail:**
   - Start with a tight initial probe timeout (`800ms`–`1s`, configurable via `--timeout`).
   - Track consecutive timeouts per endpoint: after **3 consecutive timeouts** (with 0 successes), mark endpoint `unreachable`, stop wasting 100+ follow-up queries on it, and move straight on.
   - Cuts dead-provider penalty from **66s → ~2.4s**.
2. **Adaptive Early-Stopping (Confidence-Interval Sampling):**
   - Instead of blindly sending `N=100` queries to every provider, run a minimum floor (e.g., `20` warm samples/endpoint) and compute the half-width of the median confidence interval (or relative MAD).
   - Once a crystal-clear endpoint stabilizes (e.g., `11.8ms ± 0.8ms`, zero failures) *and* is clearly separated from nearby competitors, stop early!
   - Spend the saved probe budget on **noisy/borderline providers** where extra samples actually change the ranking — cutting total runtime **40–60%** with *better* decision accuracy!
3. **Parallel, Context-Aware Network Probes:**
   - Replace sequential loop in `internal/network/latency.go` with bounded parallel `errgroup` + `net.Dialer.DialContext(ctx, ...)` and `1.5s` timeout.
   - Run independent diagnostic probes (DNSSEC `sigok`/`sigfail`, hijack check, IPv6 health) **concurrently** alongside final summary prep instead of blocking sequentially at the end.
4. **Tiered Speed Profiles:**
   - `flash` (**~2s**): 5 domains × 3 rounds, UDP only, fast-fail 700ms. Great for quick terminal checks.
   - `quick` (**~5s**): 8 domains × 3 rounds + hijack probe.
   - `standard` (**~12s**, default): 12 domains × 5 rounds + cold probes + DNSSEC + hijack.
   - `deep` (**~35–45s**): 20 domains × 10 rounds + cold + NXDOMAIN + DoT/DoH + optional CDN routing check.

### Layer 2 — Zero-Alloc Wire-Protocol Hot Path

1. **Single Connected UDP Socket + Query-ID Multiplexing per Endpoint:**
   - Instead of `socket()` → `connect()` → `write()` → `read()` → `close()` on every single query, open **one** persistent connected UDP socket per resolver endpoint (or small shard pool) and multiplex in-flight queries using the 16-bit DNS transaction ID.
   - Eliminates hundreds/thousands of syscalls, ephemeral port exhaustion, and NAT table thrashing!
2. **Pre-Packed Query Buffers & `sync.Pool`:**
   - Build and pack (`msg.Pack()`) DNS query wire packets **once before the benchmark loop begins** (only rotating the 2-byte TX ID per send).
   - Reuse response read buffers (`[4096]byte` / EDNS0 `1232`-byte sized slices) via `sync.Pool` and parse only header flags (`RCODE`, `TC`, `AD`, `ANCOUNT`) + answer RRs without allocating full strings/structs when unnecessary.
3. **Lock-Free Result Slots:**
   - Remove `sync.Mutex` from disjoint index writes (`results[idx] = r` in both `resolver.go` and `benchmark.go`). Use `atomic.Int64` only for live counters and snapshots.

### Layer 3 — Fast Encrypted DNS (DoT / DoH / DoQ)

Naive encrypted DNS benchmarks feel painfully slow because they pay full TCP + TLS + HTTP handshake cost on every lookup. Fix it properly:

1. **DoT (TCP/853):** Reuse persistent TLS connections with **TLS 1.3 session ticket caching** (`tls.NewLRUClientSessionCache`) and pipelined DNS messages per RFC 7766. Report `Cold TLS` handshake separately from `Warm Query`.
2. **DoH (TCP/443):** Reuse a single `http.Transport` per endpoint with `ForceAttemptHTTP2: true`, `MaxIdleConnsPerHost`, and DNS wire `application/dns-message` payloads (smaller & faster to parse than DoH JSON). Keep connections warm across all domains for that endpoint.
3. **Connection Pre-Warming:** Open TLS/H2 sessions during the discarded warm-up phase in parallel across endpoints so the main benchmark loop measures pure multiplexed resolution RTT.
4. **DoH3 / DoQ (Phase 4):** Optional QUIC 0-RTT/1-RTT comparison for modern resolvers (`AdGuard`, `Control D`, `NextDNS`, `Cloudflare`).

### Layer 4 — Measurement Timing Precision (Fast *and* True)

Speeding up execution must never corrupt latency accuracy:

- **Bracket only wire exchange:** Call `start := time.Now()` (Go's monotonic clock) immediately before `conn.Write(packedQuery)` and `elapsed := time.Since(start)` immediately after `conn.Read(respBuf)` validates the TX ID.
- **Keep timers cheap:** Use `conn.SetReadDeadline(...)` on the socket rather than spawning `context.WithTimeout` + `time.AfterFunc` goroutines for every individual query.
- **Avoid GC noise during bursts:** With buffer pooling + pre-allocated result slices, garbage creation during the hot loop drops near zero. Never call `debug.SetGCPercent(-1)` blindly globally, but validate via `-benchmem` and `GODEBUG=gctrace=1` that **0 GC cycles** trigger during a standard `flash`/`quick` burst.
- **Use interleaved scheduling** with small pacing (`5–20ms`) instead of dumping 50 packets simultaneously into Wi-Fi airtime — faster recovery from congestion and far more repeatable numbers.

### Layer 5 — TUI Render & Event-Loop Speed

1. **30 FPS Snapshot Polling (Throttled Redraws):**
   - Replace per-query `m.Program.Send(progressUpdateMsg{...})` with a `tea.Tick(33 * time.Millisecond)` during `RunningScreen` that reads lock-free atomic counters / copy-on-write progress snapshot.
   - Guarantees **≤ 30 redraws/sec** whether running 50 queries or 50,000!
2. **Pre-Computed Style & Layout Caching:**
   - Initialize all `lipgloss.Style` definitions once at startup (never construct styles per cell inside `View()`).
   - Cache static header/banner output per `(m.width, theme)` tuple and resize `strings.Builder` capacity (`b.Grow(...)`) to avoid repeated buffer reallocations every frame.
3. **Skip Redraw When Unchanged:**
   - Track a monotonic `snapshotVersion` counter; if nothing changed since the last tick, only animate the spinner frame or return cached content.

### Layer 6 — Binary Startup & Size Speed

- Build flags: `CGO_ENABLED=0 -trimpath -ldflags="-s -w -X resolvebench/cmd.Version=..."`.
- **Direct native installs** (`brew`, `scoop`, `winget`, AUR, `go install`) bypass `node` completely for **< 10 ms** cold start.
- **Zero eager `init()` work:** Load config, history DB, and full provider metadata lazily only when a command actually needs them (`--version` should touch almost nothing).
- **Skip UPX compression by default:** While UPX shrinks Go binaries further, it adds decompression overhead to cold startup and triggers frequent Windows Defender / AV false positives. Plain stripped `CGO_ENABLED=0` binaries (~2.5–3.5 MB gzipped on npm) are faster to start *and* far more trustworthy.

### Layer 7 — Test, Build & CI Speed

- Replace live-internet unit tests with an in-process loopback `miekg/dns` mock server (`127.0.0.1:0`) with configurable latency (`0ms`, `5ms`, timeout, `SERVFAIL`). Entire test suite completes in **< 1.5s** offline.
- Use `actions/setup-go` module & build caching + GoReleaser parallel cross-compilation across `linux/darwin/windows` (`amd64`/`arm64`).
- Keep root npm package (`resolvebench`) at **~4 KB** so `npm`/`npx` resolution metadata finishes in milliseconds.

---

## 4. Profiling & Regression Gates

Add repeatable performance checks so ResolveBench *stays* fast:

```bash
# Microbenchmark hot DNS packet pack/parse/score/stats paths
go test -bench=. -benchmem ./internal/dns/...

# CPU & heap profile during a full run against mock server
go test -bench=BenchmarkScheduler -cpuprofile=cpu.out -memprofile=mem.out ./internal/dns/...
go tool pprof -top cpu.out

# Cold-start CLI timing (native binary vs npm shim)
hyperfine './resolvebench --version' 'node cli.js --version'

# Confirm zero race conditions under rapid restart stress
go test -race -count=5 ./...
```

### CI Guardrails
- Fail PRs if `go test -race ./...` exceeds `5s` (catches accidental live-network tests!).
- Track binary size per release target (warn if compressed tarball exceeds `4.5 MB`).
- Track `allocs/op` on `BenchmarkHotQueryPath` to keep per-query allocations flat.

---

## 5. Implementation Order (Mapped to Master Roadmap)

| Phase | Speed Deliverable | Effort | Expected Gain |
|---|---|---|---|
| **Phase 0** | Parallel `ctx`-aware `network.RunLatencyTests`, lock-free disjoint slice writes, fast-fail dead-provider circuit breaker (`3` consecutive timeouts), mock-DNS unit tests | ~0.5 day | Dead-provider stall **66s → 2.4s**; net checks **25s → 1.5s**; tests **< 1.5s** |
| **Phase 1** | Connected UDP socket reuse + query-ID mux, pre-packed wire buffers + `sync.Pool`, DoT/DoH TLS/H2 pooling, `flash`/`quick`/`standard`/`deep` profiles | ~3–5 days | Near zero-GC hot path; accurate warm/cold encrypted timings |
| **Phase 2** | 30 FPS throttled TUI snapshot polling, cached headers/styles, `strings.Builder` pre-allocation, lazy startup init | ~1–2 days | Zero UI flicker/jank at any query rate |
| **Phase 3** | Stripped `CGO_ENABLED=0` prebuilt npm `optionalDependencies` + native Brew/Scoop/Winget/AUR channels | ~3–5 days | Install **10–60s → < 1s**; native start **< 10 ms** |
| **Phase 4** | Adaptive confidence-based early stopping, DoH3/DoQ 0-RTT benchmarks, CI `pprof`/`-benchmem` regression gate | ~3–4 days | **40–60% shorter** benchmark runs with equal/better accuracy |
