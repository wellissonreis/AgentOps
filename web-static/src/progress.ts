// Progress of the reading and of the analysis. The core reports each run on its
// own; the page shows one count over everything that was selected.
import type { Request } from "./types";

export interface Counts {
  filesDone: number;
  filesTotal: number;
  bytesDone: number;
  bytesTotal: number;
}

export interface Progress extends Counts {
  /** "core" until the importers start; "report" is the aggregation. */
  phase: "core" | "claude" | "codex" | "report";
  account?: string;
}

/** What agentopsRun hands to its progress callback. */
export interface CoreProgress {
  source: "claude" | "codex" | "report";
  files_done: number;
  files_total: number;
  bytes_done: number;
  bytes_total: number;
}

/**
 * Maps the progress of each run onto the whole selection. Files the core leaves
 * out (projects not checked) count as done as soon as their run starts.
 */
export function overall(files: [string, { size: number }][], runs: Request[]) {
  const sum = (mounts: (string | undefined)[]) => {
    let count = 0;
    let bytes = 0;
    for (const [path, file] of files) {
      if (!mounts.some((m) => m && path.startsWith(`${m}/`))) continue;
      count++;
      bytes += file.size;
    }
    return { count, bytes };
  };
  const per = runs.map((r) => sum([r.claude_dir, r.codex_home]));
  const filesTotal = files.length;
  const bytesTotal = files.reduce((n, [, f]) => n + f.size, 0);
  return (run: number, p?: CoreProgress): Progress => {
    let filesDone = 0;
    let bytesDone = 0;
    for (let i = 0; i < run; i++) {
      filesDone += per[i].count;
      bytesDone += per[i].bytes;
    }
    if (p && per[run]) {
      filesDone += Math.max(0, per[run].count - p.files_total + p.files_done);
      bytesDone += Math.max(0, per[run].bytes - p.bytes_total + p.bytes_done);
    }
    const phase = p?.source ?? "core";
    const account = phase === "claude" ? runs[run]?.claude_account : phase === "codex" ? runs[run]?.codex_account : undefined;
    return { phase, account, filesDone: Math.min(filesDone, filesTotal), filesTotal, bytesDone: Math.min(bytesDone, bytesTotal), bytesTotal };
  };
}

/** Whole percent, rounded down; 100 only when finished. */
export function percent(c: Counts, finished = false) {
  if (finished) return 100;
  const ratio = c.bytesTotal ? c.bytesDone / c.bytesTotal : c.filesTotal ? c.filesDone / c.filesTotal : 0;
  return Math.min(99, Math.floor(ratio * 100));
}

/** Seconds left at the rate seen since the first sample; null while unknown. */
export function remaining(first: { at: number; bytes: number }, now: number, c: Counts): number | null {
  const elapsed = (now - first.at) / 1000;
  const read = c.bytesDone - first.bytes;
  if (elapsed < 2 || read <= 0 || c.bytesDone >= c.bytesTotal) return null;
  return Math.ceil(((c.bytesTotal - c.bytesDone) * elapsed) / read);
}

export const megabytes = (bytes: number) => (bytes / 1e6).toLocaleString("pt-BR", { maximumFractionDigits: 1 });

export const duration = (seconds: number) => (seconds < 60 ? `${seconds} s` : `${Math.floor(seconds / 60)} min ${seconds % 60} s`);

/** Above this the page warns before analyzing (see docs/web-static.md). */
export const largeSelection = 1e9;
