// Time and memory of the built page over a large TEMPORARY copy of real logs:
// full analysis with "remember", then a reimport after a reload. Prints only
// counts, sizes and times. With a native reference the totals must match it.
// usage: node e2e/large.mjs <data>   where <data>/.claude-conta2/projects holds
// the copy (the caller creates it 0700 and removes it; it holds raw text).
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import http from "node:http";
import { homedir, loadavg, tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { expected as figures, open, totals as read } from "./ui.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../..");
const dist = path.resolve(here, "../dist");
const data = path.resolve(process.argv[2]);
const claudeDir = path.join(data, ".claude-conta2");
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".wasm": "application/wasm" };
const site = http.createServer((req, res) => {
  const file = path.join(dist, path.normalize(req.url === "/" ? "/index.html" : req.url.split("?")[0]));
  if (req.method !== "GET" || !file.startsWith(dist) || !existsSync(file)) return res.writeHead(404).end();
  res.writeHead(200, { "content-type": types[path.extname(file)] ?? "application/octet-stream" }).end(readFileSync(file));
});
await new Promise((ok) => site.listen(0, "127.0.0.1", ok));
const url = `http://127.0.0.1:${site.address().port}/`;

const cache = path.join(homedir(), ".cache/ms-playwright");
const shell = readdirSync(cache).filter((d) => d.startsWith("chromium_headless_shell-")).sort().at(-1);
const profile = mkdtempSync(path.join(tmpdir(), "agentops-large-profile-"));

// PSS of the browser and its descendants, sampled while a step runs.
function memory() {
  const parents = new Map();
  let root;
  for (const pid of readdirSync("/proc").filter((d) => /^\d+$/.test(d))) {
    try {
      parents.set(pid, readFileSync(`/proc/${pid}/stat`, "utf8").split(") ").at(-1).split(" ")[1]);
      const cmd = readFileSync(`/proc/${pid}/cmdline`, "utf8");
      if (cmd.includes(profile) && !cmd.includes("--type=")) root = pid;
    } catch {}
  }
  let total = 0;
  let biggest = 0;
  for (const pid of parents.keys()) {
    let p = pid;
    while (p && p !== root && p !== "0") p = parents.get(p);
    if (p !== root) continue;
    try {
      const kb = Number(/^Pss:\s+(\d+)/m.exec(readFileSync(`/proc/${pid}/smaps_rollup`, "utf8"))[1]);
      total += kb;
      biggest = Math.max(biggest, kb);
    } catch {}
  }
  return { total: Math.round(total / 1024), biggest: Math.round(biggest / 1024) };
}

let context;
try {
  context = await chromium.launchPersistentContext(profile, {
    executablePath: process.env.CHROMIUM ?? path.join(cache, shell, "chrome-headless-shell-linux64/chrome-headless-shell"),
    env: { ...process.env, LD_LIBRARY_PATH: [path.join(homedir(), ".local/lib/pw-deps"), process.env.LD_LIBRARY_PATH].filter(Boolean).join(":") },
  });
  const page = await context.newPage();
  let crashed = false;
  page.on("crash", () => (crashed = true));
  let roots;

  async function visit(first) {
    if (first) await page.goto(url);
    else {
      await page.reload();
      // The remembered result opens the comparison once loaded: wait for it.
      await page.getByText("Resultado salvo neste navegador em").waitFor({ timeout: 120_000 });
    }
    await open(page, "fontes");
    // Longest stall of the page's main thread, and every value of the bars.
    await page.evaluate(() => {
      window.stall = 0;
      let last = performance.now();
      setInterval(() => {
        const now = performance.now();
        window.stall = Math.max(window.stall, now - last - 100);
        last = now;
      }, 100);
      window.bar = [];
      window.texts = new Set();
      new MutationObserver(() => {
        const bar = document.querySelector('progress[aria-label="Progresso da análise"]');
        if (!bar) return;
        if (window.bar.at(-1)?.[1] !== bar.value) window.bar.push([performance.now(), bar.value]);
        window.texts.add(bar.parentElement.textContent);
      }).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true });
    });
    let peak = { total: 0, biggest: 0 };
    const timer = setInterval(() => {
      const m = memory();
      peak = { total: Math.max(peak.total, m.total), biggest: Math.max(peak.biggest, m.biggest) };
    }, 500);
    try {
      let mark = Date.now();
      await page.getByTestId("folder").setInputFiles(claudeDir, { timeout: 600_000 });
      await page.getByRole("button", { name: "Ler pastas", exact: true }).and(page.locator(":enabled")).waitFor({ timeout: 600_000 });
      const selectMs = Date.now() - mark;
      roots = await page.locator("label.root code").allInnerTexts();
      const warned = (await page.getByTestId("large").count()) === 1;
      if (first) await page.getByRole("checkbox", { name: "Lembrar neste navegador" }).check();
      mark = Date.now();
      await page.getByRole("button", { name: "Ler pastas", exact: true }).click();
      await page.getByText(/Análise concluída em|Falha na análise/).waitFor({ state: "attached", timeout: 1_800_000 });
      const analyzeMs = Date.now() - mark;
      const alerts = await page.getByRole("alert").count();
      if (await page.getByText("Falha na análise").count()) return { failed: true, analyzeMs, peak, crashed };
      await page.getByText("Lembrado neste navegador").waitFor({ timeout: 120_000 });
      const seen = await page.evaluate(() => ({
        stall: Math.round(window.stall),
        values: window.bar.map((v) => v[1]),
        // longest time the percentage stayed the same
        still: Math.round(Math.max(0, ...window.bar.slice(1).map((v, i) => v[0] - window.bar[i][0]))),
        eta: [...window.texts].some((t) => t.includes("restantes")),
        last: document.querySelector('progress[aria-label="Progresso da análise"]').parentElement.textContent,
      }));
      assert.ok(seen.values.every((v, i) => !i || v >= seen.values[i - 1]), "the bar went back");
      assert.equal(seen.values.at(-1), 100);
      const totals = await read(page);
      return { selectMs, analyzeMs, peakPssMB: peak, warned, alerts, stallMs: seen.stall, barSteps: seen.values.length,
        barStillMs: seen.still, eta: seen.eta, lastBar: seen.last, load: Number(loadavg()[0].toFixed(1)), totals };
    } catch (e) {
      return { failed: true, error: String(e).split("\n")[0], peak, crashed };
    } finally {
      clearInterval(timer);
    }
  }

  const full = await visit(true);
  console.log(JSON.stringify({ roots: roots?.length, full }));
  if (!full.failed) {
    const again = await visit(false);
    console.log(JSON.stringify({ again }));
    // Native reference over the same copy, with the roots the page detected.
    renameSync(claudeDir, path.join(data, "claude"));
    try {
      mkdirSync(path.join(data, "codex/sessions"), { recursive: true });
      writeFileSync(path.join(data, "request.json"), JSON.stringify({ projects: [{ slug: "perf", roots, content_policy: "metadata",
        sources: [{ provider: "claude", account: "claude2" }, { provider: "codex", account: "codex" }] }] }));
      const goLocal = path.join(homedir(), ".local/go/bin/go");
      const go = process.env.GO ?? (existsSync(goLocal) ? goLocal : "go");
      const native = JSON.parse(execFileSync(go, ["run", "./testdata/perf", data], { cwd: repo, maxBuffer: 1 << 28 })).totals;
      // The native tool counts every session; the page, those with usage.
      assert.ok(full.totals.sessions <= native.sessions);
      assert.deepEqual(full.totals, figures(native, full.totals.sessions));
      assert.deepEqual(again.totals, full.totals);
      console.log(JSON.stringify({ matches_native: true }));
    } finally {
      renameSync(path.join(data, "claude"), claudeDir);
    }
  }
} finally {
  await context?.close();
  site.close();
  rmSync(profile, { recursive: true, force: true });
}
