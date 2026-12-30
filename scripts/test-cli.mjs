#!/usr/bin/env node
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const CLI = path.join(ROOT, "cli.js");

function makeDummyBin(scriptBody) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "rb-cli-test-"));
  const file = path.join(dir, process.platform === "win32" ? "dummy.cmd" : "dummy.sh");
  fs.writeFileSync(file, scriptBody);
  if (process.platform !== "win32") fs.chmodSync(file, 0o755);
  return { dir, file };
}

test("cli.js forwards args and stdout via RESOLVEBENCH_BINARY", () => {
  const body =
    process.platform === "win32"
      ? "@echo off\r\necho args:%*\r\n"
      : "#!/usr/bin/env sh\necho \"args:$*\"\n";
  const { dir, file } = makeDummyBin(body);
  try {
    const res = spawnSync(process.execPath, [CLI, "version", "--flag"], {
      env: { ...process.env, RESOLVEBENCH_BINARY: file },
      encoding: "utf8",
    });
    assert.equal(res.status, 0);
    assert.match(res.stdout, /args:version --flag/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("cli.js propagates non-zero exit code", () => {
  const body = process.platform === "win32" ? "@echo off\r\nexit /b 42\r\n" : "#!/usr/bin/env sh\nexit 42\n";
  const { dir, file } = makeDummyBin(body);
  try {
    const res = spawnSync(process.execPath, [CLI], {
      env: { ...process.env, RESOLVEBENCH_BINARY: file },
      encoding: "utf8",
    });
    assert.equal(res.status, 42);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("cli.js reports missing binary cleanly with exit 1", () => {
  const tmpEmpty = fs.mkdtempSync(path.join(os.tmpdir(), "rb-cli-missing-"));
  const cliCopy = path.join(tmpEmpty, "cli.js");
  fs.copyFileSync(CLI, cliCopy);
  try {
    const env = { ...process.env };
    delete env.RESOLVEBENCH_BINARY;
    const res = spawnSync(process.execPath, [cliCopy], { env, encoding: "utf8" });
    assert.equal(res.status, 1);
    assert.match(res.stderr, /no prebuilt binary found/);
  } finally {
    fs.rmSync(tmpEmpty, { recursive: true, force: true });
  }
});

if (process.platform !== "win32") {
  test("cli.js forwards SIGTERM to child process", async () => {
    const { dir, file } = makeDummyBin("#!/usr/bin/env sh\ntrap 'kill $p 2>/dev/null; exit 143' TERM\nsleep 10 &\np=$!\nwait $p\n");
    try {
      const child = spawn(process.execPath, [CLI], {
        env: { ...process.env, RESOLVEBENCH_BINARY: file },
        stdio: "ignore",
      });
      await new Promise((r) => setTimeout(r, 120));
      child.kill("SIGTERM");
      const [code] = await new Promise((resolve) => child.once("exit", (...a) => resolve(a)));
      assert.ok(code === 143 || code === null, `expected SIGTERM exit, got code=${code}`);
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });
}
