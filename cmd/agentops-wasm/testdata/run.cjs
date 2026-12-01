// Test harness: runs the steps of a script against one instance of the WASM
// entrypoint, with the real filesystem of Node.
// usage: node run.cjs wasm_exec.js app.wasm script.json out.json
const fs = require('fs'), path = require('path');
globalThis.fs = fs;
globalThis.path = path;
const [exec, wasm, script, out] = process.argv.slice(2).map(p => path.resolve(p));
require(exec);
(async () => {
  const { home, steps } = JSON.parse(fs.readFileSync(script, 'utf8'));
  const go = new Go();
  go.env = { HOME: home };
  const { instance } = await WebAssembly.instantiate(fs.readFileSync(wasm), go.importObject);
  go.run(instance).then(() => { console.error('wasm exited'); process.exit(1); });
  const call = (f, ...args) => new Promise((resolve, reject) =>
    f(...args, (error, result) => error ? reject(new Error(error)) : resolve(result)));
  const results = [];
  for (const step of steps) {
    for (const [file, text] of Object.entries(step.files || {})) {
      fs.mkdirSync(path.dirname(file), { recursive: true });
      fs.writeFileSync(file, text);
    }
    if (step.read) {
      results.push(JSON.parse(await call(agentopsReadSession, JSON.stringify(step.read))));
      continue;
    }
    if (step.reload) {
      const state = await call(agentopsSaveState);
      if (!state) throw new Error('no state to save');
      await call(agentopsLoadState, state);
    }
    // Every other step passes the optional progress callback: both forms of the
    // API must give the native result.
    const seen = [];
    const run = (request, done) => results.length % 2
      ? agentopsRun(request, done)
      : agentopsRun(request, done, p => seen.push(JSON.parse(p)));
    results.push(JSON.parse(await call(run, JSON.stringify(step.request))));
    const last = seen.at(-1);
    if (results.length % 2 && !(last && last.source === 'report' && last.files_done === last.files_total &&
      last.files_total > 0 && last.bytes_done === last.bytes_total))
      throw new Error('progress: ' + JSON.stringify(last));
  }
  fs.writeFileSync(out, JSON.stringify(results));
  process.exit(0);
})().catch(e => { console.error(String(e)); process.exit(1); });
