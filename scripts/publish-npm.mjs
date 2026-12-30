#!/usr/bin/env node
/**
 * Stage and optionally publish prebuilt ResolveBench npm packages:
 *   - @keeval/resolvebench-<os>-<arch> (6 platform-binary packages)
 *   - resolvebench (tiny ~3.5 kB JS shim with matching optionalDependencies)
 *
 * Usage:
 *   node scripts/publish-npm.mjs --stage-only [--version 3.1.0] [--dist dist]
 *   node scripts/publish-npm.mjs --dry-run [--tag next]
 *   node scripts/publish-npm.mjs [--tag latest] [--provenance]
 */
import fs from "node:fs";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");

const args = process.argv.slice(2);
const stageOnly = args.includes("--stage-only");
const dryRun = args.includes("--dry-run");
const provenance = args.includes("--provenance");

function argVal(flag, fallback) {
  const idx = args.indexOf(flag);
  return idx !== -1 && args[idx + 1] ? args[idx + 1] : fallback;
}

const rootPkg = JSON.parse(fs.readFileSync(path.join(ROOT, "package.json"), "utf8"));
const version = argVal("--version", rootPkg.version).replace(/^v/, "");
const tag = argVal("--tag", version.includes("-") ? "next" : "latest");
const distDir = path.resolve(ROOT, argVal("--dist", "dist"));
const outDir = path.join(distDir, "npm");

const TARGETS = [
  { pkg: "@keeval/resolvebench-linux-x64", dir: "linux-x64", os: "linux", cpu: "x64", goPrefix: "resolvebench_linux_amd64", bin: "resolvebench" },
  { pkg: "@keeval/resolvebench-linux-arm64", dir: "linux-arm64", os: "linux", cpu: "arm64", goPrefix: "resolvebench_linux_arm64", bin: "resolvebench" },
  { pkg: "@keeval/resolvebench-darwin-x64", dir: "darwin-x64", os: "darwin", cpu: "x64", goPrefix: "resolvebench_darwin_amd64", bin: "resolvebench" },
  { pkg: "@keeval/resolvebench-darwin-arm64", dir: "darwin-arm64", os: "darwin", cpu: "arm64", goPrefix: "resolvebench_darwin_arm64", bin: "resolvebench" },
  { pkg: "@keeval/resolvebench-win32-x64", dir: "win32-x64", os: "win32", cpu: "x64", goPrefix: "resolvebench_windows_amd64", bin: "resolvebench.exe" },
  { pkg: "@keeval/resolvebench-win32-arm64", dir: "win32-arm64", os: "win32", cpu: "arm64", goPrefix: "resolvebench_windows_arm64", bin: "resolvebench.exe" },
];

function findBuiltBinary(target) {
  if (!fs.existsSync(distDir)) return null;
  for (const entry of fs.readdirSync(distDir)) {
    if (entry.startsWith(target.goPrefix)) {
      const candidate = path.join(distDir, entry, target.bin);
      if (fs.existsSync(candidate)) return candidate;
    }
  }
  return null;
}

fs.rmSync(outDir, { recursive: true, force: true });
fs.mkdirSync(outDir, { recursive: true });

const stagedPlatformDirs = [];
const optionalDependencies = {};

for (const t of TARGETS) {
  optionalDependencies[t.pkg] = version;
  const binSrc = findBuiltBinary(t);
  const pkgDir = path.join(outDir, t.dir);
  const binDir = path.join(pkgDir, "bin");
  fs.mkdirSync(binDir, { recursive: true });

  const meta = {
    name: t.pkg,
    version,
    description: `Prebuilt resolvebench binary for ${t.os} ${t.cpu}`,
    license: rootPkg.license || "MIT",
    os: [t.os],
    cpu: [t.cpu],
    files: [`bin/${t.bin}`],
    repository: rootPkg.repository,
  };
  fs.writeFileSync(path.join(pkgDir, "package.json"), JSON.stringify(meta, null, 2) + "\n");

  if (binSrc) {
    const dest = path.join(binDir, t.bin);
    fs.copyFileSync(binSrc, dest);
    if (t.os !== "win32") fs.chmodSync(dest, 0o755);
    stagedPlatformDirs.push({ pkg: t.pkg, dir: pkgDir, found: true });
  } else {
    stagedPlatformDirs.push({ pkg: t.pkg, dir: pkgDir, found: false });
  }
}

// Stage root wrapper package with exact matching optionalDependencies (no postinstall!).
const wrapperDir = path.join(outDir, "resolvebench");
fs.mkdirSync(wrapperDir, { recursive: true });
const wrapperPkg = {
  ...rootPkg,
  version,
  optionalDependencies,
  scripts: {}, // Ship zero install/dev scripts to npm users.
  files: ["cli.js", "README.md"],
};
fs.writeFileSync(path.join(wrapperDir, "package.json"), JSON.stringify(wrapperPkg, null, 2) + "\n");
fs.copyFileSync(path.join(ROOT, "cli.js"), path.join(wrapperDir, "cli.js"));
fs.chmodSync(path.join(wrapperDir, "cli.js"), 0o755);
if (fs.existsSync(path.join(ROOT, "README.md"))) {
  fs.copyFileSync(path.join(ROOT, "README.md"), path.join(wrapperDir, "README.md"));
}

const foundCount = stagedPlatformDirs.filter((d) => d.found).length;
console.log(`Staged ${foundCount}/${TARGETS.length} platform binaries + root wrapper at ${outDir} (v${version}, tag=${tag})`);
for (const d of stagedPlatformDirs) {
  console.log(`  ${d.found ? "✓" : "○"} ${d.pkg} -> ${d.dir}`);
}

if (stageOnly) {
  process.exit(0);
}

if (foundCount !== TARGETS.length && !dryRun) {
  console.error(`Refusing to publish: expected all ${TARGETS.length} built binaries in ${distDir}, found ${foundCount}.`);
  process.exit(1);
}

// Publish platform packages BEFORE the root wrapper so optionalDependencies resolve immediately.
const publishOrder = [...stagedPlatformDirs.map((d) => d.dir), wrapperDir];
for (const dir of publishOrder) {
  const npmArgs = ["publish", "--access", "public", "--tag", tag];
  if (provenance) npmArgs.push("--provenance");
  if (dryRun) npmArgs.push("--dry-run");
  console.log(`> npm ${npmArgs.join(" ")} (cwd=${dir})`);
  execFileSync("npm", npmArgs, { cwd: dir, stdio: "inherit" });
}
