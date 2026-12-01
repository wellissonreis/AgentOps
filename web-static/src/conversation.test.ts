import { describe, expect, it } from "vitest";
import { readRequest, sessionFiles } from "./conversation";
import type { Source } from "./select";

// SYNTHETIC files; jsdom lacks Blob.text(), so it is given here.
const file = (rel: string, head = "") => {
  const f = new File([head], rel.split("/").at(-1)!);
  Object.defineProperty(f, "slice", { value: () => ({ text: async () => head }) });
  return { rel, file: f };
};
const claude: Source = {
  provider: "claude",
  account: "claude2",
  label: ".claude",
  files: [
    file("-r-app/aaa.jsonl"),
    file("-r-app/aaa/subagents/agent-1.jsonl"),
    file("-r-app/bbb.jsonl"),
    file("-r-app/other-name.jsonl", '{"sessionId":"ccc"}'),
    file("-r-app/other-name/subagents/agent-2.jsonl", '{"sessionId":"ccc"}'),
  ],
};
const codex: Source = {
  provider: "codex",
  account: "codex",
  label: ".codex",
  files: [file("2026/01/01/rollout-2026-01-01T10-00-00-ddd.jsonl"), file("2026/01/01/rollout-x-eee.jsonl")],
};
const selection = { sources: [claude, codex], roots: ["/r/app"] };
const limits = { message_bytes: 500, total_bytes: 40960, tools: false, main_only: true };
const rels = async (s: Source, id: string) => (await sessionFiles(s.provider, s.files, id)).map((f) => f.rel);

describe("files of a session", () => {
  it("takes them by name, with the subagents", async () => {
    expect(await rels(claude, "aaa")).toEqual(["-r-app/aaa.jsonl", "-r-app/aaa/subagents/agent-1.jsonl"]);
    expect(await rels(codex, "ddd")).toEqual(["2026/01/01/rollout-2026-01-01T10-00-00-ddd.jsonl"]);
  });

  it("falls back to the head of the files when no name has the ID", async () => {
    expect(await rels(claude, "ccc")).toEqual(["-r-app/other-name.jsonl", "-r-app/other-name/subagents/agent-2.jsonl"]);
    expect(await rels(claude, "zzz")).toEqual([]);
  });
});

describe("request", () => {
  it("mounts only the files of the wanted sessions, under the analyzed allowlist", async () => {
    const got = (await readRequest(selection, [{ provider: "claude", account: "claude2", id: "bbb" }, { provider: "codex", account: "codex", id: "ddd" }], limits))!;
    expect(got.files.map(([p]) => p)).toEqual([
      "/agentops-src/claude-claude2/projects/-r-app/bbb.jsonl",
      "/agentops-src/codex-codex/sessions/2026/01/01/rollout-2026-01-01T10-00-00-ddd.jsonl",
    ]);
    expect(got.request.sources).toEqual([
      { provider: "claude", account: "claude2", dir: "/agentops-src/claude-claude2" },
      { provider: "codex", account: "codex", dir: "/agentops-src/codex-codex" },
    ]);
    expect(got.request.projects[0].roots).toEqual(["/r/app"]);
    expect(got.request).toMatchObject({ ...limits, sessions: [{ id: "bbb" }, { id: "ddd" }] });
  });

  it("is nothing without the files: another account, or no selection", async () => {
    expect(await readRequest(selection, [{ provider: "claude", account: "other", id: "aaa" }], limits)).toBeNull();
    expect(await readRequest({ sources: [], roots: ["/r/app"] }, [{ provider: "claude", account: "claude2", id: "aaa" }], limits)).toBeNull();
  });
});
