import "fake-indexeddb/auto";
import { describe, expect, it } from "vitest";
import { overall, percent, remaining } from "./progress";
import { buildRequests, toResult } from "./requests";
import { detectRoots } from "./roots";
import type { Source } from "./select";
import { load, loadState, save, wipe } from "./storage";
import type { Result } from "./types";
import { createFs } from "./vfs";

const source = (provider: "claude" | "codex", account: string, rel: string, ...lines: object[]): Source => ({
  provider, account, label: "", files: [{ rel, file: new File([lines.map((l) => JSON.stringify(l) + "\n").join("")], "f") }],
});

describe("roots", () => {
  it("suggests the recorded folders, preferring the Claude project folder", async () => {
    const found = await detectRoots([
      source("claude", "claude", "-h-u-my-app/s.jsonl", { type: "summary" }, { cwd: "/h/u/my_app/sub" }),
      source("codex", "codex", "2026/11/20/rollout-a.jsonl", { type: "session_meta", payload: { cwd: "/h/u/other" } }),
      source("codex", "codex", "2026/11/20/rollout-b.jsonl", { type: "session_meta", payload: { cwd: "C:\\u\\app" } }),
    ]);
    expect(found).toEqual({ roots: ["/h/u/my_app", "/h/u/other", "C:\\u\\app"], unsupported: [] });
  });
});

describe("requests", () => {
  const sources = [source("codex", "codex", "2026/rollout-a.jsonl"), source("claude", "b", "-r/s.jsonl"), source("claude", "a", "-r/s.jsonl")];

  it("mounts each source apart, pairing one Claude and one Codex per call", () => {
    const { files, runs } = buildRequests(sources, ["/r"]);
    expect(files.map((f) => f[0])).toEqual([
      "/agentops-src/claude-a/projects/-r/s.jsonl",
      "/agentops-src/claude-b/projects/-r/s.jsonl",
      "/agentops-src/codex-codex/sessions/2026/rollout-a.jsonl",
    ]);
    expect(runs).toHaveLength(2);
    expect(runs[0]).toMatchObject({ claude_account: "a", codex_account: "codex" });
    expect(runs[1]).toMatchObject({ claude_account: "b" });
    expect(runs[0].projects).toEqual(runs[1].projects); // otherwise the core empties its store
    expect(runs[0].projects[0].content_policy).toBe("metadata");
  });

  it("does not depend on the order of selection, and drops nested roots", () => {
    const again = buildRequests([...sources].reverse(), ["/r/sub", "/r-x", "/r/"]);
    expect(again.runs).toEqual(buildRequests(sources, ["/r", "/r-x"]).runs);
    expect(again.runs[0].projects[0].roots).toEqual(["/r", "/r-x"]);
  });

  it("groups Windows paths by component and case", () => {
    const result = buildRequests(sources, ["C:\\Users\\X\\repos\\app", "c:/users/x/repos/APP/sub", "C:/Users/X/repos/app2"]);
    expect(result.runs[0].projects[0].roots).toHaveLength(2);
  });

  it("names the account of each summary and error", () => {
    const { runs } = buildRequests(sources, ["/r"]);
    const reports = { browser: {} as Result["report"] };
    const detail = {} as Result["detail"];
    const result = toResult(runs, [{ reports, errors: ["codex: boom"] }, { reports, detail, errors: ["claude: bang"] }], ["/r"]);
    expect([result.detail, result.roots]).toEqual([detail, ["/r"]]);
    expect(runs.map((r) => !!r.include_detail)).toEqual([false, true]); // only the last run sends it
    expect(result.runs.map((r) => `${r.provider}/${r.account}`)).toEqual(["claude/a", "codex/codex", "claude/b"]);
    expect(result.errors).toEqual(["codex: codex: boom", "b: claude: bang"]);
  });
});

describe("read-only filesystem", () => {
  const fs = createFs([["/m/projects/s.jsonl", Object.assign(new Blob(["abc"]), { lastModified: 0 })]], () => new ArrayBuffer(0));
  const call = (run: (cb: (e: (Error & { code?: string }) | null, v?: unknown) => void) => void) =>
    new Promise<{ code?: string; value?: unknown }>((ok) => run((e, value) => ok({ code: e?.code, value })));

  it("reports ENOENT, ENOTDIR and refuses writes", async () => {
    expect((await call((cb) => fs.lstat("/home/u/repo", cb))).code).toBe("ENOENT");
    expect((await call((cb) => fs.stat("/m/projects/s.jsonl/x", cb))).code).toBe("ENOTDIR");
    expect((await call((cb) => fs.open("/m/projects/s.jsonl", 1, 0, cb))).code).toBe("EROFS");
    expect((await call((cb) => fs.unlink("/m/projects/s.jsonl", cb))).code).toBe("EROFS");
    expect((await call((cb) => fs.readdir("/m", cb))).value).toEqual(["projects"]);
  });
});

describe("local data", () => {
  it("saves only on request and wipes", async () => {
    expect(await load()).toBeUndefined();
    await save({ errors: [] } as unknown as Result, new Uint8Array([7]));
    await save({ errors: [] } as unknown as Result, null);
    expect(Array.from((await loadState())!)).toEqual([7]);
    expect((await load())?.result.errors).toEqual([]);
    await wipe();
    expect(await load()).toBeUndefined();
    expect(await loadState()).toBeUndefined();
  });
});

describe("progress", () => {
  const files: [string, { size: number }][] = [["/m/a/x", { size: 100 }], ["/m/a/skipped", { size: 300 }], ["/m/b/y", { size: 600 }]];
  const total = overall(files, [{ projects: [], claude_dir: "/m/a", claude_account: "one" }, { projects: [], codex_home: "/m/b", codex_account: "two" }]);

  it("counts over every run, with the files the core leaves out as done", () => {
    expect(total(0)).toMatchObject({ phase: "core", filesDone: 0, filesTotal: 3, bytesDone: 0, bytesTotal: 1000 });
    expect(total(0, { source: "claude", files_done: 0, files_total: 1, bytes_done: 0, bytes_total: 100 })).toMatchObject({ account: "one", filesDone: 1, bytesDone: 300 });
    expect(total(1, { source: "codex", files_done: 0, files_total: 1, bytes_done: 300, bytes_total: 600 })).toMatchObject({ account: "two", filesDone: 2, bytesDone: 700 });
  });

  it("reaches 100% only when finished and estimates from the rate seen", () => {
    const all = { filesDone: 3, filesTotal: 3, bytesDone: 1000, bytesTotal: 1000 };
    expect(percent(all)).toBe(99);
    expect(percent(all, true)).toBe(100);
    const half = { ...all, bytesDone: 600 };
    expect(remaining({ at: 0, bytes: 200 }, 1000, half)).toBeNull();
    expect(remaining({ at: 0, bytes: 200 }, 4000, half)).toBe(4);
  });
});
