# ResolveBench Deep Roadmap & Technical Plan

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/logo-horizontal-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="../assets/logo-horizontal-light.png" />
    <img alt="ResolveBench" src="../assets/logo-horizontal-dark.png" width="560" />
  </picture>
</p>

> **Purpose:** This document is a comprehensive, codebase-grounded engineering roadmap for transforming ResolveBench from a lightweight UDP/53 TUI benchmark into a **technically rigorous, cross-platform, frictionlessly installable DNS benchmark and resolver lab**.
>
> **Companion Deep-Dives:**
> - [DNS-ACCURACY-AND-METHODOLOGY.md](./DNS-ACCURACY-AND-METHODOLOGY.md) — How technically accurate ResolveBench can be when evaluating and recommending a DNS provider (protocols, caching, ECS/CDN routing, DNSSEC, scoring math, statistical validity, and honest limits).
> - [SPEED-ROADMAP.md](./SPEED-ROADMAP.md) — How to make ResolveBench blazingly fast across startup, install, benchmark wall-clock time (circuit breakers, early stopping, socket mux), wire-query allocs, TUI frame pacing, and CI/tests.
> - [NPM-AND-DISTRIBUTION.md](./NPM-AND-DISTRIBUTION.md) — How to make `npm i -g resolvebench` and `npx resolvebench` work instantaneously without Go installed, across Linux/macOS/Windows, plus Homebrew/Winget/Scoop/AUR.

---

## 1. Executive Summary

<!-- AUTO-STATUS:START -->
> **Live Status Snapshot** *(auto-updated 2026-12-30 · `v3.1.0` · `d2889c7`)*
> - **Catalog:** 11 providers (5 default) · 12 clean benchmark domains
> - **Binary size (`CGO_ENABLED=0 -trimpath -s -w`):** `8.30 MB` raw / `3.41 MB` gz
> - **Cold start (`list-dns`):** `3.5 ms` native · `26.0 ms` via `node cli.js`
> - **Tests (`go test -race ./...`):** passing in `20.22s` (offline mock DNS)
> - **Scoring:** Bounded absolute `[0–100]` formula (dead server = `0.0`, profiles: balanced/speed/reliability)
> - **Protocols:** UDP/53 · TCP/53 · DoT/853 · DoH/443
<!-- AUTO-STATUS:END -->

ResolveBench already has a clean, minimal Go + Bubble Tea foundation (`main.go`, `cmd/`, `internal/dns`, `internal/network`, `internal/tui`, `internal/models`). However, a line-by-line audit reveals **critical correctness bugs in scoring and latency aggregation**, **major technical limits in the DNS measurement layer**, **significant UX constraints in the TUI**, and **broken npm installation for users without Go (and on Windows)**.

### Priority Order

1. **Fix Correctness First (Phase 0):** The composite score formula currently has a Go operator precedence bug (`internal/dns/benchmark.go:126`) that effectively weights consistency at ~91.7% instead of 10%, failed domains pull average latency *down* toward zero, 0%-success providers receive 40/100 free points, and the TUI has a restart race condition.
2. **Replace `net.Resolver` with a Real DNS Engine (Phase 1):** Move to `github.com/miekg/dns` to measure true wire-level UDP/TCP/DoT/DoH/DoQ queries, separate warm/cold/negative cache performance, record RCODEs & DNSSEC flags, and test *both* primary and secondary IPs. Add headless CLI flags (`--json`, `--csv`, `--no-tui`, `--providers`, `--domains`).
3. **Elevate TUI/UX & Add Core Diagnostics (Phase 2):** Responsive layout (fixing the 108-col ASCII banner), adaptive light/dark colors, interactive setup screen (select providers/protocols/presets), live per-provider latency bars, sortable results, drill-down views, baseline comparison against the user's current OS DNS, and safe copyable OS setup instructions.
4. **Fix npm & Multi-Channel Distribution (Phase 3):** Replace `postinstall: "go build -o resolvebench ."` with GoReleaser-built platform binaries shipped via `optionalDependencies` (`@keeval/resolvebench-<os>-<arch>`), zero postinstall scripts, Windows `.exe` support, proper signal/exit forwarding, plus Homebrew/Scoop/Winget/AUR.
5. **Optimize Speed End-to-End (Cross-Phase — [SPEED-ROADMAP.md](./SPEED-ROADMAP.md)):** Cut dead-provider stalls from ~66s to <2.5s via circuit breakers, parallelize network probes (25s → <1.5s), reuse/multiplex sockets with `sync.Pool` pre-packed buffers, throttle TUI redraws to 30 FPS, add `flash`/`quick`/`standard`/`deep` profiles, and achieve <10ms native cold starts.
6. **Advanced Resolver Lab (Phase 4):** Optional CDN routing accuracy verification (connect to resolved A/AAAA IPs and measure TCP/TLS TTFB), DNSSEC validation tests, transparent port-53 hijack detection, filtering transparency, historical drift tracking, and watch/scheduled mode.

---

## 2. Current-State Codebase Audit

Every issue below was verified directly against the current repository:

### 2.1 Critical Bugs & Correctness Issues

| # | Severity | Location | Finding | Impact |
|---|---|---|---|---|
| B1 | **Critical** | [`internal/dns/benchmark.go:126`](../internal/dns/benchmark.go) | `math.Round(latencyScore+reliabilityScore+consistencyScore*100) / 100` lacks parentheses around the sum. | Evaluates as `latency + reliability + (consistency * 100)` divided by `100`. Effective weights become ~91.7% consistency / ~5.5% reliability / ~2.8% latency instead of 10/60/30. A perfect provider scores `~10.6`, never `100`, so `screens.go:129-135` (`>= 80` green, `>= 60` white) dims almost every row. |
| B2 | **Critical** | [`internal/dns/benchmark.go:67-84`](../internal/dns/benchmark.go) & [`internal/dns/resolver.go:93-98`](../internal/dns/resolver.go) | All-failed domains return `AvgLatency: 0`, which is summed and divided by `len(domains)`. | **Zero-value bias:** A provider that fails 5 of 11 domains gets its reported average latency artificially cut nearly in half! |
| B3 | **Critical** | [`internal/dns/benchmark.go:114-125`](../internal/dns/benchmark.go) | A provider with `0%` success rate has `AvgLatency=0`, `Min=0`, `Max=0`, yielding `latencyScore=30` and `consistencyScore=10`. | A completely **dead** DNS server receives **40/100** instead of `0`. |
| B4 | **High** | [`internal/dns/benchmark.go:79-81`](../internal/dns/benchmark.go) | Provider `MinLatency` and `MaxLatency` are the **mean** of per-domain mins/maxes, not the true min/max across lookups. | Underreports tail spikes and misleads consistency calculations. |
| B5 | **High** | [`internal/dns/benchmark.go:101-125`](../internal/dns/benchmark.go) | Relative normalization `(1 - avg/maxAvg) * 30` forces the slowest provider to `0` latency points regardless of absolute ms gap. | If 5 providers range from `12ms` to `15ms`, the `15ms` provider loses all 30 latency points despite being virtually tied. Scores are also non-comparable across runs. |
| B6 | **High** | [`internal/dns/resolver.go:22-38`](../internal/dns/resolver.go) | Uses `net.Resolver.LookupHost` with UDP/53 only, creating a new resolver + ephemeral socket per lookup. | Sends both A and AAAA on dual-stack hosts; cannot inspect RCODE, TTL, DNSSEC AD flag, truncation, or specific RR types; conflates socket setup overhead with DNS RTT. |
| B7 | **High** | [`internal/dns/benchmark.go:45`](../internal/dns/benchmark.go) | Only `p.PrimaryDNS` is benchmarked; `p.SecondaryDNS` is never queried. | `renderRecommendation()` (`internal/tui/screens.go:167`) recommends `secondary.SecondaryDNS` — an IP that was never tested. |
| B8 | **High** | [`internal/dns/benchmark.go:31-46`](../internal/dns/benchmark.go) | Launches all 5 providers simultaneously × 5 workers/provider = **25 concurrent DNS queries**. | Consumer Wi-Fi routers/NAT tables and ISP rate-limiters introduce queueing and cross-provider interference, skewing latency comparisons. |
| B9 | **High** | [`internal/dns/resolver.go:40-69`](../internal/dns/resolver.go) | `BatchResolve` returns zero-valued `LookupResult{OK: false}` entries on context cancellation; `ComputeStats` divides by `len(results)` without guarding `len == 0`. | Cancellation corrupts success rates; empty slice produces `NaN`. |
| B10 | **High** | [`internal/tui/tui.go:105-146`](../internal/tui/tui.go) | `go m.runAll()` reads `m.ctx` and `m.progressMax` without immutable snapshots or a run generation ID. | Rapid `Space` restarts can trigger data races and allow a cancelled run to overwrite fresh results with stale `benchDoneMsg`. |
| B11 | **Medium** | [`internal/network/latency.go:39-60`](../internal/network/latency.go) | `pingTarget` ignores `ctx` and runs sequentially with a 5s dial timeout per target. | Cancelling during network checks stalls up to 25 seconds. |
| B12 | **Medium** | [`internal/network/latency_test.go`](../internal/network/latency_test.go) | Unit tests make live TCP connections to `8.8.8.8`, `198.51.100.1`, and `dns.NetworkTargets`. | Tests are slow, flaky, and fail in offline or restricted CI environments. |
| B13 | **Medium** | [`internal/dns/providers.go:47-59`](../internal/dns/providers.go) vs [`README.md`](../README.md) & [`internal/tui/screens.go:41`](../internal/tui/screens.go) | `BenchDomains` has **11** domains (`claude.ai` was added), while UI and README still say `"10 domains"`. | Hardcoded strings drifted from source of truth. |
| B14 | **Medium** | [`internal/dns/benchmark_test.go:15-54`](../internal/dns/benchmark_test.go) | Tests assert only `Score != 0` and `fast > slow`. | Weak assertions allowed B1 (the 100× precedence bug) to pass silently. |

### 2.2 Packaging & Distribution Bugs

| # | Severity | Location | Finding |
|---|---|---|---|
| P1 | **Critical** | [`package.json:9`](../package.json) | `"postinstall": "go build -o resolvebench ."` fails for every npm user without Go 1.22+ installed, fails under `--ignore-scripts`, and breaks offline/corporate installs. |
| P2 | **Critical** | [`cli.js:5`](../cli.js) | `join(__dirname, "resolvebench")` omits `.exe` on Windows — completely broken on win32. |
| P3 | **High** | [`cli.js:6`](../cli.js) | Passes `process.exit` directly to `.on("exit", ...)` (`code` is `null` when terminated by signal → exits `0`), omits `error` listener, and doesn't forward `SIGINT`/`SIGTERM`. |
| P4 | **Medium** | [`package.json`](../package.json) | Missing `repository`, `homepage`, `bugs`, `engines`, `os`/`cpu` platform strategy, and version sync with CLI (`resolvebench --version`). |

### 2.3 UI / UX & Architecture Gaps

| Area | Current State | Gap |
|---|---|---|
| Banner width | `resolveBenchArt` in `screens.go:10-16` is ~108 columns wide | Wraps badly on standard 80-column terminals; `m.width`/`m.height` are tracked (`tui.go:50-51`) but never used. |
| Colors | Hardcoded 256-color codes (`69`, `63`, `86`, `42`, `203`, `245`) | Poor contrast on light terminal themes; no `AdaptiveColor`, no `NO_COLOR` policy handling. |
| Welcome screen | Static list, press Enter | Cannot toggle providers, choose protocol (UDP/TCP/DoT/DoH/DoQ), pick domain preset, or include current OS DNS. |
| Running screen | Single flat progress bar + text label | No spinner, no ETA, no live per-provider bars, no live rankings while running, no error counter. |
| Results screen | Static table (avg/min/max/success/score) | No percentiles (`p50`/`p95`/`p99`), no sorting, no provider drill-down, no visual bar chart, no export, no OS apply commands. |
| Network screen | TCP connect latency to 5 targets | Doesn't distinguish ICMP vs TCP/53 vs TLS/443/853, doesn't correlate with DNS answers or CDN PoPs. |
| CLI mode | Only TUI (`resolvebench`) and `list-dns` | Cannot run non-interactively in scripts, CI, or cron (`--json`, `--csv`, `--no-tui`, `--version`, `--quiet`). |

---

## 3. Pillar 1 — Technical DNS Correctness & Provider Selection

> Full technical specification: **[DNS-ACCURACY-AND-METHODOLOGY.md](./DNS-ACCURACY-AND-METHODOLOGY.md)**

Key insight: **Fast DNS lookup ≠ best DNS provider.** Resolving a heavily cached domain like `google.com` over UDP/53 mostly measures ping to the resolver's nearest anycast PoP. To be genuinely technically accurate when recommending a DNS provider, ResolveBench should separate and measure **five distinct dimensions**:

1. **Transport & Protocol Accuracy** — Migrate to `github.com/miekg/dns` to support UDP/53, TCP/53 (truncation fallback), DoT/853 (TLS session reuse vs cold handshake), DoH/443 (HTTP/2 & HTTP/3), and DoQ/853. Measure exact wire exchange RTT with persistent/reusable sockets where appropriate.
2. **Cache-Aware Resolution** — Test separately:
   - *Warm cache* (popular domains — reflects anycast PoP RTT)
   - *Cold cache* (unique random subdomains under a probe zone or low-TTL domains — reflects real recursive resolution performance)
   - *Negative cache* (`NXDOMAIN` response speed)
   - *Dual-stack & modern records* (`A`, `AAAA`, `HTTPS`/`SVCB`, `MX`, `TXT`)
3. **Congestion-Free Scheduling & Real Statistics** — Interleave providers in randomized rounds with bounded concurrency (not 25 simultaneous lookups blasting one home NAT). Add a short warm-up phase (discarded). Report **p50, p95, p99, MAD/jitter, timeout rate, and RCODE breakdown** — not mean-of-mins/maxes.
4. **Correctness, Security & Filtering Probes** —
   - **DNSSEC validation:** Confirm `AD` flag on signed valid domains (`sigok.verteiltesysteme.net`) and `SERVFAIL` on bogus signatures (`sigfail.verteiltesysteme.net`).
   - **Hijack / interception detection:** Detect ISPs or captive portals transparently intercepting UDP/53 traffic.
   - **Filtering transparency:** Detect ad/malware blocking behavior (`0.0.0.0`, `::`, `NXDOMAIN`, block page) separately so blocking providers aren't unfairly penalized as "failing."
5. **Real-World CDN Routing Impact (Opt-in)** — Because providers differ on **EDNS0 Client Subnet (ECS)** support (e.g., Cloudflare omits ECS for privacy; Google/OpenDNS/NextDNS can send ECS), the fastest DNS lookup can return a *slower* CDN edge IP. An opt-in post-resolution probe measures TCP/TLS handshake latency to the actual returned IPs for top CDN domains to reveal whether DNS choice helps or hurts real page loads.

### Honest Technical Boundary

ResolveBench can **prove** local latency, jitter, packet loss/reliability, protocol reachability (UDP/TCP/DoT/DoH/DoQ), DNSSEC enforcement, port-53 hijacking, filtering behavior, and sample CDN endpoint RTT *from this client network right now*. It **cannot** empirically verify a provider's privacy/logging policy, legal jurisdiction, corporate governance, global BGP resilience, or future uptime SLA — those should be displayed strictly as clearly sourced metadata badges, never folded into a fake "accuracy" score.

---

## 4. Pillar 2 — UI / UX Overhaul

### 4.1 Visual Design System & Terminal Ergonomics

- **Responsive Header:** Replace the fixed 108-column `resolveBenchArt` with three responsive tiers using `m.width`:
  - `>= 96 cols`: Compact crisp block-art header (~62 cols wide) + version/mode badge.
  - `60–95 cols`: Clean single-line bordered header (`⚡ ResolveBench vX.Y.Z · UDP/53 · System vs 7 Providers`).
  - `< 60 cols`: Minimal text header with zero wrapping.
- **Adaptive TrueColor Theme (`internal/tui/styles.go`):**
  - Replace raw ANSI 256 codes with `lipgloss.AdaptiveColor{Light: ..., Dark: ...}` derived from the ResolveBench brand palette (Indigo `#6366F1`, Cyan `#22D3EE`, Emerald `#10B981`, Amber `#F59E0B`, Rose `#F43F5E`, Slate neutrals).
  - Respect `NO_COLOR` and `--plain` / `--no-color`.
  - Keep consistent glyph fallbacks (`--ascii`) for legacy terminals without Unicode box-drawing / Nerd Font support.
- **Consistent Keybinding Help Bar:** Adopt `bubbles/help` (compact single-line footer on narrow screens, expanded `?` full keybinding overlay).

### 4.2 Screen-by-Screen UX Redesign

```text
[1. Setup / Welcome] ──Enter──▶ [2. Live Benchmark] ──done──▶ [3. Results Leaderboard]
   │  • Toggle providers (Space)   • Live per-provider bars       • Sort cols (s/←/→)
   │  • Protocol (UDP/DoT/DoH)     • Current round / ETA          • Inline latency bar
   │  • Preset (Quick/Deep/Cold)   • Rolling sparkline/jitter     • Enter: Provider drill-down
   │  • Auto-detected System DNS   • Live error/hijack badges     • c: Compare vs System DNS
   │  • Flagged CLI quick-tip      • Graceful Esc cancel          • e: Export JSON/CSV/MD
   │                                                              • a: Apply DNS guide
   └─────────────────────────── (? Help · q Quit) ────────────────┴──▶ [4. Diagnostics / Lab]
                                                                       • DNSSEC / Hijack / ECS
                                                                       • CDN Routing Check
                                                                       • TCP/TLS Reachability
```

1. **Setup / Welcome Screen (`welcomeView`):**
   - Auto-detect current OS resolver(s) (e.g., `192.168.1.1 (System / DHCP)`) and pin it as the baseline comparison row.
   - Interactive checklist to enable/disable providers (default: popular 6 + System DNS).
   - Quick selectors:
     - **Profile:** `Quick (~5s)` | `Standard (~15s)` | `Deep Lab (~45s)` | `Cold Cache`
     - **Protocol:** `UDP/53` | `TCP/53` | `DoT (853)` | `DoH (443)` | `DoQ (853)` | `Compare All`
     - **Domain Pack:** `Balanced` | `Dev` | `Streaming/CDN` | `Regional` | `Custom file`
   - Persist last-used preferences in `~/.config/resolvebench/config.toml`.

2. **Live Benchmark Screen (`runningView`):**
   - Replace static block bar with `bubbles/progress` (smooth gradient bar) + `bubbles/spinner`.
   - Show **live provisional leaderboard** updating after each interleaved round so the user watches providers race in real time — turning a waiting screen into an engaging diagnostic view.
   - Display phase indicator (`Warm-up` → `Warm Cache` → `Cold Cache` → `DNSSEC & Hijack` → `CDN Routing`), elapsed time, estimated time remaining, and live error count.
   - Show immediate inline banner if **transparent port-53 hijacking** is detected (`⚠ ISP/router may be intercepting UDP/53 — try DoH/DoT`).

3. **Results Leaderboard Screen (`resultsView`):**
   - Compact ranked table with **inline horizontal bar visualization** (matching the brand logo aesthetic):
     `# | Provider | Protocol | p50 | p95 | Jitter | OK% | DNSSEC | Score`
   - Delta badge vs System DNS (`-14.2 ms faster` in emerald, `+6.1 ms slower` in amber).
   - Interactive sort keys (`1-6` or `s` to cycle: Score, p50, p95, Jitter, Success%).
   - Clear **Recommendation Card** showing:
     - **Tested Primary IP** + **Tested Secondary IP** (with option for *Provider Diversity* so primary & secondary aren't both knocked out by one provider outage — e.g., Cloudflare Primary + Quad9 Secondary).
     - Clear rationale (*"Fastest p50 (11.8ms), 100% reliability, DNSSEC enforced, low jitter (2.1ms)"*).
     - One-key (`a`) drawer displaying copyable OS-specific DNS configuration commands (Linux `resolvectl`/`nmcli`, macOS `networksetup`, Windows PowerShell `Set-DnsClientServerAddress`, router hint). **Never silently mutate OS DNS.**

4. **Provider Drill-Down View (new):**
   - Per-domain table: `Domain | Record | p50 | p95 | RCODE | TTL | Answer IPs | Status`.
   - Mini Unicode latency histogram (`▁▂▃▅▇▅▂▁`) per provider.
   - Side-by-side protocol comparison (e.g., Cloudflare UDP `11ms` vs DoT `18ms` vs DoH `22ms` warm).
   - Filtering / DNSSEC / ECS probe details & raw error breakdown (timeouts vs `SERVFAIL` vs `REFUSED` vs `NXDOMAIN`).

5. **Diagnostics / Network Lab Screen (replaces raw `networkView`):**
   - DNSSEC verification (`sigok` / `sigfail`).
   - Hijack / transparent proxy probe result.
   - Optional CDN routing verification (resolved IP → TCP/TLS handshake ms for top CDN hosts).
   - Historical comparison sparkline against previous saved runs on this network (e.g., `Home Wi-Fi` vs `Office`).

---

## 5. Pillar 3 — Feature Roadmap & Provider Expansion

### 5.1 Expanded DNS Provider Catalog

Organize providers by **category/profile** (with primary & secondary **IPv4 + IPv6**, **DoT hostname**, **DoH URL**, **DoQ endpoint**, **ECS policy**, **filtering mode**, and **DNSSEC status**):

| Provider | IPv4 Primary / Secondary | IPv6 Support | DoH / DoT / DoQ | Category | ECS / Notes |
|---|---|---|---|---|---|
| **System / Current OS** | Auto-detected | Auto | N/A (OS) | Baseline | Always show "should I even switch?" |
| **Cloudflare** | `1.1.1.1` / `1.0.0.1` | Yes | DoH, DoT | Speed & Privacy | No ECS; also variants: Malware (`1.1.1.2`), Family (`1.1.1.3`) |
| **Google DNS** | `8.8.8.8` / `8.8.4.4` | Yes | DoH, DoT | Global Reliability | Sends ECS (good for CDN routing) |
| **Quad9** | `9.9.9.9` / `149.112.112.112` | Yes | DoH, DoT | Security (No ECS) | Optional variant: Secured+ECS (`9.9.9.11`), Unsecured (`9.9.9.10`) |
| **AdGuard DNS** | `94.140.14.14` / `94.140.15.15` | Yes | DoH, DoT, DoQ | Ad Blocking | Optional Unfiltered (`94.140.14.140`) & Family (`94.140.14.15`) |
| **OpenDNS (Cisco)** | `208.67.222.222` / `208.67.220.220` | Yes | DoH | Content Filtering | Supports ECS; FamilyShield variant |
| **Control D (Free)** | `76.76.2.0` / `76.76.10.0` | Yes | DoH, DoT, DoQ | Privacy / Filtering | Unfiltered, Malware, Ads, Family presets |
| **NextDNS** | Custom profile ID / `45.90.28.0` | Yes | DoH, DoT, DoQ | Custom Filtering | Let users pass `--nextdns <id>` |
| **Mullvad DNS** | `194.242.2.2` (Base/DoH/DoT) | Yes | DoH, DoT | Privacy | Multiple filter tiers |
| **CleanBrowsing** | `185.228.168.9` / `185.228.169.9` | Yes | DoH, DoT | Security / Family | Adult/Family/Security presets |
| **DNS.SB** | `185.222.222.222` / `45.11.45.11` | Yes | DoH, DoT | Privacy / Anycast | Strong EU/Asia PoPs |
| **DNS4EU** *(verify IPs at impl)* | Verify current public IPs | Yes | DoH, DoT | Regional (EU) | Check official public endpoints before bundling |
| **Custom Providers** | User TOML/CLI `--dns name=ip` | Yes | DoH/DoT/DoQ | BYO | Essential for Pi-hole, AdGuard Home, Unbound, corporate DNS |

> **Important:** Verify every newly added provider's official IPv4, IPv6, DoH URL, DoT hostname, and ECS policy at implementation time — never hardcode stale addresses. Tag non-default variants (`--all` or toggleable in Setup) so default benchmarks stay fast.

### 5.2 High-Value Features

1. **First-Class Headless CLI Mode (scriptable & CI-friendly):**
   ```bash
   resolvebench                           # Interactive TUI (default)
   resolvebench run --no-tui              # Print clean table to stdout
   resolvebench run --json -o out.json    # Structured export for automation/scripts
   resolvebench run --csv -o out.csv      # Spreadsheet analysis
   resolvebench run --md                  # GitHub-ready Markdown report
   resolvebench run --protocol doh,dot    # Test encrypted transports
   resolvebench run --providers cf,google,quad9,system
   resolvebench run --dns "PiHole=192.168.1.50"
   resolvebench run --domains ./sites.txt # Custom domain list
   resolvebench run --profile deep        # Full cold/warm/DNSSEC/CDN suite
   resolvebench compare baseline.json     # Diff against prior run
   resolvebench watch --interval 5m       # Track DNS latency drift over time
   resolvebench list-dns --json           # Machine-readable provider catalog
   resolvebench doctor                    # Quick health check: hijack, IPv6, DoT/DoH reachability
   resolvebench --version                 # Build version, commit, Go version
   ```
2. **History & Drift Tracking (`~/.local/share/resolvebench/history.sqlite` or JSONL):**
   - Store timestamp, network fingerprint (hash of gateway/SSID-free subnet + OS DNS, privacy-safe), provider stats, protocol.
   - Compare morning vs peak evening ISP congestion!
3. **Config File (`~/.config/resolvebench/config.toml`):**
   - Save favorite custom DNS servers (e.g., Pi-hole/Unbound), custom domain lists, default protocol, scoring profile (`balanced`, `speed`, `reliability`, `privacy`).
4. **Actionable, Safe OS Apply Guides:**
   - Generate copyable commands for Linux (`resolvectl`, `nmcli`, `/etc/resolv.conf` warning), macOS (`networksetup`), Windows (`Set-DnsClientServerAddress` / DoH `Add-DnsClientDohServerAddress`), and Android/iOS Private DNS hostnames (for DoT/DoH!).
5. **Dual-Stack (IPv4 vs IPv6) Health Check:**
   - Detect broken IPv6 DNS connectivity cleanly instead of silently failing or timing out.
6. **Shareable Benchmark Card / Report:**
   - Export clean Markdown summary with ASCII bar charts suitable for GitHub issues, ISP support tickets, or Reddit/forums.

---

## 6. Pillar 4 — npm & Cross-Platform Distribution

> Full engineering guide: **[NPM-AND-DISTRIBUTION.md](./NPM-AND-DISTRIBUTION.md)**

Current npm install runs `go build -o resolvebench .` during `postinstall`, which breaks immediately on Windows (no `.exe`), breaks for anyone without Go 1.22+, and breaks when `--ignore-scripts` is enabled.

### Target Architecture

1. **GoReleaser v2** builds static, stripped (`-s -w`, `CGO_ENABLED=0`) binaries for:
   - `linux/amd64`, `linux/arm64`
   - `darwin/amd64`, `darwin/arm64`
   - `windows/amd64`, `windows/arm64`
2. **Platform `optionalDependencies` pattern** (zero `postinstall` script — same gold-standard pattern as `esbuild`, `turbo`, `biome`, `oxlint`):
   - `resolvebench` (tiny ~5 KB JS shim package)
   - `@keeval/resolvebench-linux-x64`, `@keeval/resolvebench-linux-arm64`, `@keeval/resolvebench-darwin-x64`, `@keeval/resolvebench-darwin-arm64`, `@keeval/resolvebench-win32-x64`, `@keeval/resolvebench-win32-arm64`
   - `npx resolvebench` downloads **only** the single ~2–4 MB binary for the user's OS/CPU and launches immediately in <100ms!
3. **Hardened `cli.js` launcher** handling `.exe`, `SIGINT`/`SIGTERM` forwarding, spawn `error` events, proper non-zero exit codes, optional `RESOLVEBENCH_BINARY` override, and clear fallback errors.
4. **Additional Zero-Friction Channels:**
   - Homebrew (`brew install Keval144/tap/resolvebench`)
   - Scoop (`scoop install resolvebench`) & Winget
   - Arch AUR (`resolvebench-bin`)
   - `go install github.com/Keval144/ResolveBench@latest`
   - GitHub Releases with SHA-256 checksums + SLSA/npm provenance (OIDC Trusted Publishing).

---

## 7. Pillar 5 — Architecture, Concurrency & Testing Quality

### Proposed Package Structure

```text
resolvebench/
├── main.go
├── cmd/
│   ├── root.go              # Default TUI or delegate to run
│   ├── run.go               # Headless/scriptable benchmark CLI flags
│   ├── list_dns.go          # Table & --json provider catalog
│   ├── doctor.go            # Hijack, DNSSEC, IPv6, DoT/DoH reachability probe
│   ├── compare.go           # Diff two JSON benchmark exports
│   ├── watch.go             # Periodic latency drift tracker
│   └── version.go           # Build info injected via ldflags
├── internal/
│   ├── config/              # TOML config & domain presets
│   ├── models/              # Clean schema structs + JSON tags (schema_version)
│   ├── dns/
│   │   ├── providers.go     # Expanded provider catalog (IPv4/IPv6/DoH/DoT/DoQ/ECS)
│   │   ├── sysdns.go        # OS current DNS auto-detection (Linux/macOS/Windows)
│   │   ├── client.go        # miekg/dns transports: UDP, TCP, DoT, DoH, DoQ
│   │   ├── probes.go        # Warm/cold/NXDOMAIN/DNSSEC/hijack/filtering probes
│   │   ├── scheduler.go     # Interleaved, jitter-aware, context-safe runner
│   │   ├── stats.go         # Percentiles (p50/p95/p99), MAD, RCODE histogram
│   │   ├── scoring.go       # Bounded absolute scoring (fixed precedence + profiles)
│   │   └── mock_test.go     # Local loopback UDP/TCP DNS test server
│   ├── routing/             # Opt-in CDN endpoint TCP/TLS TTFB verifier
│   ├── export/              # JSON, CSV, Markdown, OS apply-guide formatters
│   ├── history/             # Local run history storage & diffing
│   └── tui/
│       ├── model.go         # State machine with run generation IDs (race-free)
│       ├── keys.go          # Centralized keybindings + help definitions
│       ├── styles.go        # AdaptiveColor palette, NO_COLOR & --ascii support
│       ├── components/      # Reusable bar chart, sparkline, histogram, table
│       └── views/           # setup, running, results, drilldown, diagnostics
├── npm/
│   └── resolvebench/        # Thin JS shim package + platform package generator
├── assets/                  # Official cybersigilism & Bayer-dither SVG/PNG logos
├── docs/                    # ROADMAP.md, DNS-ACCURACY-AND-METHODOLOGY.md, SPEED-ROADMAP.md, NPM-AND-DISTRIBUTION.md
└── .github/workflows/       # ci.yml (test -race, vet, golangci-lint) + release.yml (GoReleaser)
```

### Testing & CI Quality Gates

- **Eliminate live internet tests from default `go test`** — spin up a deterministic in-process UDP/TCP mock DNS server (`miekg/dns.Server` on `127.0.0.1:0`) with programmable latency, timeouts, `SERVFAIL`, `NXDOMAIN`, `TC=1`, and `AD` flag! Move real-network smoke tests behind `//go:build integration`.
- **Golden scoring tests:** Assert exact floating-point score values for perfect, dead (`0%` → `0.0`), tied, slow-but-reliable, and fast-but-flaky providers so B1/B2/B3 can never regress.
- **Race detector + cancel stress tests:** Run `go test -race ./...` asserting zero races on rapid restart/cancel.
- **Cross-platform CI matrix:** Build & test on `ubuntu-latest`, `macos-latest`, `windows-latest`; run `golangci-lint` and `go vet`.
- **CLI shim tests:** Node unit test verifying binary resolution, `.exe` naming, exit code forwarding, and missing-binary error messaging.

---

## 8. Phased Implementation Plan

```mermaid
flowchart LR
    P0["Phase 0\nCorrectness Fixes\n(~1-2 days)"] --> P1["Phase 1\nWire-Protocol Engine\n& Headless CLI\n(~1-2 weeks)"]
    P1 --> P2["Phase 2\nTUI/UX Overhaul\n& Drill-Down\n(~1-2 weeks)"]
    P1 --> P3["Phase 3\nnpm OptionalDeps\n& GoReleaser\n(~3-5 days)"]
    P2 --> P4["Phase 4\nCDN Routing, History\n& Resolver Lab\n(~2-3 weeks)"]
    P3 --> P4
```

### Phase 0 — Critical Correctness & Baseline Safety *(1–2 days)*
- Fix B1 (`consistencyScore*100` precedence bug in `internal/dns/benchmark.go:126`).
- Fix B2 & B3 (zero-value latency bias on failed domains; dead provider must score `0`).
- Fix B4 (true min/max across all successful samples).
- Fix B9 (`ComputeStats` empty-slice guard; don't emit fake failed results on `ctx` cancel).
- Fix B10 (immutable run snapshot + generation counter in `internal/tui/tui.go`).
- Fix B11 (`ctx`-aware dialing in `internal/network/latency.go`).
- Fix B13 (derive domain count dynamically in UI & update README).
- Replace weak tests & gate live-network tests behind `integration` tag (B12, B14).
- **Acceptance:** `go test -race ./...` passes offline in `<2s`; dead provider scores `0.0`; perfect provider scores `100.0`; rapid Space restart triggers zero races.

### Phase 1 — Real DNS Engine & Headless CLI *(1–2 weeks)*
- Introduce `github.com/miekg/dns` and implement UDP/53, TCP/53, DoT/853, DoH/443 (DoQ as follow-up).
- Add OS system DNS auto-detection (`internal/dns/sysdns.go`).
- Implement interleaved, randomized, warm-up-aware scheduler (eliminating 25-worker NAT congestion).
- Add percentile stats (`p50/p90/p95/p99`), MAD/jitter, RCODE histogram, error breakdown.
- Implement bounded absolute scoring formula + profiles (`balanced`, `speed`, `reliability`, `privacy`).
- Test *both* Primary & Secondary IPs; expand provider catalog with verified IPv4/IPv6/DoH/DoT metadata.
- Add `run` (`--no-tui`, `--json`, `--csv`, `--md`, `--protocol`, `--providers`, `--dns`, `--domains`, `--profile`), `doctor`, and `--version`.
- **Acceptance:** `resolvebench run --json --protocol udp,doh,dot` yields deterministic schema-versioned output with RCODEs, p50/p95/p99, DNSSEC status, and both primary/secondary metrics.

### Phase 2 — TUI / UX Overhaul *(1–2 weeks)*
- Responsive header tiers (80-col safe!), `AdaptiveColor` light/dark theme, `NO_COLOR`, `--ascii`.
- Interactive Setup screen (provider toggle, protocol selector, profile & domain pack picker, System DNS baseline).
- Live Running screen (gradient progress bar, spinner, ETA, live provisional leaderboard, hijack alert banner).
- Interactive Results screen (inline bars, delta vs System DNS, sortable columns, diversity-aware recommendation card, copyable OS apply guides).
- Provider Drill-Down view (per-domain breakdown, histogram, protocol comparison, error codes).
- Full `?` help overlay and saved `~/.config/resolvebench/config.toml`.
- **Acceptance:** Usable cleanly on `80×24`, `120×36`, dark & light themes, and monochrome terminals.

### Phase 3 — Frictionless npm & Multi-Channel Distribution *(3–5 days)*
- Add GoReleaser v2 config + `.github/workflows/release.yml` with cross-compiled static binaries and checksums.
- Ship `resolvebench` thin JS shim + `@keeval/resolvebench-<os>-<arch>` `optionalDependencies` packages (zero `postinstall` script!).
- Fix Windows `.exe`, signal forwarding, exit code propagation, and spawn error handling in `cli.js`.
- Enable npm OIDC Trusted Publishing + provenance.
- Publish Homebrew tap, Scoop manifest, Winget submission, and Arch AUR `PKGBUILD`.
- **Acceptance:** `npx resolvebench --version` works cleanly in <1s on fresh Linux/macOS/Windows environments *without* Go installed and with `--ignore-scripts`.

### Phase 4 — Advanced Resolver Lab *(2–3 weeks)*
- Opt-in CDN routing accuracy verifier (measure TCP/TLS connect to resolved A/AAAA IPs to quantify ECS impact).
- Dedicated DNSSEC, transparent hijack, QNAME minimization, and filtering transparency suite.
- Local history storage (`compare` & `watch --interval` drift monitoring).
- Shareable Markdown/ASCII benchmark cards & GitHub README badge integration.
- **Acceptance:** Users can verify not just *"which DNS replies fastest?"* but *"does this DNS break DNSSEC, get hijacked by my ISP, or route my CDN traffic to a slower edge?"*

---

## 9. Risk Register & Trade-offs

| Risk | Mitigation |
|---|---|
| Consumer router/ISP rate-limiting drops UDP probes | Cap concurrency per network, interleave providers, add small jitter, auto-detect and warn on anomalous burst loss. |
| ISP transparent port-53 proxy makes every UDP/53 provider look identical | Run explicit hijack probe (CHAOS/TXT / known mismatch probe) and prominently advise testing DoH/DoT. |
| Filtering providers (AdGuard/Quad9/OpenDNS) flagged as "failing" on blocked domains | Keep benchmark domain list clean of ad/malware domains; test blocking only in dedicated opt-in filtering probe. |
| Cold-cache wildcard queries hit provider rate limits | Keep cold-cache probe small (e.g., 5–10 unique labels/provider), with configurable profile and backoff. |
| Unverified provider IP/DoH URLs rot over time | Centralize catalog with a periodic CI integration check verifying reachability and documenting official source URLs. |
| npm scoped package setup complexity (`@keeval/resolvebench-*`) | Automate publishing all platform packages + root wrapper in one GoReleaser/GitHub Actions release job; test with `npm pack --dry-run`. |
| Windows SmartScreen / macOS Gatekeeper warnings | Document expected OSS binary behavior; consider macOS ad-hoc/Developer ID signing when feasible; publish via Homebrew/Winget/Scoop which mitigate friction. |

---

## 10. Auto-Update Strategy (Roadmap Docs & CLI Binary)

To keep both **this roadmap** and **installed user binaries** automatically up to date whenever ResolveBench ships a change:

### 10.1 Auto-Updating the Roadmap on Every Code / Release Update

Add a lightweight GitHub Actions workflow (`.github/workflows/auto-update-roadmap.yml`) triggered on pushes to `main` and published releases (`release: [published]`). It updates the `AUTO-STATUS` block in Section 1 without overwriting any handwritten prose:

**What the workflow refreshes automatically:**
- **Current Version & Release Date** (from latest Git tag / `package.json`)
- **Provider & Benchmark Domain Counts** (parsed directly from `internal/dns/providers.go` — permanently prevents the `10 vs 11 domains` drift!)
- **Measured Binary Size** (default vs `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`, raw + gzipped)
- **Measured Cold-Start Latency** (`native` binary vs `node cli.js`)
- **Test Suite Duration & Race Status** (`go test -race ./...` with `go vet`)
- **npm Tarball Size** (`npm pack --dry-run`)
- **Completed Release Checklist Sync** (reads tagged releases / milestone labels or commit prefixes to append a compact Recent Releases table)

**Workflow sketch (`.github/workflows/auto-update-roadmap.yml`):**
```yaml
name: Auto-Update Roadmap Status
on:
  push:
    branches: [main]
    paths: ["cmd/**", "internal/**", "package.json", "cli.js"]
  release:
    types: [published]

permissions:
  contents: write

jobs:
  refresh-status:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - name: Measure & update AUTO-STATUS block
        run: node scripts/update-roadmap-status.mjs
      - name: Commit updated roadmap if changed
        run: |
          if ! git diff --quiet docs/ROADMAP.md; then
            git config user.name "github-actions[bot]"
            git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
            git add docs/ROADMAP.md
            git commit -m "docs(roadmap): auto-update live metrics & status [skip ci]"
            git push
          fi
```

### 10.2 Auto-Updating the ResolveBench CLI Itself

Never silently overwrite binaries during a benchmark run. Instead:
1. **Non-blocking background version check** (cached in `~/.cache/resolvebench/update-check.json`, TTL **24 hours**):
   - Fetches latest release tag from GitHub Releases API (timeout `1.5s`, fails silently offline).
   - **Automatically disabled** when `--json`, `--csv`, `--quiet`, `CI=true`, or `RESOLVEBENCH_NO_UPDATE_CHECK=1`.
2. **Install-method-aware upgrade notice** (subtle single line in TUI footer / stderr):
   - Installed via npm → `Update available (vX.Y.Z → vA.B.C): run npm i -g resolvebench`
   - Installed via Homebrew → `brew upgrade resolvebench`
   - Installed via Scoop / Winget → `scoop update resolvebench` / `winget upgrade Keval144.ResolveBench`
   - Standalone GitHub Release binary → `resolvebench update` (downloads matching archive, verifies **SHA-256 checksum** from `checksums.txt`, atomically swaps binary).

---

## 11. Quick-Win Summary (If Starting Tomorrow)

If you want maximum impact per hour first:
1. **Fix the scoring formula bug + dead/failed domain bias** (1 hour, instant truthfulness upgrade).
2. **Add `--version`, dynamic domain count, and responsive 80-col header** (2 hours, instant polish).
3. **Wire GoReleaser + `optionalDependencies` npm packages** (1 day, unlocks zero-friction `npx resolvebench` for everyone including Windows!).
4. **Update `README.md`** to embed the new ResolveBench logo from [`assets/logo-horizontal-dark.png`](../assets/logo-horizontal-dark.png) / [`assets/logo-horizontal-light.png`](../assets/logo-horizontal-light.png) and set [`assets/social-preview.png`](../assets/social-preview.png) as the GitHub repository social preview image.
