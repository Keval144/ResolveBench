# DNS Accuracy & Measurement Methodology

> **Core Question:** *How technically accurate can ResolveBench be when recommending a DNS provider for a user's network?*
>
> **Short Answer:** Very accurate for **local resolver latency, reliability, protocol support, DNSSEC validation, hijacking detection, filtering behavior, and sample CDN routing** — *provided* we fix the measurement flaws in the current UDP/53 + `net.Resolver` implementation. However, **no client-side benchmark can measure privacy guarantees, legal jurisdiction, or long-term global SLA.** This document draws the exact engineering line and specifies how to build a rock-solid engine.

---

## 1. Why the Current Measurement Can Be Misleading

Today, [`internal/dns/resolver.go`](../internal/dns/resolver.go) and [`internal/dns/benchmark.go`](../internal/dns/benchmark.go) have **seven fundamental methodological limitations**:

1. **Operator precedence & zero-value scoring bugs:**
   - `benchmark.go:126` computes `math.Round(latencyScore+reliabilityScore+consistencyScore*100) / 100` (missing outer parentheses), flipping the intended 60/30/10 weights into **~5.5% / ~2.8% / ~91.7%**.
   - Failed domains return `AvgLatency: 0` and are averaged in (`benchmark.go:67-84`), cutting latency in half for failing resolvers.
   - A `0%`-success dead server earns full latency (30) + consistency (10) = **40/100**.
2. **Cache conflation:** Querying the same 11 popular domains 10 times each mostly measures **warm anycast cache RTT** (effectively ICMP ping to the nearest resolver PoP), not real recursive resolution latency for uncached sites.
3. **Opaque `net.Resolver.LookupHost`:**
   - Sends dual `A` + `AAAA` queries unpredictably depending on OS/host config.
   - Hides `RCODE` (`NOERROR`, `NXDOMAIN`, `SERVFAIL`, `REFUSED`), TTL, `TC=1` (truncation), `AD` (DNSSEC authenticated data), answer IPs, and exact query packet timing.
   - Allocates a new `net.Resolver` and dials a fresh UDP socket on every lookup.
4. **Cross-provider self-interference:** Launching all 5 providers × 5 workers = **25 concurrent lookups** blasts home Wi-Fi routers and ISP NAT tables simultaneously, causing queueing jitter and burst packet drops unrelated to provider quality.
5. **Untested secondary IP:** Only `p.PrimaryDNS` is queried (`benchmark.go:45`), yet `renderRecommendation()` recommends `secondary.SecondaryDNS`.
6. **Relative-to-max scoring distortion:** `(1 - avg/maxAvg) * 30` assigns `0` latency points to the slowest provider even when all providers are within 2ms of each other.
7. **The CDN routing blind spot:** DNS lookup speed ≠ actual browsing/download speed. A resolver that answers in 5ms without EDNS0 Client Subnet (ECS) can return a CDN IP on another continent, costing 150ms on every HTTPS handshake!

---

## 2. The Five Layers of Technical Accuracy

To make ResolveBench technically defensible against tools like GRC DNS Benchmark, Namebench, or `dnspyre`, split measurement into explicit, labeled layers:

### Layer 1 — Wire-Level DNS Exchange (`github.com/miekg/dns`)

Replace `net.Resolver` with direct wire-protocol clients so every single query records:

```go
type QuerySample struct {
    ProviderID   string
    Endpoint     string        // Exact IP/URL tested (Primary vs Secondary distinguished!)
    Protocol     Protocol      // udp, tcp, dot, doh, doq
    Domain       string
    QType        uint16        // A, AAAA, HTTPS, MX, TXT, DNSKEY
    CacheMode    CacheMode     // warm, cold, negative
    RTT          time.Duration // Exact wire exchange (excluding setup when pooled)
    ConnectTime  time.Duration // Cold TCP/TLS/QUIC handshake time (for encrypted transports)
    Rcode        int           // NOERROR, NXDOMAIN, SERVFAIL, REFUSED, etc.
    Truncated    bool          // TC=1 flag
    ADFlag       bool          // DNSSEC Authenticated Data flag
    AnswerCount  int
    AnswerIPs    []netip.Addr
    MinTTL       uint32
    ErrClass     ErrorClass    // none, timeout, conn_refused, tls_err, http_err, net_unreachable
    Timestamp    time.Time
}
```

#### Transport Nuances (Critical for Fair Comparisons!)

| Protocol | Port / Standard | What Must Be Measured Separately |
|---|---|---|
| **UDP/53** | RFC 1035 | Query RTT (with EDNS0 UDP buffer size 1232 bytes per DNS Flag Day 2020 to avoid IP fragmentation!). Detect `TC=1` fallback to TCP. |
| **TCP/53** | RFC 7766 | Cold handshake+query vs pipelined/reused connection RTT. |
| **DoT** | TCP/853 (RFC 7858) | Cold TLS handshake (1–2 RTT extra on first query) vs warm persistent TLS session RTT. Validate TLS certificate hostname strictly (never `InsecureSkipVerify`). |
| **DoH** | TCP/443 (RFC 8484) | Wire-format `application/dns-message` over HTTP/2 (prefer GET/POST parity). Report cold TLS+H2 setup separately from warm persistent stream RTT. Optionally test HTTP/3 (DoH3). |
| **DoQ** | UDP/853 (RFC 9250) | QUIC 0-RTT/1-RTT handshake vs warm stream RTT (if included in Phase 4). |

> **Why separating cold handshake vs warm query matters:** A naive DoH benchmark that opens a brand-new HTTPS connection for every lookup makes DoH look **3×–5× slower** than UDP/53 even though real OS stubs (`systemd-resolved`, macOS `mDNSResponder`, browsers, Windows DoH) keep persistent connections open! Showing both **Warm RTT** and **Cold Connect** is the honest engineering choice.

---

### Layer 2 — Cache Tiers & Domain Selection

Run clearly separated suites (user selects profile: `Quick`, `Standard`, `Deep`):

1. **Warm Cache Suite (Anycast PoP RTT)**
   - Popular, globally cached domains across diverse TLDs and CDNs: `.com`, `.org`, `.net`, `.io`, `.dev`, `.ai` (e.g., `github.com`, `google.com`, `cloudflare.com`, `wikipedia.org`, `microsoft.com`, `amazon.com`, `apple.com`, `fastly.com`).
   - Run 1–2 **discarded warm-up** queries per endpoint first to avoid penalizing the very first query for ARP/NAT/socket warm-up.
2. **Cold Cache Suite (True Recursive Performance)**
   - Query **unique random labels** per provider per round (e.g., `<random-uuid>.<probe-domain>`) against a domain that uses wildcard or non-cached authoritative responses (or measure `NXDOMAIN` cold recursion).
   - **Caveat:** If using a third-party domain, respect TTL/rate limits and avoid hammering authoritative servers. Best long-term design: a tiny dedicated, zero-log ResolveBench probe zone (or clearly disclosed synthetic NXDOMAIN probes across varied high-capacity authoritative zones, capped at ~5–10 cold queries per endpoint).
   - Never mix cold-cache latencies into warm-cache averages — display them in separate columns!
3. **Negative Cache Suite (`NXDOMAIN`)**
   - Query a known nonexistent name (`nonexistent-<rand>.example` — `.invalid` per RFC 6761 is reserved and returns immediately locally on some resolvers, so avoid `.invalid` for measuring real upstream negative resolution!). Measure both first `NXDOMAIN` (recursive) and repeat `NXDOMAIN` (negative cache TTL handling).
4. **Record-Type Suite (Deep Profile)**
   - `A` (IPv4), `AAAA` (IPv6), `HTTPS`/`SVCB` (modern browser happy-eyeballs / ECH / H3 discovery!), `MX`, and `TXT` (larger payload, tests EDNS0 / truncation behavior).

> **Keep benchmark domains clean of ads/trackers.** If `youtube.com` or analytics subdomains are blocked by AdGuard DNS/NextDNS/Control D, they must NOT pollute general latency/reliability benchmarks. Use a clean domain set for speed/reliability, and test filtering only in a dedicated opt-in probe.

---

### Layer 3 — Experimental Design & Statistical Rigor

1. **Interleaved Randomized Scheduling (No Burst Bias!)**
   - Instead of blasting 5 providers × 5 workers simultaneously, run **rounds**:
     - Round 1: shuffle `[CF, Google, Quad9, AdGuard, OpenDNS, System]` → query `domain[i]` with small concurrency (`1–2` global or `1` per provider sequentially) and tiny jitter (`10–25ms` spacing).
     - Repeat across rounds.
   - Why? If your Wi-Fi or ISP experiences a 400ms bufferbloat spike during second 3, **every provider sees roughly the same network condition** instead of punishing whichever provider happened to run during the spike!
2. **Sample Size & Confidence**
   - `Quick` profile: 8 domains × 3 warm rounds = 24 warm samples/endpoint (~5–8s total). Good for directional check; mark uncertainty honestly (`±X ms`).
   - `Standard` profile: 12 domains × 5 warm rounds + 5 cold probes + DNSSEC/hijack = 60+ warm samples/endpoint (~15–25s). Enough for stable `p50` and reasonable `p95`.
   - `Deep` profile: 20 domains × 10 warm rounds + 10 cold + record types + CDN routing (~60s). Statistically strong `p95`/`p99`.
   - Warn explicitly if `sample_count < 30` when displaying `p99`.
3. **Proper Metrics (Replace Mean-of-Means!)**
   - **p50 (Median):** Robust typical lookup time — unaffected by a single GC pause or Wi-Fi retry.
   - **p95 & p99:** Tail latency — what makes browsing *feel* occasionally sluggish or hung.
   - **Jitter (MAD or IQR):** `IQR = p75 - p25` or `MAD = median(|x_i - median|)` — far more outlier-resistant than `max - min`.
   - **True Min / Max:** Actual smallest/largest successful RTT across **all** samples (never average of per-domain mins/maxes!).
   - **Success Rate:** Successful non-error DNS responses (`NOERROR` / expected `NXDOMAIN` for negative probe) divided by **attempted** queries (excluding cancelled queries!).
   - **Timeout Rate:** Separate from `SERVFAIL`/`REFUSED` — a timeout (1.5–3s) is a much worse user experience than a fast `SERVFAIL`.
   - **Trimmed / Failed-Latency Handling:** Never put `0ms` in the latency array for failed queries! Either compute latency stats strictly over successful queries *and* penalize failures heavily in reliability, OR report both `p50 (ok)` and `PAR (Penalized Average Response)` where timeouts contribute the timeout cap (clearly labeled).

---

### Layer 4 — Security, Integrity & Filtering Correctness Probes

| Probe | How It Works Technically | Result Interpretation |
|---|---|---|
| **DNSSEC Validation** | 1. Query known DNSSEC-valid domain with `DO=1` (e.g., `sigok.verteiltesysteme.net` or `internetsociety.org`). Expect `NOERROR` + `AD=1` (note: check both direct resolver & recursive chain).<br>2. Query known **DNSSEC-bogus** domain (e.g., `sigfail.verteiltesysteme.net` or `dnssec-failed.org`). Expect `SERVFAIL` (not `NOERROR`!). | `Validating` (strict pass), `Pass-through / Unvalidated` (`NOERROR` on bogus = **fail**!), `Inconclusive` (if upstream probe unreachable). |
| **Transparent Port-53 Hijack** | Compare responses for provider-identity probes (`whoami.akamai.net`, `o-o.myaddr.l.google.com TXT`, `id.server CHAOS TXT`, `version.bind CHAOS TXT` where supported) AND check whether queries sent to unreachable/test IPs or distinct providers return identical non-public fingerprints / spoofed `NXDOMAIN` hijack pages. | `No hijack detected`, `Likely intercepted (ISP/Router/VPN)` → strongly advise DoH/DoT! |
| **ISP NXDOMAIN Hijacking** | Query random guaranteed-nonexistent domain under a valid delegated zone. Expect `RCODE=NXDOMAIN`, `AnswerCount=0`. | If `NOERROR` with an IP address (search portal / ad landing page), flag `NXDOMAIN Hijacking`. |
| **Filtering Behavior** *(opt-in)* | Query well-known benign test canary domains (e.g., EICAR/test-category domains published specifically for DNS filter checks, never real malware!). | Classifies provider as `Unfiltered`, `Malware/Phishing Filter`, `Ad/Tracker Blocking`, or `Family Filter`. Informational badge — **never penalizes latency/reliability score**. |
| **IPv6 Dual-Stack Health** | Query `AAAA` over IPv4 endpoint, and (when host has global IPv6 route) query IPv6 resolver endpoint directly. | Identifies whether IPv6 resolver is faster, slower, or unreachable. |
| **EDNS0 / Fragmentation** | Query a record >1232 bytes with `DO=1`; check `TC=1` + clean TCP retry. | Flags broken MTU/path-firewall environments. |

---

### Layer 5 — EDNS0 Client Subnet (ECS) & Real-World CDN Routing Accuracy

**This is the single biggest technical blind spot in almost every DNS benchmark tool.**

Consider two providers on a user's ISP in Mumbai, São Paulo, or Johannesburg:
- **Provider A (no ECS, e.g., privacy-first default):** Answers DNS in **6 ms**, returns a CDN IP located in Singapore (**85 ms** HTTPS TTFB).
- **Provider B (sends truncated ECS):** Answers DNS in **18 ms**, returns a local CDN IP in the user's city (**9 ms** HTTPS TTFB).

A naive DNS-only benchmark tells the user **Provider A is 3× faster** — when in reality **Provider B loads websites 70 ms faster** on every new TCP/TLS connection!

#### How ResolveBench Can Measure This Honestly (Opt-in `--cdn-check`)

1. Pick 5–8 major CDN-backed domains representing real web traffic (Cloudflare, Akamai, Fastly, AWS CloudFront, Google Edge, Microsoft Azure Front Door).
2. For each DNS provider, collect the resolved `A` (and optionally `AAAA`) IPs.
3. Deduplicate unique IPs across providers so we measure each edge IP fairly (2–3 interleaved TCP/TLS handshake attempts to port `443` with SNI set to the domain, **no body download**).
4. Compute **Total First-Byte Connection Cost** = `DNS p50 + Median TCP/TLS Connect to Returned IP`.
5. Report clearly:
   - `DNS RTT` (resolver speed alone)
   - `CDN Edge TCP/TLS` (routing quality of the returned IPs)
   - `Combined Connect` (end-to-end reality)
   - Whether different providers actually returned **different IP clusters** (if all returned the same CDN IP, ECS had no effect for that domain!).

> **Important caveats to disclose in UI:** Anycast CDNs (like Cloudflare itself) route by BGP rather than ECS, so ECS only matters for unicast/geo-DNS CDNs (Akamai, CloudFront, some video/game CDNs). Also, ISP caching/peering can shift over time.

---

## 3. Fixing the Scoring Formula (Bounded, Absolute, Comparable)

### Requirements for a Good Score
1. **Dead provider (`0%` success) MUST score `0.0`.**
2. **Absolute scale (0–100):** Scores should be comparable **across runs** (e.g., testing morning vs evening) — not stretched to `0` for whichever provider happens to be slowest in this run.
3. **Configurable profiles:** Different users care about different trade-offs.
4. **No double-counting or magic precedence bugs.**

### Recommended Formula

Let:
- $R \in [0, 1]$ = success rate (`ok_queries / attempted_queries`, excluding cancelled queries).
- $L_{50}$ = median warm latency in milliseconds (over successful queries only).
- $L_{95}$ = 95th percentile warm latency in milliseconds.
- $J$ = jitter (`IQR = p75 - p25`, in ms).

Define smooth, bounded sub-scores in $[0, 1]$ using an absolute latency curve (exponential decay / half-life curve so **2ms vs 5ms** scores close, **15ms vs 150ms** drops meaningfully, and nothing ever clamps awkwardly to zero just because another provider was 1ms faster):

$$S_{\text{lat}} = \frac{1}{1 + \left(\frac{0.7 \cdot L_{50} + 0.3 \cdot L_{95}}{L_{\text{ref}}}\right)^{p}}$$

With reference scale $L_{\text{ref}} = 60\,\text{ms}$, $p = 1.6$:

| Blended Latency ($0.7 L_{50} + 0.3 L_{95}$) | $S_{\text{lat}}$ (0–1) |
|---|---|
| 5 ms | 0.98 |
| 12 ms | 0.93 |
| 20 ms | 0.85 |
| 35 ms | 0.71 |
| 60 ms | 0.50 |
| 120 ms | 0.25 |
| 250 ms | 0.09 |

Define jitter consistency score in $[0, 1]$:

$$S_{\text{jit}} = \frac{1}{1 + \left(\frac{J}{J_{\text{ref}}}\right)^{1.4}}, \quad J_{\text{ref}} = 25\,\text{ms}$$

Combine with **multiplicative reliability gating** (so a dead or 50%-dropping server can *never* score well just because its rare successful packets were fast!):

$$\text{Score} = \text{round}_{0.1}\!\left( 100 \cdot R^{k} \cdot \left( w_{\text{rel}} \cdot R + w_{\text{lat}} \cdot S_{\text{lat}} + w_{\text{jit}} \cdot S_{\text{jit}} \right) \right)$$

Where $R^k$ ($k = 2.0$ default) penalizes packet loss strongly, and weights sum to `1.0`:

| Profile | $w_{\text{rel}}$ | $w_{\text{lat}}$ | $w_{\text{jit}}$ | Use Case |
|---|---|---|---|---|
| **Balanced** (default) | 0.45 | 0.40 | 0.15 | Everyday desktop/home use |
| **Speed** | 0.25 | 0.60 | 0.15 | Gaming / low-latency focus |
| **Reliability** | 0.70 | 0.15 | 0.15 | Servers, CI, shaky networks |

#### Sanity Check on Example Providers (Balanced Profile)

| Provider | $R$ | $L_{50}$ | $L_{95}$ | $J$ | Score (0–100) |
|---|---|---|---|---|---|
| Fast & solid (12ms / 18ms, 100%) | 1.00 | 12 | 18 | 4 | **95.3** |
| Slightly slower (18ms / 26ms, 100%) | 1.00 | 18 | 26 | 6 | **92.0** |
| Fast but flaky (10ms / 20ms, 80%) | 0.80 | 10 | 20 | 5 | **56.3** |
| Slow but solid (95ms / 140ms, 100%) | 1.00 | 95 | 140 | 22 | **63.6** |
| Dead server (0%) | 0.00 | — | — | — | **0.0** |

*Compare that to today's code where a 100%-reliable 12ms provider scores ~`8.8` and a completely dead server scores `40.0`!*

---

## 4. Primary + Secondary Recommendation Algorithm

Today, ResolveBench takes `results[0].PrimaryDNS` and `results[1].SecondaryDNS` — where #2's **secondary IP was never even tested**.

Better recommendation modes (selectable in UI & CLI):

1. **Test BOTH Primary and Secondary IPs** of every provider explicitly.
2. **Diversity Mode (recommended default for resilience):**
   - Primary = highest-scoring tested endpoint (`Provider A Primary`).
   - Secondary = highest-scoring tested endpoint from a **different operator/ASN** (`Provider B Primary`), so a single provider outage or BGP incident cannot knock out all DNS!
3. **Single-Provider Mode (for consistent filtering/ad-blocking policies):**
   - Primary = `Provider A Primary`, Secondary = `Provider A Secondary` (both verified working).
   - *Important:* Mixing e.g. AdGuard (ad-blocking) with Cloudflare (unfiltered) breaks ad blocking whenever clients query secondary! Recommend single-provider mode automatically if the user picks a filtering provider.
4. **System Baseline Gate:**
   - If the user's current OS DNS is within `< 3 ms` and `>= 99%` reliable with working DNSSEC, explicitly say: *"Your current DNS is already optimal for latency — switch only if you want privacy, encryption (DoH/DoT), or filtering."*

---

## 5. Honest Engineering Boundary: What ResolveBench Can vs. Cannot Prove

| Claim | Can ResolveBench Prove It Locally? | How to Represent It |
|---|---|---|
| Query latency (`p50`/`p95`/`p99`) & jitter on *your* network right now | **Yes (high confidence)** | Measured metric + sample count |
| Reliability / timeout rate / RCODE errors right now | **Yes (high confidence)** | Measured metric |
| Both Primary & Secondary IP reachability | **Yes** | Measured per endpoint |
| Encrypted transport support & overhead (DoT/DoH/DoQ) | **Yes** | Measured warm vs cold connect |
| DNSSEC signature enforcement | **Yes** | Live `sigok`/`sigfail` test |
| Transparent UDP/53 hijacking / NXDOMAIN hijacking | **Yes (strong signal)** | Dedicated hijack probe |
| Ad/malware blocking behavior | **Yes (for tested categories)** | Opt-in canary probe |
| CDN edge routing quality (ECS impact) | **Partially (sample-based)** | Opt-in TCP/TLS connect to returned IPs |
| Performance across all times of day | **Only via `watch` / history** | Multi-run trend over time |
| No-logging / privacy promises | **No** | Sourced provider metadata badge + docs link |
| Legal jurisdiction / independent audits | **No** | Metadata tag only |
| Future BGP resilience & 99.999% uptime SLA | **No** | Never claim in score |
| Exact page-load speedup across every website | **No** | Disclose clearly as DNS + optional sample CDN connect |

This clarity makes ResolveBench **more trustworthy than marketing-driven speed tests** — engineers immediately respect a tool that measures rigorously and tells you plainly where the evidence ends.
