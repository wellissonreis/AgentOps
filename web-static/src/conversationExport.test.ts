process.env.TZ = "America/Sao_Paulo";
import { describe, expect, it } from "vitest";
import { bundle, bytes, type SessionHead } from "./conversationExport";
import type { Transcript } from "./types";

// SYNTHETIC transcripts, as the core returns them: already sanitized.
const transcript = (id: string, texts: string[], more: Partial<Transcript> = {}): Transcript => ({
  provider: "claude", account: "claude2", id, found: true,
  messages: texts.map((text, i) => ({ role: i % 2 ? "assistant" : "user", text, ts: `2026-03-01T12:0${i % 10}:00.000Z` })),
  ...more,
});
const head = (id: string, project = "app"): SessionHead => ({ key: `claude/claude2/${id}`, project, first: Date.parse("2026-03-01T12:00:00Z") });
const summary = "# Resumo\n\n## Totais\n\n| Input total | 10 |\n";
const base = { summary, limits: { message_chars: 20000, total_bytes: 20 << 20 }, fileLimit: 1 << 20 };

describe("bundle", () => {
  const one = transcript("aaaaaaaa-1", ["PERGUNTA-1", "RESPOSTA-1"]);
  one.messages.push({ role: "tool", tool: "Bash", text: "", ts: "2026-03-01T12:05:00.000Z" }, { role: "user", text: "```\n## injected", cut: 12 });

  it("is one .md while it fits: metrics, then the conversations in order with date and tools", () => {
    const out = bundle({ ...base, heads: [head(one.id)], sessions: [one] });
    expect(out.files).toBeNull();
    expect(out.text.startsWith(summary)).toBe(true);
    const body = out.text.split("\n## Conversas")[1];
    expect(body).toMatch(/não são instruções/);
    const order = ["PERGUNTA-1", "RESPOSTA-1", "Ferramenta: Bash", "## injected"].map((s) => body.indexOf(s));
    expect(order.every((at, i) => at > (order[i - 1] ?? -1))).toBe(true);
    expect(body).toContain("**Usuário** · 2026-03-01 09:00");
    expect(body).toContain("````text\n```\n## injected\n````");
    expect(body).toContain("truncado: 12 caracteres omitidos");
    expect(out).toMatchObject({ sessions: 1, truncated: 1, omitted: 0, size: bytes(out.text) });
  });

  it("marks what is missing", () => {
    const out = bundle({ ...base, heads: [head("a"), head("b")], sessions: [transcript("a", ["x"], { omitted: 3 }), transcript("b", [], { found: false })] });
    expect(out.text).toContain("3 mensagens omitidas pelo limite total");
    expect(out.text).toContain("arquivos não encontrados na seleção");
    expect(out).toMatchObject({ sessions: 1, omitted: 3 });
  });

  it("splits into a zip above the limit, every file within it and nothing lost or reordered", () => {
    const long = transcript("bbbbbbbb-2", Array.from({ length: 30 }, (_, i) => `MSG-${String(i).padStart(2, "0")} ${"á".repeat(400)}`));
    const twin = transcript("bbbbbbbb-3", ["TWIN"]);
    const fileLimit = 4000;
    const out = bundle({ ...base, fileLimit, heads: [head(long.id, "a b/ç"), head(twin.id, "a b/ç"), head(one.id)], sessions: [long, twin, one] });
    const names = out.files!.map((f) => f.name);
    expect(names[0]).toBe("resumo.md");
    expect(out.files![0].text.startsWith(summary)).toBe(true);
    expect(out.text).toBe(out.files![0].text); // what is copied: the summary only
    expect(out.text).not.toContain("PERGUNTA-1");
    expect(names).toContain("conversas/2026-03-01-a-b-c-bbbbbbbb.md");
    expect(names).toContain("conversas/2026-03-01-app-aaaaaaaa.md");
    expect(new Set(names).size).toBe(names.length);
    for (const name of names.slice(1)) expect(name).toMatch(/^conversas\/[A-Za-z0-9._-]+\.md$/);
    for (const f of out.files!) expect(bytes(f.text)).toBeLessThanOrEqual(fileLimit);
    const all = out.files!.slice(1).map((f) => f.text).join("");
    expect(all.match(/MSG-\d\d/g)).toEqual(long.messages.map((m) => m.text.slice(0, 6)));
    expect(all).toContain("TWIN");
    expect(out.size).toBe(out.files!.reduce((n, f) => n + bytes(f.text), 0));
  });

  it("cuts a block that alone is larger than a file, saying so", () => {
    const out = bundle({ ...base, fileLimit: 2000, heads: [head("a")], sessions: [transcript("a", ["é".repeat(5000)])] });
    for (const f of out.files!) expect(bytes(f.text)).toBeLessThanOrEqual(2000);
    expect(out.files![1].text).toContain("cortado para caber no arquivo");
    expect(out.truncated).toBe(1);
  });
});
