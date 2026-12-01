// Harness worker: a read-only filesystem over the selected File objects, shaped
// like the Node subset that Go's js/wasm runtime calls, and the WASM import.
// The state functions are used only when the build offers them.
const files = new Map(), dirs = new Map([['/', new Set()]]), fds = new Map();
const reader = new FileReaderSync(), CHUNK = 4 << 20;
let nextFd = 100, bytesRead = 0;
function add(path, file) {
  files.set(path, file);
  const parts = path.split('/').slice(1);
  let cur = '/';
  for (let i = 0; i < parts.length; i++) {
    dirs.get(cur).add(parts[i]);
    cur = (cur === '/' ? '' : cur) + '/' + parts[i];
    if (i < parts.length - 1 && !dirs.has(cur)) dirs.set(cur, new Set());
  }
}
const err = code => Object.assign(new Error(code), { code });
function stat(path) {
  const f = files.get(path), d = dirs.has(path);
  if (!f && !d) return null;
  let h = 2166136261; // identity derived from the path: stable across page loads
  for (let i = 0; i < path.length; i++) h = Math.imul(h ^ path.charCodeAt(i), 16777619) >>> 0;
  return { dev: 1, ino: h, mode: d ? 0o040500 : 0o100400, nlink: 1, uid: 0, gid: 0, rdev: 0, size: f ? f.size : 0,
    blksize: 4096, blocks: 0, atimeMs: 0, mtimeMs: f ? f.lastModified : 0, ctimeMs: 0, isDirectory: () => d };
}
const later = (cb, ...a) => queueMicrotask(() => cb(...a));
const byPath = (p, cb) => { const s = stat(p); s ? later(cb, null, s) : later(cb, err('ENOENT')); };
let logLine = '';
globalThis.fs = {
  constants: { O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_TRUNC: 512, O_APPEND: 1024, O_EXCL: 128, O_DIRECTORY: 65536 },
  writeSync(_, buf) {
    logLine += new TextDecoder().decode(buf);
    const n = logLine.lastIndexOf('\n');
    if (n >= 0) { console.log(logLine.slice(0, n)); logLine = logLine.slice(n + 1); }
    return buf.length;
  },
  write(fd, buf, off, len, pos, cb) { cb(null, this.writeSync(fd, buf.subarray(off, off + len))); },
  stat: byPath, lstat: byPath,
  fstat(fd, cb) { byPath(fds.get(fd).path, cb); },
  readlink(p, cb) { later(cb, err('EINVAL')); },
  open(path, flags, mode, cb) {
    if (flags & 3) return later(cb, err('EROFS'));
    if (!stat(path)) return later(cb, err('ENOENT'));
    fds.set(nextFd, { path, pos: 0, at: -1, chunk: null });
    later(cb, null, nextFd++);
  },
  close(fd, cb) { fds.delete(fd); later(cb, null); },
  readdir(path, cb) { dirs.has(path) ? later(cb, null, [...dirs.get(path)]) : later(cb, err('ENOTDIR')); },
  read(fd, buf, off, len, position, cb) {
    const h = fds.get(fd), f = files.get(h.path);
    const pos = position === null ? h.pos : position;
    try {
      if (pos >= f.size) return later(cb, null, 0);
      // read-ahead grows only for sequential reads, so a cursor check stays cheap
      if (h.at < 0 || pos < h.at || pos >= h.at + h.chunk.length) {
        h.size = h.at >= 0 && pos === h.at + h.chunk.length ? Math.min(h.size * 4, CHUNK) : 65536;
        h.chunk = new Uint8Array(reader.readAsArrayBuffer(f.slice(pos, pos + h.size)));
        h.at = pos;
        bytesRead += h.chunk.length;
      }
      const part = h.chunk.subarray(pos - h.at, pos - h.at + len);
      buf.set(part, off);
      if (position === null) h.pos += part.length;
      later(cb, null, part.length);
    } catch (e) { later(cb, err('EIO')); }
  },
};
importScripts('wasm_exec.js');

function idb(mode, op) {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open('perf', 1);
    open.onupgradeneeded = () => open.result.createObjectStore('state');
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const tx = open.result.transaction('state', mode), req = op(tx.objectStore('state'));
      tx.oncomplete = () => { open.result.close(); resolve(req.result); };
      tx.onerror = () => reject(tx.error);
    };
  });
}
const call = (name, ...args) => new Promise((resolve, reject) =>
  globalThis[name](...args, (error, result) => error ? reject(new Error(error)) : resolve(result)));

onmessage = async ({ data }) => {
  try {
    for (const [p, f] of data.files) add(p, f);
    const ms = {}, start = performance.now();
    let mark = start;
    const lap = name => { const now = performance.now(); ms[name] = Math.round(now - mark); mark = now; };
    const go = new Go();
    go.env = { HOME: '/home/browser' };
    const { instance } = await WebAssembly.instantiateStreaming(fetch('agentops.wasm'), go.importObject);
    go.run(instance).then(() => postMessage({ error: 'wasm exited (see console)' }));
    lap('load');
    const persists = typeof globalThis.agentopsSaveState === 'function';
    let saved;
    if (persists) {
      saved = await idb('readonly', s => s.get(data.stateKey));
      if (saved) await call('agentopsLoadState', saved);
      lap('restore');
    }
    const request = JSON.stringify({ ...data.request, claude_dir: '/sel/claude', claude_account: 'claude2',
      codex_home: '/sel/codex', codex_account: 'codex' });
    const res = JSON.parse(await call('agentopsRun', request));
    lap('import');
    let stateBytes = 0;
    if (persists) {
      const state = await call('agentopsSaveState'); // null: nothing changed
      stateBytes = (state || saved).length;
      if (state) await idb('readwrite', s => s.put(state, data.stateKey));
      lap('save');
    }
    ms.total = Math.round(performance.now() - start);
    // The same worker imports again, as a page kept open would.
    await call('agentopsRun', request);
    lap('again');
    postMessage({ ms, state_bytes: stateBytes, wasm_mem: instance.exports.mem.buffer.byteLength, read: bytesRead,
      claude: res.claude, codex: res.codex, errors: res.errors || [], report: res.reports[data.request.projects[0].slug] });
  } catch (e) { postMessage({ error: String(e && e.stack || e) }); }
};
