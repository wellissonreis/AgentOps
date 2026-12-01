// Turns a folder selection (input or directory handle) into sources.
import { classify, type Match } from "./paths";
import type { Provider } from "./types";

export interface LogFile {
  rel: string;
  file: File;
}

export interface Source {
  provider: Provider;
  account: string;
  label: string;
  files: LogFile[];
}

export interface Picked extends Match {
  file: File;
}

export function fromInput(files: Iterable<File>): Picked[] {
  const out: Picked[] = [];
  for (const file of files) {
    const match = classify(file.webkitRelativePath || file.name);
    if (match) out.push({ ...match, file });
  }
  return out;
}

interface DirHandle {
  kind: "directory";
  name: string;
  values(): AsyncIterable<DirHandle | { kind: "file"; name: string; getFile(): Promise<File> }>;
}

/** Walks a directory handle; getFile is called for expected log files only. */
export async function fromHandle(root: DirHandle): Promise<Picked[]> {
  const out: Picked[] = [];
  async function walk(dir: DirHandle, prefix: string, depth: number) {
    const entries = [];
    for await (const e of dir.values()) entries.push(e);
    // A config folder (~/.claude, ~/.codex): nothing but its log folder is entered.
    const logs = entries.filter((e) => e.kind === "directory" && (e.name === "projects" || e.name === "sessions"));
    for (const e of logs.length ? logs : entries) {
      const path = `${prefix}/${e.name}`;
      if (e.kind === "directory") {
        if (depth < 7) await walk(e, path, depth + 1);
        continue;
      }
      const match = classify(path);
      if (match) out.push({ ...match, file: await e.getFile() });
    }
  }
  await walk(root, root.name, 0);
  return out;
}

function defaultAccount(provider: Provider, group: string, taken: Source[]): string {
  const folder = group.split("/").at(-1) ?? "";
  let base: string = provider;
  if (provider === "claude" && folder === ".claude-conta2") base = "claude2";
  let account = base;
  for (let n = 2; taken.some((s) => s.provider === provider && s.account === account); n++) account = `${base}-${n}`;
  return account;
}

const identity = (provider: Provider, rel: string, f: File) => `${provider}:${rel}:${f.size}:${f.lastModified}`;

/** Appends the picked files, skipping the ones already selected (never counted twice). */
export function addSources(current: Source[], picked: Picked[]): { sources: Source[]; added: number; repeated: number } {
  const seen = new Set(current.flatMap((s) => s.files.map((f) => identity(s.provider, f.rel, f.file))));
  const sources = [...current];
  const groups = new Map<string, Source>();
  let added = 0;
  let repeated = 0;
  for (const p of picked) {
    const id = identity(p.provider, p.rel, p.file);
    if (seen.has(id)) {
      repeated++;
      continue;
    }
    seen.add(id);
    const key = `${p.provider}:${p.group}`;
    let s = groups.get(key);
    if (!s) {
      s = { provider: p.provider, account: defaultAccount(p.provider, p.group, sources), label: p.group || "(pasta escolhida)", files: [] };
      groups.set(key, s);
      sources.push(s);
    }
    s.files.push({ rel: p.rel, file: p.file });
    added++;
  }
  return { sources, added, repeated };
}
