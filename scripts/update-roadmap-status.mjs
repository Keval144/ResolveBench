#!/usr/bin/env node
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import zlib from "node:zlib";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const ROOT = path.resolve(__dirname, "..");
const ROADMAP = path.join(ROOT, "docs", "ROADMAP.md");
const START = "<!-- AUTO-STATUS:START -->";
const END = "<!-- AUTO-STATUS:END -->";

function run(cmd, args, opts = {}) {
  return execFileSync(cmd, args, { cwd: ROOT, encoding: "utf8", ...opts }).trim();
}

function median(arr) {
  const s = [...arr].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)];
}

function timeCmd(cmd, args, runs = 5, env = undefined) {
  const samples = [];
  for (let i = 0; i < runs; i++) {
    const t0 = process.hrtime.bigint();
    execFileSync(cmd, args, { cwd: ROOT, stdio: "ignore", env });
    samples.push(Number(process.hrtime.bigint() - t0) / 1e6);
  }
  return median(samples);
}

const pkg = JSON.parse(fs.readFileSync(path.join(ROOT, "package.json"), "utf8"));
const commit = run("git", ["rev-parse", "--short", "HEAD"]);
const date = new Date().toISOString().slice(0, 10);

const tmpBin = path.join(os.tmpdir(), process.platform === "win32" ? "rb-status.exe" : "rb-status");
try {
  run("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", tmpBin, "."], {
    env: { ...process.env, CGO_ENABLED: "0" },
  });
  const rawBytes = fs.statSync(tmpBin).size;
  const gzBytes = zlib.gzipSync(fs.readFileSync(tmpBin)).length;
  const nativeMs = timeCmd(tmpBin, ["list-dns"]);
  const shimMs = timeCmd(process.execPath, [path.join(ROOT, "cli.js"), "list-dns"], 5, {
    ...process.env,
    RESOLVEBENCH_BINARY: tmpBin,
  });

  const listJSON = JSON.parse(run(tmpBin, ["list-dns", "--json"]));
  const defaultCount = listJSON.filter((p) => p.default).length;
  const provFile = fs.readFileSync(path.join(ROOT, "internal", "dns", "providers.go"), "utf8");
  const domMatch = provFile.match(/var BenchDomains = \[\]string\{([\s\S]*?)\}/);
  const domainCount = domMatch ? (domMatch[1].match(/"[^"]+"/g) || []).length : 0;

  const t0 = process.hrtime.bigint();
  run("go", ["test", "-race", "-count=1", "./..."]);
  const testSec = (Number(process.hrtime.bigint() - t0) / 1e9).toFixed(2);

  const block = [
    START,
    `> **Live Status Snapshot** *(auto-updated ${date} · \`v${pkg.version}\` · \`${commit}\`)*`,
    `> - **Catalog:** ${listJSON.length} providers (${defaultCount} default) · ${domainCount} clean benchmark domains`,
    `> - **Binary size (\`CGO_ENABLED=0 -trimpath -s -w\`):** \`${(rawBytes / 1e6).toFixed(2)} MB\` raw / \`${(gzBytes / 1e6).toFixed(2)} MB\` gz`,
    `> - **Cold start (\`list-dns\`):** \`${nativeMs.toFixed(1)} ms\` native · \`${shimMs.toFixed(1)} ms\` via \`node cli.js\``,
    `> - **Tests (\`go test -race ./...\`):** passing in \`${testSec}s\` (offline mock DNS)`,
    `> - **Scoring:** Bounded absolute \`[0–100]\` formula (dead server = \`0.0\`, profiles: balanced/speed/reliability)`,
    `> - **Protocols:** UDP/53 · TCP/53 · DoT/853 · DoH/443`,
    END,
  ].join("\n");

  const doc = fs.readFileSync(ROADMAP, "utf8");
  const startIdx = doc.indexOf(START);
  const endIdx = doc.indexOf(END);
  if (startIdx === -1 || endIdx === -1 || endIdx < startIdx) {
    throw new Error(`Missing ${START} / ${END} markers in docs/ROADMAP.md`);
  }
  const updated = doc.slice(0, startIdx) + block + doc.slice(endIdx + END.length);
  fs.writeFileSync(ROADMAP, updated);
  console.log(block);
} finally {
  if (fs.existsSync(tmpBin)) fs.unlinkSync(tmpBin);
}
