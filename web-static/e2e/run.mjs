// Headless Chromium over the built page (npm run build first): the totals must
// equal those of the native binary, day × day and A × B the manual sum of days, and
// nothing may leave localhost.
// CHROMIUM=<executable> overrides the browser; E2E_SHOT=<dir> saves screenshots.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import http from "node:http";
import { homedir, tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { expected, fields, open, totals, value } from "./ui.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../..");
const dist = path.resolve(here, "../dist");
const tmp = mkdtempSync(path.join(tmpdir(), "agentops-e2e-"));
const root = "/home/example/repos/demo-game"; // synthetic, need not exist

// --- labeled synthetic fixtures ---
function put(rel, text) {
  const file = path.join(tmp, rel);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
}
const fixture = (name) =>
  readFileSync(path.join(repo, "testdata", name), "utf8").replaceAll("{{ROOT}}", root);
const dir = "-home-example-repos-demo-game";
put(`home/.claude-conta2/projects/${dir}/s1.jsonl`, fixture("claude/session.jsonl"));
put(`home/.claude-conta2/projects/${dir}/s1/subagents/agent-a.jsonl`, fixture("claude/subagent.jsonl"));
// A copy of the Claude session one day later, so that an interval has two days.
put(`home/.claude-conta2/projects/${dir}/s2.jsonl`, fixture("claude/session.jsonl")
  .replaceAll("2026-01-01", "2026-01-02").replaceAll("c001", "c002").replace(/"u-(\d)/g, '"v-$1').replaceAll("msg_", "msg2_").replaceAll("toolu_", "toolu2_"));
for (const n of ["main", "cumulative", "nousage", "outside", "rollout-synthetic"])
  put(`home/.codex/sessions/2026/11/20/rollout-${n.replace("rollout-", "")}.jsonl`, fixture(`codex/${n}.jsonl`));
// A session with synthetic secrets, assembled so that no scanner flags this file.
const secretId = "00000000-0000-4000-8000-00000000cafe";
const apiKey = "sk-" + "A1b2".repeat(8), password = "hunter2" + "-synthetic", ghToken = "ghp_" + "Ab3d".repeat(8);
const secrets = [apiKey, password, ghToken, ".ssh/id_rsa", ".aws/credentials", ".credentials.json", "AUTHFILEBODY", "CMDOUTPUT"];
const secretRecord = (i, type, content, usage) => JSON.stringify({
  type, uuid: `sec-${i}`, sessionId: secretId, cwd: root, version: "2.1.332", timestamp: `2026-01-01T13:00:0${i}.000Z`,
  message: { role: type, content, ...(usage && { id: `msg_sec${i}`, model: "claude-sonnet-5-5", usage }) },
});
put(`home/.claude-conta2/projects/${dir}/${secretId}.jsonl`, [
  secretRecord(1, "user", `MARCA-PROMPT key ${apiKey} password=${password} em ~/.ssh/id_rsa e /home/example/.aws/credentials`),
  secretRecord(2, "assistant", [{ type: "text", text: `MARCA-REPLY ${ghToken} .claude/.credentials.json` }],
    { input_tokens: 900000, cache_creation_input_tokens: 1000, cache_read_input_tokens: 5000, output_tokens: 10 }),
  secretRecord(3, "assistant", [{ type: "tool_use", id: "toolu_sec1", name: "Read", input: { file_path: "/home/example/.aws/credentials" } },
    { type: "tool_use", id: "toolu_sec2", name: "Bash", input: { command: "echo MARCA-TOOL" } }]),
  secretRecord(4, "user", [{ type: "tool_result", tool_use_id: "toolu_sec1", content: "AUTHFILEBODY" },
    { type: "tool_result", tool_use_id: "toolu_sec2", content: "CMDOUTPUT" }]),
  secretRecord(5, "user", `MARCA-LONGA ${"palavra ".repeat(800)}`),
].join("\n") + "\n");
// A long conversation, above the single-file limit of the export.
const bigId = "b1b1b1b1-0000-4000-8000-000000000001";
const bigRecord = (i, type, content, usage) => JSON.stringify({
  type, uuid: `big-${i}`, sessionId: bigId, cwd: root, version: "2.1.332", timestamp: new Date(Date.parse("2026-01-01T14:00:00Z") + i * 1000).toISOString(),
  message: { role: type, content, ...(usage && { id: `msg_big${i}`, model: "claude-sonnet-5-5", usage }) },
});
put(`home/.claude-conta2/projects/${dir}/${bigId}.jsonl`, [
  ...Array.from({ length: 70 }, (_, i) => bigRecord(i, "user", `MARCA-BIG-${String(i).padStart(2, "0")} ${"grande ".repeat(2700)}`)),
  bigRecord(70, "assistant", [{ type: "text", text: "MARCA-BIG-FIM" }], { input_tokens: 10, cache_creation_input_tokens: 0, cache_read_input_tokens: 0, output_tokens: 1 }),
].join("\n") + "\n");
// Text of the conversations, which must never be stored.
const spoken = ["MARCA-", "run the example check", "fix the bug", "palavra palavra"];
// Decoys that must be ignored.
put("home/.claude-conta2/.credentials.json", '{"SYNTHETIC":"DECOY"}');
put("home/.claude-conta2/history.jsonl", '{"cwd":"/home/example/decoy"}\n');
put("home/.codex/auth.json", '{"SYNTHETIC":"DECOY"}');
put("home/.codex/history.jsonl", '{"cwd":"/home/example/decoy"}\n');
// Another folder whose only log has no usage.
put("empty/.codex/sessions/2026/11/20/rollout-nousage.jsonl", fixture("codex/nousage.jsonl"));
put(`second/.claude/projects/${dir}/s9.jsonl`, fixture("claude/session.jsonl"));

// --- native baseline: the real binary, SQLite and export ---
const goLocal = path.join(homedir(), ".local/go/bin/go");
const go = process.env.GO ?? (existsSync(goLocal) ? goLocal : "go");
const bin = path.join(tmp, "agentops");
execFileSync(go, ["build", "-o", bin, "./cmd/agentops"], { cwd: repo });
put("config.json", JSON.stringify({
  database: path.join(tmp, "native.db"),
  projects: [{ slug: "demo", roots: [root], content_policy: "metadata",
    sources: [{ provider: "claude", account: "claude2" }, { provider: "codex", account: "codex" }] }],
}));
const cfg = ["--config", path.join(tmp, "config.json")];
execFileSync(bin, ["import", ...cfg, "--claude-dir", path.join(tmp, "home/.claude-conta2"), "--codex-home", path.join(tmp, "home/.codex")]);
execFileSync(bin, ["export", ...cfg, "--period", "all", "--timezone", "UTC", "--out", path.join(tmp, "out")]);
const zip = path.join(tmp, "out", readdirSync(path.join(tmp, "out")).find((f) => f.endsWith(".zip")));
const member = (name) => JSON.parse(execFileSync("unzip", ["-p", zip, name], { maxBuffer: 1 << 26 }));
const native = { ...member("daily-metrics.json"), models: member("agents.json").by_model, sessions: member("sessions.json").sessions };

// --- servers: the static files, and an "elsewhere" that must never be reached ---
const listen = (s) => new Promise((ok) => s.listen(0, "127.0.0.1", () => ok(s.address().port)));
const served = [];
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".wasm": "application/wasm" };
let held = null; // while an array, the WASM response waits in it
const site = http.createServer((req, res) => {
  served.push(`${req.method} ${req.url}`);
  if (req.url === "/control-without-csp") {
    const html = readFileSync(path.join(dist, "index.html"), "utf8").replace(/<meta http-equiv="Content-Security-Policy"[^>]*>/, "");
    return res.writeHead(200, { "content-type": "text/html" }).end(html.replaceAll("./assets/", "/assets/"));
  }
  const file = path.join(dist, path.normalize(req.url === "/" ? "/index.html" : req.url.split("?")[0]));
  if (req.method !== "GET" || !file.startsWith(dist) || !existsSync(file)) return res.writeHead(404).end();
  const send = () => res.writeHead(200, { "content-type": types[path.extname(file)] ?? "application/octet-stream" }).end(readFileSync(file));
  if (held && file.endsWith(".wasm")) held.push(send);
  else send();
});
const reached = [];
const elsewhere = http.createServer((req, res) => {
  reached.push(req.url);
  res.writeHead(200, { "access-control-allow-origin": "*" }).end("reached");
});
const external = []; // anything not on localhost goes to the proxy
const proxy = http.createServer((req, res) => (external.push(req.url), res.writeHead(502).end()));
proxy.on("connect", (req, socket) => (external.push(req.url), socket.end()));
const url = `http://127.0.0.1:${await listen(site)}/`;
const otherUrl = `http://127.0.0.1:${await listen(elsewhere)}/probe`;
const proxyPort = await listen(proxy);

function findChromium() {
  if (process.env.CHROMIUM) return process.env.CHROMIUM;
  const cache = path.join(homedir(), ".cache/ms-playwright");
  const found = readdirSync(cache).filter((d) => d.startsWith("chromium_headless_shell-")).sort().at(-1);
  return path.join(cache, found, "chrome-headless-shell-linux64/chrome-headless-shell");
}
const libs = path.join(homedir(), ".local/lib/pw-deps");
const browser = await chromium.launch({
  executablePath: findChromium(),
  proxy: { server: `http://127.0.0.1:${proxyPort}`, bypass: "127.0.0.1" },
  env: { ...process.env, LD_LIBRARY_PATH: [libs, process.env.LD_LIBRARY_PATH].filter(Boolean).join(":") },
});

try {
  const context = await browser.newContext({ timezoneId: "UTC", viewport: { width: 1280, height: 900 } }); // native days are UTC
  const page = await context.newPage();
  const requests = [], workers = [], problems = [];
  context.on("request", (r) => requests.push(r.url()));
  page.on("worker", (w) => workers.push(w.url()));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(String(e)));
  const shots = process.env.E2E_SHOT;
  const shot = async (name) => {
    if (!shots) return;
    mkdirSync(shots, { recursive: true });
    await page.screenshot({ path: path.join(shots, `${name}.png`), fullPage: true });
  };
  const nav = page.getByRole("navigation", { name: "Abas" }).getByRole("link");
  const allTabs = ["Visão geral", "Comparar A × B", "Consumo", "Sessões", "Avaliações", "Projetos", "Fontes", "Ajustes"];
  const filters = page.getByRole("group", { name: "Filtros" });
  const hash = () => page.evaluate(() => location.hash);
  async function onlySources() {
    assert.deepEqual(await nav.allInnerTexts(), ["Fontes"]);
    assert.equal(await filters.count(), 0);
    assert.equal(await page.getByRole("button", { name: "Analisar com IA", exact: true }).count(), 0);
    for (const h of ["visao", "comparar", "consumo", "sessoes", "avaliacoes", "projetos", "ajustes", "qualquer"]) {
      await open(page, h);
      await page.waitForFunction(() => location.hash === "#fontes");
      assert.deepEqual(await nav.allInnerTexts(), ["Fontes"], h);
    }
    assert.equal(await page.locator("table[aria-label=Indicadores]").count(), 0);
  }

  await page.goto(`${url}#comparar`);
  await page.getByText("Nenhuma pasta selecionada.").waitFor();
  assert.equal(await hash(), "#fontes");
  await onlySources();
  await shot("1-fontes-vazio");

  // The reading indicator can be very short: record whether it was ever rendered.
  await page.evaluate(() => {
    window.bar = [];
    new MutationObserver(() => {
      if (document.querySelector('progress[aria-label="Progresso da leitura"]')) window.sawReading = true;
      const bar = document.querySelector('progress[aria-label="Progresso da análise"]');
      if (bar && window.bar.at(-1) !== bar.value) window.bar.push(bar.value);
    }).observe(document.body, { subtree: true, childList: true, characterData: true });
  });
  const input = page.getByTestId("folder");
  const onlyRoot = async () => {
    for (const box of await page.locator("label.root input[type=checkbox]").all())
      if (![root, "Lembrar neste navegador"].includes((await box.locator("..").innerText()).trim())) await box.uncheck();
  };
  const select = async (...folders) => {
    for (const [folder, logs] of folders) {
      await input.setInputFiles(path.join(tmp, folder));
      await page.getByText(`· ${logs} logs ·`).first().waitFor();
      await page.locator("li", { hasText: path.basename(folder) }).getByText(`· ${logs} logs ·`).first().waitFor();
    }
    await page.getByRole("checkbox", { name: root }).waitFor();
    await page.locator(".spinner").waitFor({ state: "detached" });
    await onlyRoot();
  };
  const both = [["home/.claude-conta2", 5], ["home/.codex", 5]];
  await select(...both);
  assert.equal(await page.getByText("decoy").count(), 0);
  assert.ok(await page.evaluate(() => window.sawReading), "no reading bar");

  async function analyze() {
    await page.getByRole("button", { name: "Ler pastas", exact: true }).click();
    await page.getByText(/Análise concluída em|Falha na análise/).waitFor({ state: "attached", timeout: 60_000 });
    assert.equal(await page.getByRole("alert").count(), 0, await page.locator("main").innerText());
  }

  // Hold the WASM so the indicator can be observed, past the 5 s hint.
  held = [];
  await page.getByRole("button", { name: "Ler pastas", exact: true }).click();
  await page.getByRole("button", { name: "Analisando…" }).and(page.locator(":disabled")).waitFor();
  await page.getByText("Carregando o núcleo…").waitFor();
  await page.locator(".spinner").waitFor();
  await page.getByText("1 s", { exact: true }).waitFor();
  await page.getByText("Históricos grandes podem levar minutos").waitFor({ timeout: 10_000 });
  assert.deepEqual(await nav.allInnerTexts(), ["Fontes"]);
  const release = held;
  held = null;
  const started = Date.now();
  for (const send of release) send();
  await page.getByRole("table", { name: "Indicadores" }).waitFor({ timeout: 60_000 });
  const ms = Date.now() - started;
  assert.equal(await hash(), "#comparar");
  assert.deepEqual(await nav.allInnerTexts(), allTabs);
  assert.equal(await page.getByRole("button", { name: "Analisar com IA", exact: true }).count(), 2);
  await open(page, "fontes");
  assert.equal(await page.getByRole("button", { name: "Analisar com IA", exact: true }).count(), 0);
  assert.equal(await page.getByRole("button", { name: "Ler pastas", exact: true }).count(), 1);
  await open(page, "comparar");
  assert.equal(await filters.getByRole("combobox", { name: "Período" }).count(), 0);
  assert.equal(await filters.getByRole("combobox").count(), 3);
  assert.equal(await page.getByRole("alert").count(), 0);
  // The bar only advances and ends at 100%, over every selected log.
  const bar = await page.evaluate(() => window.bar);
  assert.ok(bar.length >= 2 && bar.every((v, i) => !i || v >= bar[i - 1]), `bar: ${bar}`);
  assert.equal(bar.at(-1), 100);

  const withUsage = native.sessions.filter((s) => s.tokens.samples > 0);
  const day = (key) => native.days.find((d) => d.key === key);
  assert.ok(native.totals.tokens.input_total > 0);
  const want = expected(native.totals, withUsage.length);
  assert.deepEqual(await totals(page), want);
  await shot("2-visao");

  await open(page, "consumo");
  async function sameRows(title, groups, key) {
    const table = page.getByRole("table", { name: title });
    assert.equal(await table.locator("tbody tr").count(), groups.length, title);
    for (const g of groups) {
      const row = table.locator(`tr[data-row="${key(g)}"]`);
      for (const f of fields.slice(0, 5)) assert.equal(await value(row.locator(`td[data-field="${f}"]`)), g.tokens[f] ?? null, `${title} ${key(g)} ${f}`);
    }
  }
  const used = (list) => list.filter((g) => g.tokens.samples > 0);
  await sameRows("Por dia", used(native.days), (g) => g.key);
  await sameRows("Por modelo", used(native.models), (g) => (g.key === "unknown" ? "desconhecido" : g.key));
  assert.equal(await page.locator('tr[data-row="<synthetic>"]').count(), 0);
  for (const metric of ["Input total", "Output", "Cache gravado", "Composição"])
    await page.getByRole("group", { name: "Métrica" }).getByRole("button", { name: metric }).click();
  await page.locator('svg[aria-label="Série diária"] rect.hit').first().hover();
  await page.getByRole("tooltip").waitFor();
  await shot("3-consumo");

  // Day × day (the default) against the native days. The last two days with data,
  // unless the clock of this machine is on one of the fixture days.
  await open(page, "comparar");
  const pressed = (name) => page.getByRole("button", { name, exact: true }).getAttribute("aria-pressed");
  assert.equal(await pressed("Dia × Dia"), "true");
  const dated = native.days.filter((d) => d.tokens.samples > 0).map((d) => d.key).filter((k) => /^\d{4}-/.test(k)).sort();
  const [previous, last] = dated.slice(-2);
  const first = page.locator('input[aria-label="Primeiro dia"]'), second = page.locator('input[aria-label="Segundo dia"]');
  assert.deepEqual([await first.inputValue(), await second.inputValue()], [previous, last]);
  const nativeDay = (key, f) => native.days.find((d) => d.key === key)?.tokens[f] ?? null;
  const cell = async (locator) => {
    const v = await locator.getAttribute("data-value");
    return v === null ? null : Number(v);
  };
  const indicatorOf = (key, col) => page.locator(`table[aria-label=Indicadores] tr[data-row="${key}"] td[data-col="${col}"]`);
  async function sameDays(a, b) {
    assert.deepEqual([await first.inputValue(), await second.inputValue()], [a, b]);
    for (const [col, key] of [["a", a], ["b", b]])
      if (dated.includes(key)) {
        assert.equal(await cell(indicatorOf("total", col)), nativeDay(key, "input_total"), key);
        assert.equal(await cell(indicatorOf("output", col)), nativeDay(key, "output_total"), key);
      }
  }
  await sameDays(previous, last);
  const dm = (k) => `${k.slice(8)}/${k.slice(5, 7)}`;
  const compact = (v) => new Intl.NumberFormat("pt-BR", { notation: "compact", maximumFractionDigits: 1 }).format(v);
  const comparison = (a, b) => {
    if (a === 0) return "sem base em A";
    const diff = (b - a) / a * 100;
    return Math.abs(diff) < 0.05 ? "igual" : `${Math.abs(diff).toLocaleString("pt-BR", { maximumFractionDigits: 1 })}% ${diff > 0 ? "maior" : "menor"}`;
  };
  const dayA = nativeDay(previous, "input_total"), dayB = nativeDay(last, "input_total");
  const phrase = await page.getByRole("heading", { level: 1 }).innerText();
  assert.equal(phrase, `Em ${dm(last)} o input foi ${comparison(dayA, dayB)} que em ${dm(previous)} (${compact(dayA)} → ${compact(dayB)}). Defina preços.`);
  await shot("4a-dia");
  const shift = (k, n) => new Date(Date.parse(`${k}T00:00:00Z`) + n * 864e5).toISOString().slice(0, 10);
  for (const [name, input, key] of [["Primeiro dia", first, previous], ["Segundo dia", second, last]]) {
    await page.getByRole("button", { name: `${name}: um dia antes` }).click();
    assert.equal(await input.inputValue(), shift(key, -1));
    await page.getByRole("button", { name: `${name}: um dia depois` }).click();
    assert.equal(await input.inputValue(), key);
  }
  await page.getByRole("button", { name: "Trocar os dias" }).click();
  await sameDays(last, previous);
  // Every day of the table equals the native one; a click compares it with the day before.
  await page.getByRole("combobox", { name: "Dias mostrados" }).selectOption("all");
  const dayRows = page.getByRole("table", { name: "Dia a dia" }).locator("tbody tr");
  for (const key of dated) {
    const row = page.locator(`table[aria-label="Dia a dia"] tr[data-row="${key}"]`);
    assert.equal(await cell(row.locator('td[data-col="total"]')), nativeDay(key, "input_total"), key);
    assert.equal(await cell(row.locator('td[data-col="output"]')), nativeDay(key, "output_total"), key);
  }
  assert.ok((await dayRows.count()) > dated.length);
  await page.locator(`table[aria-label="Dia a dia"] tr[data-row="${dated[1]}"]`).click();
  await sameDays(shift(dated[1], -1), dated[1]);
  assert.equal(await page.evaluate(() => localStorage.getItem("agentops.cmpDays")), JSON.stringify({ a: shift(dated[1], -1), b: dated[1] }));

  await page.getByRole("button", { name: "Comparar períodos" }).click();
  const intervals = { A: ["2026-01-01", "2026-01-02"], B: ["2026-11-20", "2026-11-20"] };
  for (const [name, [from, to]] of Object.entries(intervals)) {
    await page.getByLabel(`Fim de ${name}`).fill(to);
    await page.getByLabel(`Início de ${name}`).fill(from);
  }
  const manual = (days, f) => {
    const values = days.map((d) => day(d).tokens[f] ?? null).filter((v) => v !== null);
    return values.length ? values.reduce((a, b) => a + b, 0) : null;
  };
  const daysA = ["2026-01-01", "2026-01-02"], daysB = ["2026-11-20"];
  const indicator = (key, col) => page.locator(`table[aria-label=Indicadores] tr[data-row="${key}"] td[data-col="${col}"]`);
  const attr = async (locator) => {
    const v = await locator.getAttribute("data-value");
    return v === null ? null : Number(v);
  };
  for (const [col, days] of [["a", daysA], ["b", daysB]]) {
    for (const [key, f] of [["total", "input_total"], ["uncached", "input_uncached"], ["read", "cache_read"], ["write", "cache_write"], ["output", "output_total"], ["reasoning", "reasoning_output"]])
      assert.equal(await attr(indicator(key, col)), manual(days, f), `${col} ${key}`);
    assert.equal(await attr(indicator("requests", col)), days.reduce((n, d) => n + day(d).tokens.samples, 0), `${col} requests`);
    assert.equal(await attr(indicator("daily", col)), manual(days, "input_total") / days.length, `${col} daily`);
    assert.equal(await attr(indicator("activeDays", col)), days.length, `${col} days`);
  }
  const mdA = manual(daysA, "input_total") / 2, mdB = manual(daysB, "input_total");
  const title = await page.getByRole("heading", { level: 1 }).innerText();
  assert.equal(title, `Em 20/11 o input por dia foi ${comparison(mdA, mdB)} que de 01/01 a 02/01 (${compact(mdA)} → ${compact(mdB)}). Defina preços.`);
  await page.getByTestId("sizes").waitFor();
  const bars = page.locator('svg[aria-label="Input por dia, 01/01–02/01 e 20/11"] rect.hit');
  assert.equal(await bars.count(), 2);
  await bars.first().hover();
  assert.match(await page.getByRole("tooltip").innerText(), /01\/01–02\/01 · 1 jan[^\n]*\n20\/11 · 20 nov/);
  await shot("4-comparar");
  await page.getByRole("button", { name: "Trocar A e B" }).click();
  assert.equal(await attr(indicator("total", "a")), manual(daysB, "input_total"));
  for (const name of ["Hoje × ontem", "7 dias × 7 anteriores", "Esta semana × anterior", "Este mês × anterior", "30 dias × 30 anteriores"])
    await page.getByRole("button", { name }).click();
  assert.ok(await page.evaluate(() => localStorage.getItem("agentops.cmp")));

  await open(page, "sessoes");
  await page.getByRole("combobox", { name: "Período" }).selectOption("all");
  const rows = page.getByRole("table", { name: "Sessões" }).locator("tbody tr");
  assert.equal(await rows.count(), withUsage.length);
  for (const s of withUsage) {
    const row = page.locator(`tr[data-row="${s.provider}/${s.account}/${s.source_session_id}"]`);
    assert.equal(await value(row.locator('td[data-field="input_total"]')), s.tokens.input_total, s.source_session_id);
  }
  await shot("5-sessoes");
  await rows.first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("heading", { name: /Ferramentas/ }).waitFor();
  await dialog.getByRole("button", { name: "5 estrelas" }).click();
  await shot("6-sessao");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
  await open(page, "avaliacoes");
  await page.getByRole("heading", { name: "Avalie suas conversas" }).waitFor();
  await shot("7-avaliacoes");
  await open(page, "projetos");
  await page.locator(`table[aria-label=Projetos] tr[data-row="${root}"]`).click();
  await page.waitForFunction(() => location.hash === "#sessoes");
  assert.equal(await page.getByRole("combobox", { name: "Projeto" }).inputValue(), root);
  await open(page, "ajustes");
  assert.equal(await filters.count(), 0);
  await page.getByRole("spinbutton").first().fill("3");
  await shot("8-ajustes");
  // Narrow screen and dark theme: nothing wider than the window.
  await page.setViewportSize({ width: 390, height: 800 });
  await page.emulateMedia({ colorScheme: "dark" });
  for (const h of ["visao", "comparar", "consumo", "sessoes", "avaliacoes", "projetos", "fontes", "ajustes"]) {
    await open(page, h);
    // Both modes of the comparison.
    for (const mode of h === "comparar" ? ["Comparar períodos", "Dia × Dia"] : [null]) {
      if (mode) await page.getByRole("button", { name: mode, exact: true }).click();
      await page.waitForTimeout(50);
      const width = await page.evaluate(() => document.documentElement.scrollWidth);
      assert.ok(width <= 390, `${h} ${mode}: ${width}px wide`);
    }
    if (h === "comparar") await shot("9-estreito-escuro");
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.emulateMedia({ colorScheme: "light" });

  // Nothing from the logs is stored without opt-in.
  const stored = () =>
    page.evaluate(
      () =>
        new Promise((ok) => {
          const open = indexedDB.open("agentops", 1);
          open.onupgradeneeded = () => open.result.createObjectStore("kv");
          open.onsuccess = () => {
            const keys = open.result.transaction("kv").objectStore("kv").getAllKeys();
            keys.onsuccess = () => (open.result.close(), ok(keys.result.join()));
          };
        }),
    );
  assert.equal(await stored(), "");

  // Remember, reload, reimport from the saved state, erase.
  await open(page, "fontes");
  const remember = page.getByRole("checkbox", { name: "Lembrar neste navegador" });
  await remember.check();
  await analyze();
  await page.getByText("Lembrado neste navegador").waitFor();
  assert.equal(await stored(), "last,state");
  await page.goto(url);
  await page.reload();
  await page.getByText("Resultado salvo neste navegador em").waitFor();
  assert.equal(await hash(), "#comparar");
  assert.deepEqual(await nav.allInnerTexts(), allTabs);
  assert.deepEqual(await totals(page), want);

  // Conversation: only from files still selected; after a reload there are none.
  const dialog2 = page.getByRole("dialog");
  async function conversation(id, account = "claude/claude2") {
    await open(page, "sessoes");
    await page.getByRole("combobox", { name: "Período", exact: true }).selectOption("all");
    await page.locator(`table[aria-label="Sessões"] tr[data-row="${account}/${id}"]`).click();
    await dialog2.getByRole("button", { name: "Conversa" }).click();
  }
  const close = async () => {
    await page.keyboard.press("Escape");
    await dialog2.waitFor({ state: "detached" });
  };
  await conversation(secretId);
  await dialog2.getByText("Selecione a pasta de novo em").waitFor();
  await close();
  await page.getByRole("button", { name: "Analisar com IA", exact: true }).first().click();
  await dialog2.getByText("Mais opções").click();
  await dialog2.getByRole("checkbox", { name: "Incluir as conversas" }).check();
  await dialog2.getByText("Selecione a pasta de novo em Fontes. O export leva só as métricas.").waitFor();
  assert.ok(await dialog2.getByRole("button", { name: "Baixar .md" }).isEnabled());
  await close();
  // Other order of selection: the saved state must still apply.
  await open(page, "fontes");
  await select(...[...both].reverse());
  assert.ok(await remember.isChecked());
  await analyze();
  await page.getByText("Lembrado neste navegador").waitFor();
  await page.getByText("sem mudança desde a última análise").first().waitFor();
  assert.deepEqual(await totals(page), want, "reimport");

  const noSecrets = (text, where) => {
    for (const s of secrets) assert.ok(!text.includes(s), `${where} holds ${s}`);
  };
  await conversation(secretId);
  const messages = dialog2.getByRole("list", { name: "Mensagens" });
  await messages.waitFor();
  const shown = await messages.innerText();
  noSecrets(shown, "conversation");
  for (const s of ["MARCA-PROMPT", "MARCA-REPLY", "MARCA-TOOL", "[REDACTED:credential_path]", "arquivo de autenticação"]) assert.ok(shown.includes(s), s);
  assert.match(shown, /truncado: [\d.]+ bytes omitidos/);
  await shot("10-conversa");
  await close();
  // A file whose name is not the session ID is found by its first lines.
  await conversation("00000000-0000-4000-8000-00000000c001");
  await messages.getByText("SYNTHETIC: run the example check").waitFor();
  await close();
  await conversation("s-main", "codex/codex");
  await messages.getByText(/fix the bug/).waitFor();
  assert.ok(!(await messages.innerText()).includes("hunter2value"));
  await close();

  // Export: the conversations by default, confirmed, then copied or downloaded.
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: new URL(url).origin });
  const preview = dialog2.getByLabel("Prévia do Markdown");
  const include = dialog2.getByRole("checkbox", { name: "Incluir as conversas" });
  const confirmBox = dialog2.getByRole("checkbox", { name: /Confirmo/ });
  const estimate = dialog2.getByTestId("estimate");
  const button = (name) => dialog2.getByRole("button", { name, exact: true });
  const instruction = "Identifique pontos de crescimento de contexto e ajustes que vale testar. Apresente evidências para cada conclusão e indique lacunas nos dados.";
  // Keep the real popup gesture while stopping its navigation before it reaches the proxy.
  await page.evaluate(() => {
    window.agentopsOpenedUrls = [];
    const open = window.open;
    window.open = function (target, name, features) {
      window.agentopsOpenedUrls.push(String(target));
      return open.call(window, "about:blank", name, features);
    };
  });
  const assistant = async (name, host, attachment) => {
    const [popup] = await Promise.all([page.waitForEvent("popup"), button(name).click()]);
    await popup.waitForLoadState();
    const opened = await page.evaluate(() => window.agentopsOpenedUrls.at(-1));
    const address = new URL(opened);
    assert.equal(address.origin + address.pathname, host);
    assert.equal(address.searchParams.get("q"), instruction + (attachment ? " O relatório está no arquivo anexado." : " Vou colar o relatório abaixo."));
    assert.ok(opened.includes("q="));
    await popup.close();
    if (attachment) {
      const card = dialog2.locator(".file-card");
      await card.getByText("Arraste este cartão para o chat").waitFor();
      const drag = await card.evaluate((node) => {
        const transfer = new DataTransfer();
        node.dispatchEvent(new DragEvent("dragstart", { bubbles: true, dataTransfer: transfer }));
        return { name: transfer.files[0]?.name, size: transfer.files[0]?.size, download: transfer.getData("DownloadURL") };
      });
      assert.ok(drag.size > 0 && drag.download.includes(drag.name));
      return drag.name;
    }
  };
  const save = async (name, ext) => {
    const [download] = await Promise.all([page.waitForEvent("download"), button(name).click()]);
    assert.match(download.suggestedFilename(), new RegExp(`^agentops-export-\\d{4}-\\d\\d-\\d\\d\\.${ext}$`));
    return download.path();
  };
  const metrics = (text) => {
    for (const [label, f] of [["Input total", "input_total"], ["Output", "output_total"], ["Cache lido", "cache_read"]]) {
      const found = text.split("## Totais")[1].match(new RegExp(`\\| ${label} \\| ([\\d.]+)\\*? \\|`));
      assert.equal(Number(found[1].replaceAll(".", "")), native.totals.tokens[f], label);
    }
  };
  const marks = (text) => [...text.matchAll(/MARCA-BIG-\d\d/g)].map((m) => m[0]);
  const bigMarks = Array.from({ length: 70 }, (_, i) => `MARCA-BIG-${String(i).padStart(2, "0")}`);

  await open(page, "visao");
  await page.getByRole("button", { name: "Analisar com IA", exact: true }).first().click();
  await dialog2.getByText("Mais opções").click();
  await dialog2.getByRole("combobox", { name: "Período do export" }).selectOption("all");
  assert.equal(await include.isChecked(), false, "metrics only by default");
  await include.check();
  const picks = dialog2.getByRole("group", { name: "Selecione as sessões" }).getByRole("checkbox");
  for (const box of await picks.all()) await box.check();
  await dialog2.getByText("sai no arquivo").waitFor();
  await estimate.waitFor();
  assert.match(await estimate.innerText(), /sessões com conversa.*tamanho estimado.*\.zip com \d+ arquivos/s);
  assert.ok(await button("Baixar .zip").isDisabled() && await button("Copiar resumo").isDisabled() && await button("Claude").isDisabled(), "no confirmation");
  await confirmBox.check();
  const resume = await preview.textContent();
  assert.ok(resume.startsWith(instruction));
  assert.match(await assistant("Claude", "https://claude.ai/new", true), /\.zip$/);
  noSecrets(resume, "summary");
  for (const s of spoken) assert.ok(!resume.includes(s), `summary holds ${s}`);
  metrics(resume);
  await button("Copiar resumo").click();
  await dialog2.getByText("Copiado.").waitFor();
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), resume);
  await shot("11-export");

  const packed = await save("Baixar .zip", "zip");
  const names = execFileSync("unzip", ["-Z1", packed]).toString().trim().split("\n");
  assert.equal(names[0], "resumo.md");
  assert.ok(names.slice(1).every((n) => /^conversas\/\d{4}-\d\d-\d\d-[A-Za-z0-9._-]+\.md$/.test(n)), `${names}`);
  const contents = names.map((n) => execFileSync("unzip", ["-p", packed, n], { maxBuffer: 1 << 26 }));
  for (const [i, c] of contents.entries()) assert.ok(c.length <= 1 << 20, `${names[i]}: ${c.length} bytes`);
  assert.equal(contents[0].toString(), resume);
  const inZip = contents.map(String).join("\n");
  noSecrets(inZip, "zip");
  for (const s of ["MARCA-PROMPT", "MARCA-REPLY", "MARCA-LONGA", "MARCA-BIG-FIM", "SYNTHETIC: run the example check", "fix the bug", "**Ferramenta: Bash**", "**Ferramenta: Read**"])
    assert.ok(inZip.includes(s), `zip lacks ${s}`);
  assert.ok(!inZip.includes("MARCA-TOOL") && !inZip.includes("hunter2value"), "tool input or secret in the zip");
  assert.deepEqual(marks(inZip), bigMarks);

  // With a larger file limit the same fits in one .md, and a smaller message limit truncates.
  await dialog2.getByRole("combobox", { name: "Por arquivo" }).selectOption("5");
  await button("Baixar .md").waitFor();
  assert.equal(await confirmBox.isChecked(), false);
  await confirmBox.check();
  const full = await preview.textContent();
  assert.match(await assistant("ChatGPT", "https://chatgpt.com/", true), /\.md$/);
  noSecrets(full, "single .md");
  metrics(full);
  assert.deepEqual(marks(full), bigMarks);
  assert.ok(full.indexOf("MARCA-PROMPT") < full.indexOf("MARCA-REPLY") && full.indexOf("MARCA-REPLY") < full.indexOf("MARCA-LONGA"));
  // Largest input first: the secret session before the long one.
  assert.ok(full.indexOf("MARCA-PROMPT") < full.indexOf("MARCA-BIG-00"));
  assert.equal(readFileSync(await save("Baixar .md", "md"), "utf8"), full);
  await dialog2.getByRole("combobox", { name: "Por mensagem" }).selectOption("2000");
  await page.waitForFunction(() => document.querySelector('[aria-label="Prévia do Markdown"]').textContent.includes("até 2.000 caracteres"));
  const cut = await preview.textContent();
  assert.match(cut, /truncado: [\d.]+ caracteres omitidos/);
  const blocks = [...cut.split("## Conversas")[1].matchAll(/^```text\n([\s\S]*?)\n```$/gm)].map((m) => [...m[1]].length);
  assert.ok(blocks.length > 70 && blocks.every((b) => b <= 2000), `blocks ${Math.max(...blocks)}`);
  assert.match(await estimate.innerText(), /mensagens truncadas/);
  await page.setViewportSize({ width: 390, height: 800 });
  assert.ok((await page.evaluate(() => document.querySelector(".overlay").scrollWidth)) <= 390, "export dialog too wide");
  await page.setViewportSize({ width: 1280, height: 900 });
  // Without the conversations: metrics only.
  await include.uncheck();
  const plain = await preview.textContent();
  await assistant("Claude", "https://claude.ai/new", false);
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), plain);
  await dialog2.getByText(/Cole com Ctrl\+V no chat/).waitFor();
  await assistant("ChatGPT", "https://chatgpt.com/", false);
  assert.deepEqual(await page.evaluate(() => window.agentopsOpenedUrls), [
    `https://claude.ai/new?${new URLSearchParams({ q: instruction + " O relatório está no arquivo anexado." })}`,
    `https://chatgpt.com/?${new URLSearchParams({ q: instruction + " O relatório está no arquivo anexado." })}`,
    `https://claude.ai/new?${new URLSearchParams({ q: instruction + " Vou colar o relatório abaixo." })}`,
    `https://chatgpt.com/?${new URLSearchParams({ q: instruction + " Vou colar o relatório abaixo." })}`,
  ]);
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), plain);
  for (const s of spoken) assert.ok(!plain.includes(s), `export without conversations holds ${s}`);
  metrics(plain);
  assert.ok(await button("Baixar .md").isEnabled());
  await close();

  // Over the comparison, the compared days.
  await open(page, "comparar");
  await page.getByRole("button", { name: "Analisar com IA", exact: true }).first().click();
  await dialog2.getByText("Mais opções").click();
  assert.equal(await dialog2.getByRole("combobox", { name: "Período do export" }).inputValue(), "compared");
  await preview.getByText(/Dias comparados:/).waitFor();
  await close();

  // One session, from its dialog.
  await conversation(secretId);
  await button("Analisar com IA").click();
  await dialog2.getByText("Mais opções").click();
  await include.check();
  await dialog2.getByRole("group", { name: "Selecione as sessões" }).getByRole("checkbox").check();
  await estimate.waitFor();
  assert.match(await estimate.innerText(), /1 sessão com conversa, de 1 .*um arquivo \.md/s);
  await confirmBox.check();
  const one = readFileSync(await save("Baixar .md", "md"), "utf8");
  noSecrets(one, "session export");
  assert.ok(one.includes("MARCA-PROMPT") && !one.includes("MARCA-BIG") && !one.includes("fix the bug"));
  await page.keyboard.press("Escape");
  await dialog2.getByRole("button", { name: "Conversa" }).waitFor();
  await close();

  // Nothing of the conversations was stored, anywhere the page can write.
  const everything = await page.evaluate(async () => {
    const text = (v) => (v instanceof Uint8Array ? new TextDecoder().decode(v) : JSON.stringify(v));
    const out = [JSON.stringify({ ...localStorage }), JSON.stringify({ ...sessionStorage }), document.cookie, (await caches.keys()).join()];
    for (const { name } of await indexedDB.databases()) {
      const db = await new Promise((ok) => (indexedDB.open(name).onsuccess = (e) => ok(e.target.result)));
      for (const store of db.objectStoreNames) {
        const all = db.transaction(store).objectStore(store).getAll();
        for (const v of await new Promise((ok) => (all.onsuccess = () => ok(all.result)))) out.push(text(v));
      }
      db.close();
    }
    return out.join("\n");
  });
  assert.ok(everything.includes(secretId), "the storage dump does not see the state");
  for (const s of [...spoken, ...secrets.slice(0, 3), "AUTHFILEBODY", "CMDOUTPUT"]) assert.ok(!everything.includes(s), `stored: ${s}`);
  await open(page, "projetos"); // the working directories come from the saved state
  assert.deepEqual(await page.locator("table[aria-label=Projetos] tbody tr").evaluateAll((l) => l.map((r) => r.dataset.row)), [root]);
  await open(page, "ajustes");
  await page.getByRole("button", { name: "Apagar dados lembrados" }).click();
  await page.getByText("Dados locais apagados.").waitFor();
  await onlySources();
  assert.equal(await page.evaluate(() => Object.keys(localStorage).join()), "");
  await page.reload();
  await page.getByText("Nenhuma pasta selecionada.").waitFor();
  await page.waitForTimeout(300);
  await onlySources();
  assert.equal(await stored(), "");

  // An analysis without any usage record stays on the sources and says why.
  await input.setInputFiles(path.join(tmp, "empty/.codex"));
  await page.getByRole("checkbox", { name: root }).waitFor();
  await page.locator(".spinner").waitFor({ state: "detached" });
  await analyze();
  await page.getByText("Nenhum registro de uso").waitFor();
  await onlySources();

  // Two Claude accounts in one analysis (one call per source, same store).
  await page.reload();
  await select(["home/.claude-conta2", 5], ["second/.claude", 1]);
  await analyze();
  await page.getByRole("table", { name: "Indicadores" }).waitFor();
  await open(page, "consumo");
  await page.getByRole("combobox", { name: "Período" }).selectOption("all");
  const accounts = page.getByRole("table", { name: "Por conta" }).locator("tbody tr");
  assert.deepEqual((await accounts.locator("th").allInnerTexts()).sort(), ["claude/claude", "claude/claude2"]);

  assert.deepEqual(problems, []);
  // Network, before the deliberate probes below.
  const outside = requests.filter((u) => !u.startsWith(url) && !u.startsWith("blob:") && !u.startsWith("data:"));
  assert.deepEqual(outside, []);
  assert.deepEqual(external, []);
  assert.deepEqual(reached, []);
  assert.ok(served.every((r) => r.startsWith("GET ")), served.join("\n"));
  assert.ok(workers.length > 0 && workers.every((w) => w.startsWith("blob:")), `workers: ${workers}`);

  // CSP: a fetch to another origin is blocked in the page and in a blob worker
  // like ours; without the policy the same worker reaches it (control).
  const probe = (target) =>
    page.evaluate(async (target) => {
      const code = `fetch(${JSON.stringify(target)}).then(() => postMessage("reached"), () => postMessage("blocked"))`;
      const worker = await new Promise((ok) => {
        const w = new Worker(URL.createObjectURL(new Blob([code], { type: "text/javascript" })));
        w.onmessage = (e) => ok(e.data);
      });
      const main = await fetch(target).then(() => "reached", () => "blocked");
      return { main, worker };
    }, target);
  const before = problems.length;
  assert.deepEqual(await probe(otherUrl), { main: "blocked", worker: "blocked" });
  assert.deepEqual(reached, []);
  const refusals = problems.slice(before).filter((p) => p.includes("Content Security Policy"));
  assert.ok(refusals.length >= 2, `blocked by something else: ${problems.slice(before)}`);
  // Same origin, same page, without the meta tag (served, not intercepted).
  await page.goto(`${url}control-without-csp`);
  assert.deepEqual(await probe(otherUrl), { main: "reached", worker: "reached" });

  console.log(JSON.stringify({ ok: true, browser: browser.version(), analyze_ms: ms, native_totals: native.totals.tokens,
    events: native.totals.events, requests: requests.length, external: external.length }));
} finally {
  await browser.close();
  for (const s of [site, elsewhere, proxy]) s.close();
  rmSync(tmp, { recursive: true, force: true });
}
