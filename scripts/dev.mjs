import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const serverDir = path.join(rootDir, "server");
const tmpBin = "/tmp/pisod-dev";

const extraArgs = process.argv.slice(2);
let listenAddr = "127.0.0.1:8080";
for (let i = 0; i < extraArgs.length; i++) {
  if (extraArgs[i] === "--listen" && extraArgs[i + 1]) {
    listenAddr = extraArgs[i + 1];
  } else if (extraArgs[i].startsWith("--listen=")) {
    listenAddr = extraArgs[i].slice("--listen=".length);
  }
}
const reloadURL = `http://${listenAddr}/api/dev/trigger-reload`;

let child = null;
let rebuilding = false;
let pendingGoRebuild = false;
let goTimer = null;
let uiTimer = null;

function buildBinary() {
  return new Promise((resolve) => {
    const t0 = Date.now();
    const p = spawn("go", ["build", "-o", tmpBin, "./cmd/pisod"], {
      cwd: serverDir,
      stdio: "inherit",
    });
    p.on("exit", (code) => {
      if (code === 0) {
        console.log(`[dev] built in ${Date.now() - t0}ms`);
        resolve(true);
      } else {
        console.error("[dev] build failed — keeping current server alive until fixed");
        resolve(false);
      }
    });
  });
}

function stopChild() {
  return new Promise((resolve) => {
    if (!child || child.exitCode !== null) {
      child = null;
      return resolve();
    }
    const c = child;
    const force = setTimeout(() => {
      try { c.kill("SIGKILL"); } catch {}
    }, 1500);
    c.once("exit", () => {
      clearTimeout(force);
      if (child === c) child = null;
      resolve();
    });
    try { c.kill("SIGTERM"); } catch { resolve(); }
  });
}

function startChild() {
  child = spawn(tmpBin, ["--dev", ...extraArgs], {
    cwd: serverDir,
    stdio: "inherit",
  });
}

async function rebuildAndRestart() {
  if (rebuilding) {
    pendingGoRebuild = true;
    return;
  }
  rebuilding = true;
  try {
    const ok = await buildBinary();
    if (ok) {
      await stopChild();
      startChild();
    }
  } finally {
    rebuilding = false;
    if (pendingGoRebuild) {
      pendingGoRebuild = false;
      rebuildAndRestart();
    }
  }
}

async function triggerUIReload() {
  try {
    await fetch(reloadURL, { method: "POST" });
    console.log("[dev] UI changed -> reloaded browser");
  } catch {}
}

function isIgnored(relPath) {
  const norm = relPath.replaceAll("\\", "/");
  return (
    norm.startsWith("data/") ||
    norm.startsWith(".git/") ||
    norm.endsWith(".db") ||
    norm.endsWith(".db-wal") ||
    norm.endsWith(".db-shm") ||
    norm.endsWith("~") ||
    norm.endsWith(".swp") ||
    norm.endsWith(".tmp")
  );
}

console.log(`[dev] starting Piso WiFi with autoreload on http://${listenAddr}`);
if (!(await buildBinary())) {
  process.exit(1);
}
startChild();

fs.watch(serverDir, { recursive: true }, (_event, filename) => {
  if (!filename || isIgnored(filename)) return;
  const norm = filename.replaceAll("\\", "/");

  if (
    norm.startsWith("internal/web/static/") &&
    /\.(html|css|js|svg)$/i.test(norm)
  ) {
    clearTimeout(uiTimer);
    uiTimer = setTimeout(triggerUIReload, 120);
    return;
  }

  if (/\.(go|mod|sum)$/i.test(norm)) {
    clearTimeout(goTimer);
    goTimer = setTimeout(() => {
      console.log(`[dev] Go change (${norm}) -> rebuilding...`);
      rebuildAndRestart();
    }, 200);
  }
});

async function shutdown() {
  await stopChild();
  try { fs.unlinkSync(tmpBin); } catch {}
  process.exit(0);
}

process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
