// Which selected files to read again for the text of some sessions. The
// selection is the File objects still held in memory: a reload loses it.
import { buildRequests } from "./requests";
import type { LogFile, Source } from "./select";
import type { Limits, Provider, ReadRequest, ReadResponse, SessionRef } from "./types";

export const reselect = "Selecione a pasta de novo em Fontes.";

export interface Selection {
  sources: Source[];
  /** Roots of the analysis shown: the allowlist of the read. */
  roots: string[];
}

export type Reader = (selection: Selection, sessions: SessionRef[], limits: Limits, signal: AbortSignal) => Promise<ReadResponse>;

/**
 * The logs of a session: by name (Claude <id>.jsonl and <id>/subagents/, Codex
 * rollout-…-<id>.jsonl), else those whose first lines quote the ID.
 */
export async function sessionFiles(provider: Provider, files: LogFile[], id: string): Promise<LogFile[]> {
  const named = files.filter((f) => {
    const parts = f.rel.split("/");
    if (provider === "codex") return parts.at(-1)!.endsWith(`-${id}.jsonl`);
    return parts[1] === `${id}.jsonl` || parts[1] === id;
  });
  if (named.length) return named;
  const quoted = JSON.stringify(id);
  const found: LogFile[] = [];
  for (const f of files) {
    try {
      if ((await f.file.slice(0, 64 << 10).text()).includes(quoted)) found.push(f);
    } catch {
      // changed or unreadable since it was selected
    }
  }
  return found;
}

/** null when the selection has no file of any of the sessions. */
export async function readRequest(
  { sources, roots }: Selection,
  sessions: SessionRef[],
  limits: Limits,
): Promise<{ files: [string, File][]; request: ReadRequest } | null> {
  const wanted: Source[] = [];
  for (const source of sources) {
    const files = new Set<LogFile>();
    for (const s of sessions) {
      if (s.provider !== source.provider || s.account !== source.account) continue;
      for (const f of await sessionFiles(source.provider, source.files, s.id)) files.add(f);
    }
    if (files.size) wanted.push({ ...source, files: [...files] });
  }
  if (!wanted.length) return null;
  const { files, runs } = buildRequests(wanted, roots);
  return {
    files,
    request: {
      ...limits,
      sessions,
      projects: runs[0].projects,
      sources: runs.flatMap((r) => [
        ...(r.claude_dir ? [{ provider: "claude" as const, account: r.claude_account!, dir: r.claude_dir }] : []),
        ...(r.codex_home ? [{ provider: "codex" as const, account: r.codex_account!, dir: r.codex_home }] : []),
      ]),
    },
  };
}
