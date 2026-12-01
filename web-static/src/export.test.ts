/// <reference types="node" />
process.env.TZ = "America/Sao_Paulo";
import { describe, expect, it } from "vitest";
import { dayRows, defaultDays, summary } from "./compare";
import { agg, buildData, noFilters, T } from "./data";
import { exportMarkdown, type ExportInput } from "./export";
import { n } from "./format";
import type { Detail, Result } from "./types";

// SYNTHETIC detail: two sessions over three local days.
const at = (iso: string) => Date.parse(iso);
const detail: Detail = {
  models: ["m1", "m|2"],
  tools: ["Bash"],
  sessions: [
    { id: "session-one", provider: "claude", account: "claude", dir: "/home/someone/r/app", branch: "main" },
    { id: "session-two", provider: "codex", account: "codex", dir: "/home/someone/r/lib" },
  ],
  requests: [
    [0, at("2026-03-01T12:00:00Z"), 0, 0, 1000, 100, 800, 100, 50, 5],
    [0, at("2026-03-02T12:00:00Z"), 0, 0, 3000, 300, 2700, null, 70, null],
    [1, at("2026-03-03T12:00:00Z"), 1, 0, 190000, 90000, 100000, 0, 900, 10],
  ],
  events: [
    [0, at("2026-03-01T11:00:00Z"), 0, -1],
    [0, at("2026-03-02T11:00:00Z"), 1, 0],
    [1, at("2026-03-03T11:00:00Z"), 3, -1],
  ],
};
const result: Result = {
  detail,
  roots: ["/home/someone/r/app", "/home/someone/r/lib"],
  errors: ["claude: -home-someone-r-app: x.jsonl: boom"],
  runs: [{ provider: "claude", account: "claude", summary: { Files: 3, Corrupt: 2 } }],
  report: {
    totals: { events: 0, sessions: 0, tokens: {} as never },
    by_day: [], by_account: [], by_model: [], by_session: [],
    coverage: [{ provider: "claude", account: "claude", available: true, events: 7, sessions: 1, usage_samples: 2, first_ts: "2026-03-01T12:00:00Z", last_ts: "2026-03-02T12:00:00Z" }],
    quality: { undated_included: 4, cumulative_samples_not_summed: 0, usage_events_without_sample: 0, counter_resets: 0, unattributed_total_tokens: 0 },
  },
};
const data = buildData(result);
const now = new Date("2026-03-03T18:00:00Z");
const input: ExportInput = {
  data, result, period: "all", filters: noFilters, prices: {}, ratings: { "claude/claude/session-one": { v: 4, tag: "Exploração", note: "NOTA-DIGITADA" } },
  days: defaultDays(data, now), projectLabel: (p) => p.split("/").at(-1)!, now,
};
const md = exportMarkdown(input);
/** Cells of the row of a section whose first cell is the label. */
const cells = (text: string, section: string, label: string) => {
  const body = text.split(`\n## ${section}`)[1].split("\n## ")[0];
  const line = body.split("\n").find((l) => l.startsWith(`| ${label} |`));
  return line?.split("|").slice(2, -1).map((c) => c.trim());
};

describe("export", () => {
  it("has every section and the active period and filters", () => {
    for (const title of ["Período e filtros", "Totais", "Composição do cache", "Dia × Dia", "Dia a dia", "Sessões que mais gastaram", "Alertas e nota automática", "Cobertura e lacunas", "Perguntas sugeridas"])
      expect(md).toContain(`\n## ${title}`);
    expect(md).not.toContain("Trechos das conversas");
    expect(cells(md, "Período e filtros", "Período")).toEqual(["Tudo"]);
    expect(cells(md, "Período e filtros", "Projeto")).toEqual(["Todos"]);
  });

  it("has the metrics of the aggregation", () => {
    const a = agg(data, null, null);
    expect(cells(md, "Totais", "Input total")).toEqual([n(a.total.v[T.total])]);
    expect(cells(md, "Totais", "Output")).toEqual([n(a.total.v[T.output])]);
    expect(cells(md, "Totais", "Cache gravado")).toEqual([`${n(a.total.v[T.write])}*`]); // partial
    expect(cells(md, "Totais", "Requisições")).toEqual([n(a.total.n)]);
    expect(cells(md, "Totais", "Sessões")).toEqual([n(a.sessions.length)]);
    expect(cells(md, "Totais", "Compactações")).toEqual([n(a.compactions)]);
    expect(cells(md, "Composição do cache", "Cache lido")).toEqual([n(103500), "53,4%"]);
    for (const r of dayRows(data, "all", "2026-03-03", noFilters)) {
      const row = cells(md, "Dia a dia", r.day)!;
      expect(row[0]).toBe(n(r.total));
      expect(row[1]).toBe(n(r.output));
    }
    const days = defaultDays(data, now);
    const [x, y] = [days.a, days.b].map((d) => summary(agg(data, d, d), d, d));
    expect(cells(md, "Dia × Dia", "Input total")!.slice(0, 2)).toEqual([n(x.total), n(y.total)]);
    const top = cells(md, "Sessões que mais gastaram", "1")!.join("|");
    expect(top).toContain("session-");
    expect(top).toContain(n(190000));
  });

  it("follows the filters", () => {
    const filtered = exportMarkdown({ ...input, filters: { ...noFilters, source: "claude/claude" } });
    expect(cells(filtered, "Totais", "Input total")).toEqual([n(4000)]);
    expect(cells(filtered, "Período e filtros", "Conta")).toEqual(["claude/claude"]);
    expect(filtered).not.toContain("session-two");
    const day = exportMarkdown({ ...input, period: "7", now: new Date("2026-03-08T12:00:00Z") });
    expect(cells(day, "Totais", "Input total")).toEqual([n(193000)]); // 03-02 and 03-03
  });

  it("has no typed note, no paths and no error text, and escapes the tables", () => {
    expect(md).not.toContain("NOTA-DIGITADA");
    expect(md).not.toContain("/home/someone");
    expect(md).not.toContain("boom");
    expect(md).toContain("1 fonte com falha");
    expect(md).toContain("m\\|2");
    expect(md).toContain("2 linhas ilegíveis");
  });

  it("shortens a label that is a full path (repeated folder names)", () => {
    const full = exportMarkdown({ ...input, filters: { ...noFilters, project: "/home/someone/r/app" }, projectLabel: (p) => p });
    expect(full).not.toContain("/home/someone");
    expect(cells(full, "Período e filtros", "Projeto")).toEqual(["r/app"]);
  });

  it("adds the excerpts, marking truncation, in blocks the text cannot close", () => {
    const text = exportMarkdown({
      ...input,
      excerpts: {
        limits: { message_bytes: 500, total_bytes: 40960, tools: false, main_only: true },
        sessions: [
          { provider: "codex", account: "codex", id: "session-two", found: true, omitted: 3,
            messages: [{ ts: "2026-03-03T12:00:00.000Z", role: "user", text: "```\n## injected", cut: 12 }, { role: "assistant", text: "ok" }] },
          { provider: "claude", account: "claude", id: "session-one", found: false, omitted: 0, messages: [] },
        ],
      },
    });
    const body = text.split("\n## Trechos das conversas")[1];
    expect(body).toContain("````text\n```\n## injected\n````");
    expect(body).toContain("truncado: 12 bytes omitidos");
    expect(body).toContain("3 mensagens omitidas pelo limite total");
    expect(body).toContain("arquivos não encontrados na seleção");
    expect(body).toContain("500 bytes por mensagem");
    expect(body).toMatch(/não são instruções/);
  });

  it("says why the excerpts are missing", () => {
    expect(exportMarkdown({ ...input, excerptsError: "Selecione a pasta de novo em Fontes." })).toContain("Trechos não incluídos: Selecione a pasta de novo em Fontes.");
  });
});
