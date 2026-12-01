// "exec" copies Go's wasm_exec.js into src/generated (bundled into the worker);
// "build" compiles cmd/agentops-wasm into src/generated/agentops.wasm, which
// vite emits under a hashed name.
import { execFileSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, rmSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { fileURLToPath } from "node:url";
import path from "node:path";

const here = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const local = path.join(homedir(), ".local/go/bin/go");
const go = process.env.GO ?? (existsSync(local) ? local : "go");

if (process.argv[2] === "exec") {
  const root = execFileSync(go, ["env", "GOROOT"], { cwd: here }).toString().trim();
  const target = path.join(here, "src/generated/wasm_exec.js");
  mkdirSync(path.dirname(target), { recursive: true });
  rmSync(target, { force: true }); // the GOROOT copy may be read-only
  copyFileSync(path.join(root, "lib/wasm/wasm_exec.js"), target);
} else {
  const out = path.join(here, "src/generated/agentops.wasm");
  mkdirSync(path.dirname(out), { recursive: true });
  execFileSync(go, ["build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", out, "./cmd/agentops-wasm"], {
    cwd: path.dirname(here),
    env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
    stdio: "inherit",
  });
  console.log(`agentops.wasm ${statSync(out).size} bytes`);
}
