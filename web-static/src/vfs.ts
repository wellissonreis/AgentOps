// Read-only filesystem over the selected File objects, shaped like the part of
// Node's fs that Go's js/wasm runtime calls. Nothing can be written.
type Callback = (error: Error | null, value?: unknown) => void;

const fail = (code: string) => Object.assign(new Error(code), { code });

export function createFs(entries: [string, Blob & { lastModified: number }][], readSync: (b: Blob) => ArrayBuffer) {
  const files = new Map(entries);
  const dirs = new Map<string, Set<string>>([["/", new Set()]]);
  for (const path of files.keys()) {
    const parts = path.split("/").slice(1);
    let cur = "/";
    parts.forEach((part, i) => {
      dirs.get(cur)!.add(part);
      cur = `${cur === "/" ? "" : cur}/${part}`;
      if (i < parts.length - 1 && !dirs.has(cur)) dirs.set(cur, new Set());
    });
  }

  const later = (cb: Callback, error: Error | null, value?: unknown) => queueMicrotask(() => cb(error, value));

  function stat(path: string) {
    const file = files.get(path);
    const isDir = dirs.has(path);
    if (!file && !isDir) return null;
    // The inode identifies a file for the cursors: derive it from the path.
    let ino = 2166136261;
    for (let i = 0; i < path.length; i++) ino = Math.imul(ino ^ path.charCodeAt(i), 16777619) >>> 0;
    return {
      dev: 1, ino, mode: isDir ? 0o040500 : 0o100400, nlink: 1, uid: 0, gid: 0, rdev: 0,
      size: file?.size ?? 0, blksize: 4096, blocks: 0, atimeMs: 0, mtimeMs: file?.lastModified ?? 0, ctimeMs: 0,
      isDirectory: () => isDir,
    };
  }

  // ENOTDIR below a file, ENOENT otherwise, as the path canonicalization expects.
  function missing(path: string) {
    for (let p = path; p.includes("/"); ) {
      p = p.slice(0, p.lastIndexOf("/"));
      if (files.has(p)) return fail("ENOTDIR");
    }
    return fail("ENOENT");
  }

  const byPath = (path: string, cb: Callback) => {
    const s = stat(path);
    if (s) later(cb, null, s);
    else later(cb, missing(path));
  };

  interface Handle { path: string; pos: number; at: number; want: number; chunk: Uint8Array }
  const open = new Map<number, Handle>();
  let next = 100;
  let log = "";
  const readOnly = (...args: unknown[]) => later(args.at(-1) as Callback, fail("EROFS"));

  return {
    constants: { O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_TRUNC: 512, O_APPEND: 1024, O_EXCL: 128, O_NOFOLLOW: 131072, O_DIRECTORY: 65536 },
    // Only the runtime's own stdout and stderr.
    writeSync(_fd: number, buf: Uint8Array) {
      log += new TextDecoder().decode(buf);
      const end = log.lastIndexOf("\n");
      if (end >= 0) {
        console.log(log.slice(0, end));
        log = log.slice(end + 1);
      }
      return buf.length;
    },
    write(fd: number, buf: Uint8Array, offset: number, length: number, _position: number | null, cb: Callback) {
      if (fd > 2) return later(cb, fail("EROFS"));
      cb(null, this.writeSync(fd, buf.subarray(offset, offset + length)));
    },
    stat: byPath,
    lstat: byPath,
    fstat(fd: number, cb: Callback) {
      const h = open.get(fd);
      if (h) byPath(h.path, cb);
      else later(cb, fail("EBADF"));
    },
    open(path: string, flags: number, _mode: number, cb: Callback) {
      if (flags & (1 | 2 | 64 | 512)) return later(cb, fail("EROFS"));
      if (!stat(path)) return later(cb, missing(path));
      open.set(next, { path, pos: 0, at: -1, want: 0, chunk: new Uint8Array() });
      later(cb, null, next++);
    },
    close(fd: number, cb: Callback) {
      open.delete(fd);
      later(cb, null);
    },
    readdir(path: string, cb: Callback) {
      const d = dirs.get(path);
      if (d) later(cb, null, [...d]);
      else later(cb, files.has(path) ? fail("ENOTDIR") : missing(path));
    },
    readlink: (_path: string, cb: Callback) => later(cb, fail("EINVAL")),
    mkdir: readOnly, rmdir: readOnly, unlink: readOnly, rename: readOnly, truncate: readOnly, ftruncate: readOnly,
    chmod: readOnly, fchmod: readOnly, chown: readOnly, fchown: readOnly, lchown: readOnly, utimes: readOnly,
    link: readOnly, symlink: readOnly, fsync: (_fd: number, cb: Callback) => later(cb, null),
    read(fd: number, buf: Uint8Array, offset: number, length: number, position: number | null, cb: Callback) {
      const h = open.get(fd);
      const file = h && files.get(h.path);
      if (!h || !file) return later(cb, fail("EBADF"));
      const pos = position ?? h.pos;
      if (pos >= file.size) return later(cb, null, 0);
      try {
        if (h.at < 0 || pos < h.at || pos >= h.at + h.chunk.length) {
          // Read ahead grows only for sequential reads, so a small check stays cheap.
          h.want = h.at >= 0 && pos === h.at + h.chunk.length ? Math.min(h.want * 4, 4 << 20) : 64 << 10;
          h.chunk = new Uint8Array(readSync(file.slice(pos, pos + h.want)));
          h.at = pos;
        }
        const part = h.chunk.subarray(pos - h.at, pos - h.at + length);
        buf.set(part, offset);
        if (position === null) h.pos += part.length;
        later(cb, null, part.length);
      } catch {
        later(cb, fail("EIO")); // the file changed after it was selected
      }
    },
  };
}
