// Built page over a TEMPORARY copy of real logs (testdata/perf/prep.py, metadata
// policy): full import, then reimports after a reload from the remembered state.
// Prints only counts and times; totals must equal the native tool's.
// usage: node e2e/real.mjs <copy made by prep.py>   (the caller removes it)
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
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
const claudeDir = path.join(data, ".claude-conta2"); // default account in the page: claude2
renameSync(path.join(data, "claude"), claudeDir);

const listen = (s) => new Promise((ok) => s.listen(0, "127.0.0.1", () => ok(s.address().port)));
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".wasm": "application/wasm" };
const served = [];
const site = http.createServer((req, res) => {
  served.push(req.method);
  const file = path.join(dist, path.normalize(req.url === "/" ? "/index.html" : req.url.split("?")[0]));
  if (req.method !== "GET" || !file.startsWith(dist) || !existsSync(file)) return res.writeHead(404).end();
  res.writeHead(200, { "content-type": types[path.extname(file)] ?? "application/octet-stream" }).end(readFileSync(file));
});
const external = []; // anything not on localhost goes to the proxy
const proxy = http.createServer((req, res) => (external.push(1), res.writeHead(502).end()));
proxy.on("connect", (req, socket) => (external.push(1), socket.end()));
const url = `http://127.0.0.1:${await listen(site)}/`;

const cache = path.join(homedir(), ".cache/ms-playwright");
const shell = readdirSync(cache).filter((d) => d.startsWith("chromium_headless_shell-")).sort().at(-1);
const profile = mkdtempSync(path.join(tmpdir(), "agentops-real-profile-"));
let context;

try {
  context = await chromium.launchPersistentContext(profile, {
    executablePath: process.env.CHROMIUM ?? path.join(cache, shell, "chrome-headless-shell-linux64/chrome-headless-shell"),
    proxy: { server: `http://127.0.0.1:${await listen(proxy)}`, bypass: "127.0.0.1" },
    env: { ...process.env, LD_LIBRARY_PATH: [path.join(homedir(), ".local/lib/pw-deps"), process.env.LD_LIBRARY_PATH].filter(Boolean).join(":") },
  });
  const requests = [];
  let problems = 0;
  context.on("request", (r) => requests.push(r.url()));
  const page = await context.newPage();
  page.on("console", (m) => m.type() === "error" && problems++);
  page.on("pageerror", () => problems++);

  let roots;
  async function visit(first) {
    if (first) await page.goto(url);
    else {
      await page.reload();
      // The remembered result opens the comparison once loaded: wait for it.
      await page.getByText("Resultado salvo neste navegador em").waitFor({ timeout: 120_000 });
    }
    await open(page, "fontes");
    const input = page.getByTestId("folder");
    let mark = Date.now();
    for (const dir of [claudeDir, path.join(data, "codex")]) {
      await input.setInputFiles(dir, { timeout: 120_000 });
      await page.getByText(/Lendo (a seleção|arquivos)…/).waitFor({ state: "hidden", timeout: 120_000 });
    }
    await page.getByRole("button", { name: "Ler pastas", exact: true }).and(page.locator(":enabled")).waitFor({ timeout: 120_000 });
    const selectMs = Date.now() - mark;
    roots = await page.locator("label.root code").allInnerTexts();
    // Every detected root starts checked; remembering is opted into once.
    const boxes = page.locator("label.root input[type=checkbox]");
    for (let i = 0; i < roots.length; i++) assert.ok(await boxes.nth(i).isChecked());
    const remember = page.getByRole("checkbox", { name: "Lembrar neste navegador" });
    if (first) await remember.check();
    assert.ok(await remember.isChecked());

    mark = Date.now();
    await page.getByRole("button", { name: "Ler pastas", exact: true }).click();
    await page.getByText(/Análise concluída em/).waitFor({ state: "attached", timeout: 600_000 });
    const shownMs = Date.now() - mark;
    await page.getByText("Lembrado neste navegador").waitFor({ timeout: 60_000 });
    const savedMs = Date.now() - mark;
    assert.equal(await page.getByRole("alert").count(), 0, "the page shows an error");
    const unchanged = (await page.getByRole("list", { name: "Lacunas", includeHidden: true }).textContent()).match(/\d+ sem mudança/g) ?? [];
    const stateBytes = await page.evaluate(
      () =>
        new Promise((ok) => {
          const open = indexedDB.open("agentops", 1);
          open.onsuccess = () => {
            const get = open.result.transaction("kv").objectStore("kv").get("state");
            get.onsuccess = () => (open.result.close(), ok(get.result?.byteLength ?? 0));
          };
        }),
    );
    const totals = await read(page);
    return { selectMs, shownMs, savedMs, stateBytes, unchanged, totals, load: Number(loadavg()[0].toFixed(1)) };
  }

  const full = await visit(true);
  const again = [];
  for (let i = 0; i < 3; i++) again.push(await visit(false));

  // Native reference over the same copy, with the roots the page detected.
  renameSync(claudeDir, path.join(data, "claude"));
  const request = JSON.parse(readFileSync(path.join(data, "request.json"), "utf8"));
  assert.equal(request.projects[0].content_policy, "metadata");
  request.projects[0].roots = roots;
  writeFileSync(path.join(data, "request.json"), JSON.stringify(request));
  const goLocal = path.join(homedir(), ".local/go/bin/go");
  const go = process.env.GO ?? (existsSync(goLocal) ? goLocal : "go");
  const native = JSON.parse(execFileSync(go, ["run", "./testdata/perf", data], { cwd: repo, maxBuffer: 1 << 28 })).totals;
  // The native tool counts every session; the page, those with usage.
  const expected = figures(native, full.totals.sessions);
  assert.ok(full.totals.sessions <= native.sessions);
  for (const visit of [full, ...again]) assert.deepEqual(visit.totals, expected);

  const outside = requests.filter((u) => !u.startsWith(url) && !u.startsWith("blob:") && !u.startsWith("data:"));
  assert.equal(outside.length, 0);
  assert.equal(external.length, 0);
  assert.ok(served.every((m) => m === "GET"));
  assert.equal(problems, 0);

  // Erasing removes the remembered data.
  await open(page, "ajustes");
  await page.getByRole("button", { name: "Apagar dados lembrados" }).click();
  await page.getByText("Dados locais apagados.").waitFor();
  assert.equal(await page.evaluate(async () => (await indexedDB.databases()).length), 0);

  const brief = ({ totals, ...rest }) => rest;
  console.log(JSON.stringify({ ok: true, matches_native: true, detected_roots: roots.length, events: native.events,
    sessions: expected.sessions, full: brief(full), reimport: again.map(brief), requests: requests.length, external: external.length }));
} finally {
  await context?.close();
  site.close();
  proxy.close();
  rmSync(profile, { recursive: true, force: true });
  if (existsSync(claudeDir)) renameSync(claudeDir, path.join(data, "claude"));
}
