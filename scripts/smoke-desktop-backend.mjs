import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

const backendPath = process.argv[2];
if (!backendPath) {
  console.error("usage: node scripts/smoke-desktop-backend.mjs <backend.exe>");
  process.exit(2);
}

const dataDir = mkdtempSync(path.join(tmpdir(), "ctr-desktop-smoke-"));
const backend = spawn(path.resolve(backendPath), ["--desktop-backend", "--data-dir", dataDir], {
  env: { ...process.env, CTR_UI_SMOKE: "1" },
  stdio: ["ignore", "pipe", "pipe"],
});
let output = "";
let errors = "";
backend.stderr.on("data", (chunk) => { errors += chunk; });
const exited = once(backend, "exit");
const timeout = setTimeout(() => backend.kill(), 15_000);

try {
  const uiUrl = await new Promise((resolve, reject) => {
    backend.stdout.on("data", (chunk) => {
      output += chunk;
      const match = output.match(/^CTR_UI_URL=(http:\/\/127\.0\.0\.1:\d+\/#t=.+)$/m);
      if (match) resolve(match[1].trim());
    });
    backend.once("error", reject);
    backend.once("exit", (code) => reject(new Error(`backend exited before UI handshake (${code}): ${errors}`)));
  });

  const uri = new URL(uiUrl);
  const token = uri.hash.slice(1).match(/(?:^|&)t=([^&]+)/)?.[1];
  assert.ok(token, "UI URL must contain a one-time token");
  const headers = { Authorization: `Bearer ${decodeURIComponent(token)}` };

  const statusResponse = await fetch(new URL("/api/status", uri), { headers });
  assert.equal(statusResponse.status, 200);
  const status = await statusResponse.json();
  assert.equal(status.phase, "disabled");
  assert.equal(status.busy, false);
  assert.equal(status.mode, "local");
  assert.equal(status.chrome, undefined);
  assert.equal(status.service.state, "not_installed");
  assert.equal(status.capabilities.install, true);
  assert.equal(status.autostart.supported, false);
  assert.equal(status.capabilities.autostart, false);

  const serviceResponse = await fetch(new URL("/api/service", uri), { headers });
  assert.equal(serviceResponse.status, 200);
  const serviceStatus = await serviceResponse.json();
  assert.equal(serviceStatus.service.state, "not_installed");

  const quitResponse = await fetch(new URL("/api/quit", uri), { method: "POST", headers });
  assert.equal(quitResponse.status, 200);

  const [exitCode] = await exited;
  assert.equal(exitCode, 0, `backend did not exit cleanly: ${errors}`);
  console.log("desktop backend handshake and clean exit: ok");
} finally {
  clearTimeout(timeout);
  if (backend.exitCode === null) backend.kill();
  rmSync(dataDir, { recursive: true, force: true });
}
