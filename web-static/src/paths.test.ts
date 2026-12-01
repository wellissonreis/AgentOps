import { describe, expect, it, vi } from "vitest";
import { classify } from "./paths";
import { addSources, fromHandle, fromInput } from "./select";

describe("path filter", () => {
  it.each([
    [".claude/projects/-h-r/s.jsonl", "claude", ".claude", "-h-r/s.jsonl"],
    ["projects/-h-r/s/subagents/agent-a.jsonl", "claude", "", "-h-r/s/subagents/agent-a.jsonl"],
    ["-h-r/s.jsonl", "claude", "", "-h-r/s.jsonl"],
    [".codex/sessions/2026/11/20/rollout-x.jsonl", "codex", ".codex", "2026/11/20/rollout-x.jsonl"],
    ["sessions/2026/11/20/rollout-x.jsonl", "codex", "", "2026/11/20/rollout-x.jsonl"],
    ["2026/11/20/rollout-x.jsonl", "codex", "", "2026/11/20/rollout-x.jsonl"],
  ])("accepts %s", (path, provider, group, rel) => {
    expect(classify(path)).toEqual({ provider, group, rel });
  });

  it.each([
    ".claude/.credentials.json", ".claude/history.jsonl", ".claude.json", ".codex/auth.json", ".codex/history.jsonl",
    ".codex/archived/rollout-x.jsonl", ".claude/projects/-h-r/s/tool-results/a.jsonl", ".claude/projects/-h-r/s/subagents/other.jsonl",
    ".claude/projects/-h-r/auth.json", "backup/s.jsonl", "projects/../x.jsonl",
  ])("ignores %s", (path) => {
    expect(classify(path)).toBeNull();
  });
});

const file = (path: string, text = "x") => {
  const f = new File([text], path.split("/").at(-1)!, { lastModified: 1 });
  Object.defineProperty(f, "webkitRelativePath", { value: path });
  return f;
};

describe("selection", () => {
  it("separates accounts and never adds a file twice", () => {
    const picked = fromInput([file("u/.claude/projects/-r/a.jsonl"), file("u/.claude-conta2/projects/-r/b.jsonl"), file("u/.codex/auth.json")]);
    const first = addSources([], picked);
    expect(first.sources.map((s) => s.account)).toEqual(["claude", "claude2"]);
    expect(addSources(first.sources, picked)).toMatchObject({ added: 0, repeated: 2 });
    const other = addSources(first.sources, fromInput([file("projects/-r/c.jsonl", "other")]));
    expect(other.sources.map((s) => s.account)).toEqual(["claude", "claude2", "claude-2"]);
  });

  it("opens no file and enters no folder beyond the expected logs of a directory handle", async () => {
    const opened: string[] = [];
    const f = (name: string) => ({ kind: "file" as const, name, getFile: vi.fn(async () => (opened.push(name), file(name))) });
    const d = (name: string, entries: unknown[]) => ({
      kind: "directory" as const,
      name,
      values: async function* () {
        yield* entries as never[];
      },
    });
    const trap = { kind: "directory" as const, name: "secrets", values: () => { throw new Error("entered"); } };
    const root = d(".claude", [f(".credentials.json"), trap, d("projects", [d("-r", [f("s.jsonl"), f("notes.txt"), f("auth.json")])])]);
    expect((await fromHandle(root)).map((p) => p.rel)).toEqual(["-r/s.jsonl"]);
    expect(opened).toEqual(["s.jsonl"]);
  });
});
