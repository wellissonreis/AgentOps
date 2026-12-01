// Each agentopsRun takes one Claude and one Codex directory and accumulates over
// the same store. Mounts, call order and allowlist depend only on what was
// selected, never on the order of selection: a saved state is reused only under
// the same allowlist, and its read cursors are keyed by the mounted paths.
import { isWindowsPath, rootContains, rootKey } from "./rootPaths";
import type { Source } from "./select";
import type { Provider, Request, Response, Result } from "./types";

export const slug = "browser";
export const accountPattern = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;

const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/** Drops roots inside another one: same authorization, and a new subfolder keeps the allowlist. */
const outermost = (roots: string[]) => {
  const unique = new Map<string, string>();
  for (const r of roots.map((raw) => isWindowsPath(raw) ? raw : rootKey(raw)).sort()) {
    if (!unique.has(rootKey(r))) unique.set(rootKey(r), r);
  }
  const all = [...unique.values()];
  return all.filter((r) => !all.some((o) => o !== r && rootContains(o, r)));
};

export function buildRequests(sources: Source[], roots: string[]) {
  const sorted = [...sources].sort((a, b) => compare(`${a.provider}/${a.account}`, `${b.provider}/${b.account}`));
  const allowed = new Map<string, { provider: Provider; account: string }>();
  for (const s of sorted) allowed.set(`${s.provider}/${s.account}`, { provider: s.provider, account: s.account });
  const projects: Request["projects"] = [{ slug, roots: outermost(roots), content_policy: "metadata", sources: [...allowed.values()] }];

  const files: [string, File][] = [];
  const runs: Request[] = [];
  const mounts = new Map<string, number>();
  const seen = { claude: 0, codex: 0 };
  for (const s of sorted) {
    const name = `${s.provider}-${s.account}`;
    const n = (mounts.get(name) ?? 0) + 1;
    mounts.set(name, n);
    const mount = `/agentops-src/${name}${n > 1 ? `~${n}` : ""}`; // "~" is not valid in an account
    const sub = s.provider === "claude" ? "projects" : "sessions";
    for (const f of s.files) files.push([`${mount}/${sub}/${f.rel}`, f.file]);
    const run = (runs[seen[s.provider]++] ??= { projects });
    if (s.provider === "claude") Object.assign(run, { claude_dir: mount, claude_account: s.account });
    else Object.assign(run, { codex_home: mount, codex_account: s.account });
  }
  // The detail covers everything stored: only the last run needs to send it.
  if (runs.length) runs[runs.length - 1] = { ...runs[runs.length - 1], include_detail: true };
  return { files, runs };
}

export function toResult(runs: Request[], responses: Response[], roots: string[]): Result {
  const report = responses.at(-1)?.reports[slug];
  const detail = responses.at(-1)?.detail;
  if (!report || !detail) throw new Error("o núcleo não devolveu um relatório");
  const accounts = (i: number) => ({ claude: runs[i].claude_account, codex: runs[i].codex_account });
  return {
    report,
    detail,
    roots,
    runs: responses.flatMap((r, i) =>
      (["claude", "codex"] as const).flatMap((provider) => {
        const account = accounts(i)[provider];
        return account ? [{ provider, account, summary: r[provider] ?? {} }] : [];
      }),
    ),
    // The core prefixes each error with the provider.
    errors: responses.flatMap((r, i) => (r.errors ?? []).map((e) => `${accounts(i)[e.startsWith("codex:") ? "codex" : "claude"]}: ${e}`)),
  };
}
