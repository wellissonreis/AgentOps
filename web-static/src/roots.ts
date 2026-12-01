// Suggests the allowlist: the working directories recorded in the logs. Only the
// head of each file is read, and only "cwd" is taken from it. The parsers in
// WASM still authorize every record against the chosen roots.
import type { Counts } from "./progress";
import type { Source } from "./select";
import type { Provider } from "./types";

const encode = (path: string) => path.replace(/[^A-Za-z0-9]/gu, "-");

function cwdOf(provider: Provider, line: string): string | undefined {
  try {
    const r = JSON.parse(line);
    const cwd = provider === "codex" ? r?.payload?.cwd : r?.cwd;
    return typeof cwd === "string" && cwd ? cwd : undefined;
  } catch {
    return undefined;
  }
}

async function firstCwd(provider: Provider, file: File): Promise<string | undefined> {
  // The Codex session_meta line carries the instructions and can be long.
  for (const size of [64 << 10, 1 << 20, 8 << 20]) {
    const lines = (await file.slice(0, size).text()).split("\n");
    if (size < file.size) lines.pop(); // cut line
    for (const line of lines) {
      const cwd = cwdOf(provider, line);
      if (cwd) return cwd;
    }
    if (size >= file.size) break;
  }
  return undefined;
}

/** Claude names the project folder after its root: prefer that ancestor. */
function claudeRoot(cwd: string, dir: string): string {
  const windows = isWindows(cwd);
  for (let p = cwd; p.length > 1;) {
    if (windows ? encode(p).toLowerCase() === dir.toLowerCase() : encode(p) === dir) return p;
    const end = Math.max(p.lastIndexOf("/"), windows ? p.lastIndexOf("\\") : -1);
    if (end <= 0) break;
    p = p.slice(0, end);
  }
  return cwd;
}

// The core refuses roots as broad as a home directory or above.
const isWindows = (p: string) => /^[a-z]:[\\/]/i.test(p) || /^[\\/]{2}[^\\/]+[\\/][^\\/]+/.test(p);
const tooBroad = (p: string) => {
  if (!isWindows(p)) return p === "/" || p === "/home" || p === "/Users";
  const s = p.replace(/\\/g, "/").toLowerCase();
  const rest = s.startsWith("//") ? s.slice(2).split("/").slice(2) : s.slice(3).split("/");
  const parts = rest.filter(Boolean).filter((part) => part !== ".");
  return parts.length === 0 || (parts[0] === "users" && parts.length <= 2);
};

export async function detectRoots(
  sources: Source[],
  progress?: (c: Counts) => void,
): Promise<{ roots: string[]; unsupported: string[] }> {
  const all = sources.flatMap((s) => s.files);
  const counts = { filesDone: 0, filesTotal: all.length, bytesDone: 0, bytesTotal: all.reduce((n, f) => n + f.file.size, 0) };
  progress?.({ ...counts });
  const roots = new Set<string>();
  const unsupported = new Set<string>();
  for (const s of sources) {
    for (const { rel, file } of s.files) {
      progress?.({ ...counts });
      counts.filesDone++;
      counts.bytesDone += file.size;
      let cwd: string | undefined;
      try {
        cwd = await firstCwd(s.provider, file);
      } catch {
        continue; // changed or unreadable: the import reports it
      }
      if (!cwd) continue;
      if (s.provider === "claude") cwd = claudeRoot(cwd, rel.split("/")[0]);
      if ((!cwd.startsWith("/") && !isWindows(cwd)) || cwd.split(/[\\/]/).includes("..")) unsupported.add(cwd);
      else if (!tooBroad(cwd)) roots.add(cwd);
    }
  }
  return { roots: [...roots].sort(), unsupported: [...unsupported].sort() };
}
