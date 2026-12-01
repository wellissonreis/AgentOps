// Headless Chromium measurement. usage: node run.mjs <site dir> <data dir> <native.json> <out.json>
// Env: PLAYWRIGHT_CORE (module dir), CHROME (headless shell), RUNS (default 1).
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import http from 'node:http';
import { isDeepStrictEqual } from 'node:util';
import { createRequire } from 'node:module';

const [, , site, data, nativeFile, outFile] = process.argv;
const { chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_CORE);
const native = JSON.parse(fs.readFileSync(nativeFile, 'utf8'));
const request = JSON.parse(fs.readFileSync(path.join(data, 'request.json'), 'utf8'));
const types = { '.html': 'text/html', '.js': 'text/javascript', '.wasm': 'application/wasm' };
const server = http.createServer((q, r) => {
  const file = path.join(site, path.basename(q.url === '/' ? 'index.html' : q.url));
  if (q.method !== 'GET' || !fs.existsSync(file)) { r.writeHead(404); return r.end(); }
  r.writeHead(200, { 'content-type': types[path.extname(file)] });
  fs.createReadStream(file).pipe(r);
});
await new Promise(ok => server.listen(0, '127.0.0.1', ok));
const url = `http://127.0.0.1:${server.address().port}/`;

// Memory of every browser process: summed PSS (shared pages counted once) and
// summed RSS (a ceiling), sampled from /proc.
function memory(profile) {
  const procs = new Map();
  for (const pid of fs.readdirSync('/proc')) {
    if (!/^\d+$/.test(pid)) continue;
    try {
      const stat = fs.readFileSync(`/proc/${pid}/stat`, 'utf8');
      procs.set(pid, { parent: stat.slice(stat.lastIndexOf(')') + 4).split(' ')[0],
        args: fs.readFileSync(`/proc/${pid}/cmdline`, 'utf8') });
    } catch {}
  }
  const ids = new Set([...procs].filter(([, p]) => p.args.includes(profile)).map(([id]) => id));
  for (let grew = true; grew;) {
    grew = false;
    for (const [id, p] of procs) if (!ids.has(id) && ids.has(p.parent)) { ids.add(id); grew = true; }
  }
  let pss = 0, rss = 0;
  for (const id of ids) {
    try {
      const roll = fs.readFileSync(`/proc/${id}/smaps_rollup`, 'utf8');
      pss += Number(/^Pss:\s+(\d+)/m.exec(roll)[1]) * 1024;
      rss += Number(/^Rss:\s+(\d+)/m.exec(roll)[1]) * 1024;
    } catch {}
  }
  return { pss, rss };
}

// Holds back 3 whole files and the second half of 2 files per provider.
function partial() {
  const held = [], cut = [];
  for (const dir of ['claude/projects', 'codex/sessions']) {
    const all = fs.readdirSync(path.join(data, dir), { recursive: true }).filter(f => f.endsWith('.jsonl'))
      .map(f => path.join(data, dir, f)).sort((a, b) => fs.statSync(b).size - fs.statSync(a).size || a.localeCompare(b));
    for (const f of all.slice(2, 5)) { fs.renameSync(f, f + '.held'); held.push(f); }
    for (const f of all.slice(0, 2)) {
      const b = fs.readFileSync(f);
      cut.push([f, b]);
      fs.writeFileSync(f, b.subarray(0, b.length >> 1));
    }
  }
  return () => {
    for (const f of held) fs.renameSync(f + '.held', f);
    for (const [f, b] of cut) fs.writeFileSync(f, b);
  };
}

let version = '';
async function session(steps) {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'agentops-perf-profile-'));
  const ctx = await chromium.launchPersistentContext(profile, { executablePath: process.env.CHROME, headless: true });
  const external = [];
  await ctx.route('**/*', r => r.request().url().startsWith(url) ? r.continue() : (external.push(r.request().url()), r.abort()));
  version = ctx.browser()?.version() ?? version;
  const results = [];
  try {
    for (const step of steps) {
      step.before?.();
      const page = await ctx.newPage(); // a new page each time, as a later visit
      page.on('console', m => console.error('console:', m.text().slice(0, 300)));
      await page.goto(url);
      await page.setInputFiles('#claude', path.join(data, 'claude/projects'), { timeout: 120000 });
      await page.setInputFiles('#codex', path.join(data, 'codex/sessions'), { timeout: 120000 });
      const peak = { pss: 0, rss: 0 };
      const sample = () => { const m = memory(profile); peak.pss = Math.max(peak.pss, m.pss); peak.rss = Math.max(peak.rss, m.rss); };
      sample();
      const timer = setInterval(sample, 100);
      const r = await page.evaluate(o => window.run(o), { request, stateKey: 'perf' });
      clearInterval(timer);
      await page.close();
      const { report, ...rest } = r;
      results.push({ step: step.name, policy: request.projects[0].content_policy, ...rest, peak, totals: report.totals,
        matches_native: step.partial ? null : isDeepStrictEqual(report, native) });
      console.log(step.name, JSON.stringify({ ms: r.ms, state_MB: +(r.state_bytes / 1e6).toFixed(1),
        pss_peak_MB: Math.round(peak.pss / 1e6), rss_peak_MB: Math.round(peak.rss / 1e6), wasm_MB: Math.round(r.wasm_mem / 1e6),
        read_MB: Math.round(r.read / 1e6), events: report.totals.events, matches_native: results.at(-1).matches_native,
        errors: r.errors.length }));
    }
  } finally {
    await ctx.close();
    fs.rmSync(profile, { recursive: true, force: true });
    if (external.length) console.error('external requests blocked:', external.length);
  }
  return results;
}

const runs = [];
try {
  for (let i = 0; i < Number(process.env.RUNS || 1); i++) {
    runs.push(await session([{ name: 'full' }, { name: 'unchanged' }]));
    // Incremental: first the partial copy, then everything.
    let undo;
    const whole = () => { undo?.(); undo = null; };
    try {
      runs.at(-1).push(...await session([
        { name: 'partial', partial: true, before: () => { undo = partial(); } },
        { name: 'incremental', before: whole },
      ]));
    } finally { whole(); }
  }
} finally {
  fs.writeFileSync(outFile, JSON.stringify({ browser: version, cpus: os.cpus().length, runs }, null, 1));
  server.close();
}
console.log('chromium', version, 'cpus', os.cpus().length, 'out', outFile);
