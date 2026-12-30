# npm & Cross-Platform Distribution Plan

> **Goal:** Make installing and running ResolveBench instantaneous and reliable via `npx resolvebench` and `npm i -g resolvebench` on **Linux, macOS, and Windows (x64 & arm64)** — **without requiring Go**, without fragile `postinstall` build scripts, and with Homebrew/Winget/Scoop/AUR as native alternatives.

---

## 1. Diagnosis of Current npm Setup

Looking directly at [`package.json`](../package.json) and [`cli.js`](../cli.js):

```json
"bin": { "resolvebench": "cli.js" },
"scripts": {
  "postinstall": "go build -o resolvebench ."
}
```

```js
#!/usr/bin/env node
const { spawn } = require("child_process");
const { join } = require("path");

const bin = join(__dirname, "resolvebench");
spawn(bin, process.argv.slice(2), { stdio: "inherit" }).on("exit", process.exit);
```

### Why This Fails in Practice

| Failure Mode | Who Hits It | Cause |
|---|---|---|
| `go: command not found` | Most Node/JS users | `postinstall` compiles from Go source on the user's machine. |
| Broken on Windows | All Windows users | `cli.js` omits `.exe` (`resolvebench` vs `resolvebench.exe`). |
| Blocked by `--ignore-scripts` / pnpm v10 / corporate registries | Security-conscious & enterprise devs | Newer package managers block `postinstall` scripts by default (`pnpm`, Bun, hardened npm). |
| Wrong exit code on signal kill | Scripts & CI | `.on("exit", process.exit)` passes `(code, signal)`; when `code` is `null`, Node exits `0`! |
| Swallowed spawn errors / orphan process | All users | No `error` listener on `spawn()`, no `SIGINT`/`SIGTERM` forwarding to the Go child. |
| Huge/slow first `npx` | Everyone | Downloading Go module graph + compiling Bubble Tea takes 10–60s every install instead of <1s. |
| Missing metadata | npm registry & discovery | No `repository`, `homepage`, `bugs`, `engines`, or single source of truth for version. |

---

## 2. Recommended Architecture: Prebuilt Platform `optionalDependencies`

This is the exact pattern proven at scale by **`esbuild`**, **`turbo`**, **`biome`**, **`oxlint`**, and **`sentry-cli`**:

- **Zero `postinstall` script required!** Works even with `npm install --ignore-scripts` and pnpm v10 defaults.
- **Tiny download:** npm automatically installs *only* the matching `@keeval/resolvebench-<os>-<arch>` package using npm's built-in `os` and `cpu` fields.
- **Instant startup:** Binary is already extracted on disk with executable permissions — no runtime network download, works offline after install.
- **Full registry integrity:** Every platform binary receives npm checksums, SLSA/OIDC provenance, and mirrors cleanly through corporate Verdaccio/Artifactory proxies!

### Package Matrix

| npm Package | `os` | `cpu` | Binary Path | Est. Compressed Size |
|---|---|---|---|---|
| `resolvebench` | any | any | `bin/resolvebench.js` (JS shim) | ~4 KB |
| `@keeval/resolvebench-linux-x64` | `["linux"]` | `["x64"]` | `bin/resolvebench` | ~2.5–3.5 MB |
| `@keeval/resolvebench-linux-arm64` | `["linux"]` | `["arm64"]` | `bin/resolvebench` | ~2.3–3.2 MB |
| `@keeval/resolvebench-darwin-x64` | `["darwin"]` | `["x64"]` | `bin/resolvebench` | ~2.6–3.6 MB |
| `@keeval/resolvebench-darwin-arm64` | `["darwin"]` | `["arm64"]` | `bin/resolvebench` | ~2.5–3.4 MB |
| `@keeval/resolvebench-win32-x64` | `["win32"]` | `["x64"]` | `bin/resolvebench.exe` | ~2.6–3.6 MB |
| `@keeval/resolvebench-win32-arm64` | `["win32"]` | `["arm64"]` | `bin/resolvebench.exe` | ~2.4–3.3 MB |

*(Go binaries built with `CGO_ENABLED=0` and `-ldflags="-s -w"` are ~6–8 MB uncompressed, ~2.5–3.5 MB gzipped on npm — faster to download than most JS packages!)*

### Alternative Approaches Considered (and Why Not)

| Approach | Verdict | Reason |
|---|---|---|
| Keep `postinstall: go build` | **Reject** | Fails without Go toolchain, fails `--ignore-scripts`, slow. |
| `postinstall` HTTPS download from GitHub Releases | **Fallback only** | Still requires `postinstall` scripts (blocked by pnpm/corporate policy), breaks on private mirrors/proxies, needs manual checksum verification. |
| WebAssembly (`.wasm`) running in Node | **Reject** | WASI/Node WASM cannot open raw UDP/53 or TCP/853 sockets cleanly for real direct DNS benchmarking. |
| **Platform `optionalDependencies`** | **Recommended** | Zero scripts, works with `npx`, pnpm, Bun, yarn, offline mirrors, Windows, macOS, Linux, and supports npm provenance. |

---

## 3. Reference Root `package.json` & Launcher Shim

### Root `package.json` (No `postinstall`!)

```json
{
  "name": "resolvebench",
  "version": "3.0.0",
  "description": "Benchmark & compare DNS resolvers to find the fastest, most reliable DNS for your network",
  "license": "MIT",
  "repository": {
    "type": "git",
    "url": "git+https://github.com/Keval144/ResolveBench.git"
  },
  "homepage": "https://github.com/Keval144/ResolveBench#readme",
  "bugs": {
    "url": "https://github.com/Keval144/ResolveBench/issues"
  },
  "bin": {
    "resolvebench": "./cli.js"
  },
  "files": [
    "cli.js",
    "README.md",
    "LICENSE"
  ],
  "engines": {
    "node": ">=18"
  },
  "optionalDependencies": {
    "@keeval/resolvebench-linux-x64": "3.0.0",
    "@keeval/resolvebench-linux-arm64": "3.0.0",
    "@keeval/resolvebench-darwin-x64": "3.0.0",
    "@keeval/resolvebench-darwin-arm64": "3.0.0",
    "@keeval/resolvebench-win32-x64": "3.0.0",
    "@keeval/resolvebench-win32-arm64": "3.0.0"
  },
  "keywords": [
    "dns",
    "dns-benchmark",
    "doh",
    "dot",
    "latency",
    "network",
    "tui",
    "cli"
  ]
}
```

### Example Platform Package (`@keeval/resolvebench-linux-x64/package.json`)

```json
{
  "name": "@keeval/resolvebench-linux-x64",
  "version": "3.0.0",
  "description": "Prebuilt resolvebench binary for Linux x64",
  "license": "MIT",
  "os": ["linux"],
  "cpu": ["x64"],
  "files": ["bin/resolvebench"],
  "repository": {
    "type": "git",
    "url": "git+https://github.com/Keval144/ResolveBench.git"
  }
}
```

*(Note: verify the `@resolvebench` npm org scope is available before publishing; if taken, use `@keval144/resolvebench-<os>-<arch>` or unscoped `resolvebench-<os>-<arch>`.)*

### Hardened `cli.js` Launcher

```js
#!/usr/bin/env node
"use strict";

const { spawn } = require("child_process");
const path = require("path");
const fs = require("fs");

const PLATFORM_MAP = {
  "linux-x64": { pkg: "@keeval/resolvebench-linux-x64", bin: "resolvebench" },
  "linux-arm64": { pkg: "@keeval/resolvebench-linux-arm64", bin: "resolvebench" },
  "darwin-x64": { pkg: "@keeval/resolvebench-darwin-x64", bin: "resolvebench" },
  "darwin-arm64": { pkg: "@keeval/resolvebench-darwin-arm64", bin: "resolvebench" },
  "win32-x64": { pkg: "@keeval/resolvebench-win32-x64", bin: "resolvebench.exe" },
  "win32-arm64": { pkg: "@keeval/resolvebench-win32-arm64", bin: "resolvebench.exe" },
};

function resolveBinary() {
  if (process.env.RESOLVEBENCH_BINARY) {
    return process.env.RESOLVEBENCH_BINARY;
  }

  const key = `${process.platform}-${process.arch}`;
  const target = PLATFORM_MAP[key];

  if (!target) {
    console.error(
      `resolvebench: unsupported platform "${key}".\n` +
      `Supported platforms: ${Object.keys(PLATFORM_MAP).join(", ")}.\n` +
      `You can build from source with: go install github.com/Keval144/ResolveBench@latest`
    );
    process.exit(1);
  }

  try {
    const pkgPath = require.resolve(`${target.pkg}/package.json`);
    const binPath = path.join(path.dirname(pkgPath), "bin", target.bin);
    if (fs.existsSync(binPath)) return binPath;
  } catch (_) {
    // Fall through to helpful error below
  }

  // Fallback for local repo dev builds
  const localBin = path.join(__dirname, target.bin);
  if (fs.existsSync(localBin)) return localBin;

  console.error(
    `resolvebench: platform binary package "${target.pkg}" was not installed.\n` +
    `This usually happens if optional dependencies were skipped (e.g. --omit=optional).\n` +
    `Try reinstalling with: npm install -g resolvebench\n` +
    `Or download a release binary from: https://github.com/Keval144/ResolveBench/releases`
  );
  process.exit(1);
}

const bin = resolveBinary();
const child = spawn(bin, process.argv.slice(2), { stdio: "inherit" });

for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"]) {
  process.on(sig, () => {
    if (!child.killed) child.kill(sig);
  });
}

child.on("error", (err) => {
  console.error(`resolvebench: failed to execute "${bin}": ${err.message}`);
  process.exit(1);
});

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 1);
});
```

---

## 4. Automated Release Pipeline (GoReleaser v2 + GitHub Actions)

### Single Source of Truth for Versions
Trigger everything from a single Git tag (`git tag v3.0.0 && git push --tags`):

1. **Inject version into Go binary** via `-ldflags`:
   ```yaml
   ldflags:
     - -s -w
     - -X resolvebench/cmd.Version={{.Version}}
     - -X resolvebench/cmd.Commit={{.Commit}}
     - -X resolvebench/cmd.Date={{.Date}}
   ```
2. **Build all 6 OS/arch targets** with `CGO_ENABLED=0` for maximum portability (works on Alpine/musl Linux too — zero glibc version mismatch!).
3. **Publish GitHub Release** with archives (`.tar.gz` / `.zip`), `checksums.txt` (SHA-256), and release notes.
4. **Stage & Publish npm packages** (all 6 `@keeval/resolvebench-*` packages **first**, then wait/publish root `resolvebench` wrapper pointing at the exact same version!).
   - Use **npm Trusted Publishing (OIDC)** with `--provenance` so no long-lived `NPM_TOKEN` secret is needed.
   - Pre-release tags (e.g., `v3.1.0-beta.1`) automatically publish with `--tag next`.
5. **Update Homebrew Tap, Scoop Bucket, and Winget** automatically via GoReleaser integrations (`brews`, `scoops`, `winget`).

### Multi-Channel Install Experience (End State)

```bash
# Node / JS ecosystem (zero Go required, instant, works with --ignore-scripts)
npx resolvebench
npm i -g resolvebench
pnpm add -g resolvebench
bun add -g resolvebench

# Native OS package managers
brew install Keval144/tap/resolvebench        # macOS / Linux
scoop install resolvebench                     # Windows
winget install Keval144.ResolveBench           # Windows
yay -S resolvebench-bin                        # Arch Linux (AUR)

# Go ecosystem
go install github.com/Keval144/ResolveBench@latest
```

---

## 5. Pre-Release Smoke Test Matrix

Before publishing each release tag, CI should verify:

| Check | Platforms | Assertion |
|---|---|---|
| `npm pack --dry-run` on root & all 6 platform pkgs | ubuntu-latest | Only expected files included; `postinstall` absent; sizes within budget (<4 MB gz each). |
| Install from local tarballs with `--ignore-scripts` | Linux x64, macOS arm64, Windows x64 | `resolvebench --version` prints exact tag version and exits `0`. |
| `resolvebench list-dns --json` | Linux x64, macOS arm64, Windows x64 | Valid JSON, exits `0`. |
| Missing optional dep error test | ubuntu-latest | Clear actionable message, exits `1`. |
| Signal forwarding test (`SIGTERM`) | ubuntu-latest | Child terminates cleanly, non-zero signal exit propagated. |
| Binary static check | Linux x64/arm64 | `ldd` confirms static binary (runs on `alpine:latest` container!). |
| `npm audit` / provenance check | ubuntu-latest | Release tarball publishes cleanly with `--provenance`. |

---

## 6. Migration Checklist from Current `v2.1.1`

1. Reserve npm scope `@resolvebench` (or finalize fallback scope name).
2. Add `cmd/version.go` and `--version` flag to root Cobra command.
3. Add `.goreleaser.yaml` with `CGO_ENABLED=0`, 6 targets, `checksums.txt`, and `brews`/`scoops` templates.
4. Add `scripts/publish-npm.mjs` to populate `dist/npm/` packages from GoReleaser artifacts and publish platform packages before root wrapper.
5. Update `cli.js` and `package.json` (remove `postinstall`, remove `main.go`/`cmd/`/`internal/` from `files` so root tarball stays ~4 KB!).
6. Add `.github/workflows/release.yml` triggered on `v*.*.*` tags with `id-token: write` for OIDC provenance.
7. Run a `v3.0.0-alpha.1` dry-run publish with `--tag next` across Linux/macOS/Windows before cutting `v3.0.0`.
8. Document all install methods cleanly in `README.md`.
