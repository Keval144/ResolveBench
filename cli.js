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
  const fallbackName = process.platform === "win32" ? "resolvebench.exe" : "resolvebench";

  if (target) {
    try {
      const pkgPath = require.resolve(`${target.pkg}/package.json`);
      const binPath = path.join(path.dirname(pkgPath), "bin", target.bin);
      if (fs.existsSync(binPath)) {
        return binPath;
      }
    } catch (_) {
      // Optional dependency not installed; fall back to local build.
    }
  }

  const localBin = path.join(__dirname, fallbackName);
  if (fs.existsSync(localBin)) {
    return localBin;
  }

  console.error(
    `resolvebench: no prebuilt binary found for "${key}".\n` +
      `If optional dependencies were skipped (e.g. --omit=optional), reinstall:\n` +
      `  npm install -g resolvebench\n` +
      `Or build from source (requires Go):\n` +
      `  go install github.com/Keval144/ResolveBench@latest\n` +
      `Releases: https://github.com/Keval144/ResolveBench/releases`
  );
  process.exit(1);
}

const bin = resolveBinary();
const child = spawn(bin, process.argv.slice(2), { stdio: "inherit" });

for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"]) {
  process.on(sig, () => {
    if (!child.killed) {
      try {
        child.kill(sig);
      } catch (_) {}
    }
  });
}

child.on("error", (err) => {
  console.error(`resolvebench: failed to launch "${bin}": ${err.message}`);
  process.exit(1);
});

child.on("exit", (code, signal) => {
  if (signal) {
    process.kill(process.pid, signal);
    return;
  }
  process.exit(code ?? 1);
});
