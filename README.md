<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-horizontal-dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="assets/logo-horizontal-light.png" />
    <img alt="ResolveBench" src="assets/logo-horizontal-dark.png" width="760" />
  </picture>
</p>

<p align="center">
  <strong>Cross-platform DNS benchmark &amp; resolver lab — interactive TUI and scriptable headless CLI.</strong><br/>
  UDP/53 · TCP/53 · DoT/853 · DoH/443 · DNSSEC · Hijack Detection · p50/p95/p99 · Jitter
</p>

---

## Features

- **Real Wire-Level DNS Engine (`miekg/dns`):** Queries each resolver directly over **UDP/53, TCP/53, DoT/853, and DoH/443** with socket/connection reuse, pre-packed query buffers, EDNS0 (1232B), and exact monotonic RTT measurement.
- **Fair, Fast Scheduling:** Interleaved randomized rounds (eliminating NAT burst bias), warm-up pass, and a **3-timeout circuit breaker** (cuts dead-endpoint stalls from ~66s to <2.5s).
- **Accurate Metrics & Bounded Scoring:** Reports `p50`, `p90`, `p95`, `p99`, `IQR`/`MAD` jitter, `RCODE` breakdown, and a **bounded `[0–100]` absolute score** (dead servers score `0.0`, selectable profiles: `balanced`, `speed`, `reliability`).
- **Both Primary & Secondary Tested:** Recommendations verify both endpoints and use provider diversity by default (or same-provider pairing for filtering resolvers like AdGuard DNS).
- **Security & Integrity Probes:** DNSSEC validation (`sigok`/`sigfail`), NXDOMAIN hijack detection, and automatic **System DNS baseline** comparison.
- **Interactive 30 FPS TUI:** Responsive 80-col safe layout, light/dark `AdaptiveColor` palette, live provisional leaderboard, provider toggle, sortable columns, per-domain drill-down, and copyable safe OS apply commands.
- **Headless CLI Exports:** Plain table, `--json` (schema v1.0), `--csv`, and `--md` reports, plus `doctor` diagnostics and custom `--dns Name=IP` support.

## Installation

```bash
# Run via Go (fastest native startup)
go install github.com/Keval144/ResolveBench@latest

# Or build from source
git clone https://github.com/Keval144/ResolveBench.git
cd ResolveBench
make build
```

For the prebuilt `optionalDependencies` npm distribution plan (`npx resolvebench`, Homebrew, Scoop, Winget, AUR), see [docs/NPM-AND-DISTRIBUTION.md](docs/NPM-AND-DISTRIBUTION.md).

## Usage

```bash
# Interactive TUI (default)
resolvebench

# Headless CLI benchmark
resolvebench run
resolvebench run --profile flash                      # ~2s quick check
resolvebench run --protocol doh --json -o out.json    # DoH JSON export
resolvebench run --providers cloudflare,google,quad9 --dns "PiHole=192.168.1.50"
resolvebench run --md                                 # Markdown report

# Quick DNS diagnostics (OS DNS, DNSSEC, hijack, DoT/DoH)
resolvebench doctor

# List all built-in DNS providers (11 total, 5 default)
resolvebench list-dns
resolvebench list-dns --json

# Print version & build metadata
resolvebench version
```

### TUI Keybindings

| Screen | Keys |
|---|---|
| **Setup** | `↑/↓` or `j/k` move · `Space` toggle provider · `p` protocol · `f` profile · `w` weights · `Enter` start |
| **Running** | `q` / `Esc` cancel |
| **Results** | `↑/↓` select · `Enter` drill-down · `s` sort (`score`/`p50`/`p95`/`jitter`/`rate`) · `n` network · `a` apply guide · `c` setup · `r`/`Space` rerun |

## Built-In DNS Providers

Default suite: **Cloudflare**, **Google DNS**, **Quad9**, **AdGuard DNS**, **OpenDNS** (+ auto-detected **System DNS** baseline).  
Optional (`--all` or `--providers`): **Control D**, **CleanBrowsing**, **DNS.SB**, **Cloudflare Sec**, **Quad9 ECS**, **Mullvad DNS**.

## Documentation & Roadmaps

- [ROADMAP.md](docs/ROADMAP.md) — Master roadmap, audit, UI/UX, auto-update strategy, and live CI status snapshot
- [DNS-ACCURACY-AND-METHODOLOGY.md](docs/DNS-ACCURACY-AND-METHODOLOGY.md) — Wire-level methodology, ECS/CDN routing, scoring math, and honest limits
- [SPEED-ROADMAP.md](docs/SPEED-ROADMAP.md) — Performance bottlenecks, budgets, and optimization plan
- [NPM-AND-DISTRIBUTION.md](docs/NPM-AND-DISTRIBUTION.md) — Zero-postinstall npm `optionalDependencies` & GoReleaser distribution plan

## License

MIT
