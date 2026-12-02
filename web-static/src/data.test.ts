/// <reference types="node" />
// TZ is fixed so that the local days of the test are not the UTC ones.
process.env.TZ = "America/Sao_Paulo";
import { describe, expect, it } from "vitest";
import { comparisonHeadline, aligned, breakdown, change, dayDetail, dayHeadline, dayRows, defaultDays, headline, indicators, ordered, preset, referenceDay, summary, swap, validDay } from "./compare";
import { addDays, agg, buildData, costOf, priceCoverage, noFilters, periodRange, projectOf, span, T, value } from "./data";
import type { Detail } from "./types";

// SYNTHETIC detail: three sessions over four local days.
const at = (iso: string) => Date.parse(iso);
const req = (s: number, ts: string | null, model: number, total: number, read: number, side = 0, uncached: number | null = 10) =>
  [s, ts === null ? null : at(ts), model, side, total, uncached, read, uncached === null ? null : total - read - 10, 5, 1];
const detail: Detail = {
  models: ["m1", "m2"],
  tools: ["Bash"],
  sessions: [
    { id: "s1", provider: "claude", account: "claude", dir: "/r/app/web", branch: "main" },
    { id: "s2", provider: "codex", account: "codex", dir: "/r/lib" },
    { id: "s3", provider: "claude", account: "claude", dir: "/elsewhere" },
  ],
  requests: [
    req(0, "2026-03-01T12:00:00Z", 0, 100, 60),
    req(0, "2026-03-02T02:00:00Z", 0, 200, 100), // 2026-03-01 23:00 local
    req(0, "2026-03-02T12:00:00Z", 1, 400, 300, 1),
    req(1, "2026-03-03T12:00:00Z", 1, 1000, 900),
    req(2, "2026-03-04T12:00:00Z", 0, 50, 20),
    req(2, null, 0, 7, 0),
  ],
  events: [
    [0, at("2026-03-01T11:59:00Z"), 0, -1],
    [0, at("2026-03-02T11:00:00Z"), 0, -1],
    [0, at("2026-03-02T11:00:01Z"), 1, 0],
    [0, at("2026-03-02T11:00:02Z"), 2, -1],
    [1, at("2026-03-03T11:00:00Z"), 0, -1],
    [1, at("2026-03-03T11:00:00Z"), 3, -1],
  ],
};
const data = buildData({ detail, roots: ["/r/app/", "/r/lib", "/r"] });
const days = ["2026-03-01", "2026-03-02", "2026-03-03", "2026-03-04"];

describe("local days", () => {
  it("uses the local date, not the UTC one", () => {
    expect([...agg(data, null, null).days.keys()].sort()).toEqual(days);
    expect(value(agg(data, "2026-03-01", "2026-03-01").total, T.total)).toBe(300);
  });

  it("counts and shifts calendar days", () => {
    expect(span("2026-02-27", "2026-03-02")).toBe(4);
    expect(addDays("2026-03-01", -1)).toBe("2026-02-28");
    expect(periodRange("7", new Date(2026, 2, 10, 0, 30))).toEqual({ from: "2026-03-04", to: "2026-03-10" });
    expect(periodRange("mesant", new Date(2026, 2, 10))).toEqual({ from: "2026-02-01", to: "2026-02-28" });
  });

  it("gives each session the deepest checked root", () => {
    expect(projectOf("/r/app/web", ["/r", "/r/app"])).toBe("/r/app");
    expect(projectOf("/r-x", ["/r"])).toBe("/r-x");
    expect(data.projects).toEqual(["/elsewhere", "/r/app", "/r/lib"]);
  });
});

describe("agg", () => {
  it("equals the sum of its days, token by token and count by count", () => {
    const all = agg(data, days[0], days[3]);
    const each = days.map((d) => agg(data, d, d));
    for (const column of Object.values(T))
      expect(value(all.total, column), `column ${column}`).toBe(each.reduce((n, a) => n + value(a.total, column)!, 0));
    for (const k of ["prompts", "toolCalls", "toolErrors", "compactions"] as const)
      expect(all[k], k).toBe(each.reduce((n, a) => n + a[k], 0));
    expect(value(all.total, T.total)).toBe(100 + 200 + 400 + 1000 + 50); // by hand
    expect(all.peak).toBe(1000);
    expect(all.sessions).toHaveLength(3);
  });

  it("takes undated samples only without bounds", () => {
    expect(value(agg(data, null, null).total, T.total)).toBe(1757);
    expect(value(agg(data, days[0], null).total, T.total)).toBe(1750);
  });

  it("applies project, model and account filters", () => {
    const total = (f: object) => value(agg(data, days[0], days[3], { ...noFilters, ...f }).total, T.total);
    expect(total({ project: "/r/app" })).toBe(700);
    expect(total({ model: "m2" })).toBe(1400);
    expect(total({ source: "codex/codex" })).toBe(1000);
    expect(total({ source: "codex/codex", project: "/r/app" })).toBe(0);
    expect(agg(data, days[0], days[3], { ...noFilters, project: "/r/lib" }).prompts).toBe(1);
    expect(agg(data, days[0], days[3], { ...noFilters, model: "m1" }).prompts).toBe(2);
  });

  it("ignores subagents in the largest context and keeps unavailable values null", () => {
    expect(agg(data, days[1], days[1]).peak).toBeNull();
    const codex = buildData({ roots: [], detail: { ...detail, requests: [req(1, "2026-03-03T12:00:00Z", 1, 100, 60, 0, null)], events: [] } });
    const a = agg(codex, null, null);
    expect(value(a.total, T.uncached)).toBeNull();
    expect(value(a.total, T.write)).toBeNull();
    expect(value(a.total, T.total)).toBe(100);
  });

  it("estimates the cost from the prices given, marking what could not be priced", () => {
    expect(agg(data, days[0], days[0]).cost.usd).toBeNull();
    const a = agg(data, days[0], days[0], noFilters, { m1: { i: 1, r: 2, w: 3, o: 4 } });
    // uncached 20, read 160, write 30 + 90, output 10
    expect(a.cost).toEqual({ usd: (20 * 1 + 160 * 2 + 120 * 3 + 10 * 4) / 1e6, partial: false });
    expect(agg(data, days[0], days[1], noFilters, { m1: { i: 1 } }).cost.partial).toBe(true);
  });

  it("scores the whole session", () => {
    expect(data.sessions[1].score.value).toBe(92); // one compaction
    expect(data.sessions[0].score.value).toBe(95); // subagent above 30% of the input
  });
});

describe("shortcuts", () => {
  const ref = "2026-03-11"; // Wednesday
  it("builds both intervals", () => {
    expect(preset("hoje", ref)).toEqual({ a1: "2026-03-10", a2: "2026-03-10", b1: ref, b2: ref });
    expect(preset("7d", ref)).toEqual({ a1: "2026-02-26", a2: "2026-03-04", b1: "2026-03-05", b2: ref });
    expect(preset("30d", ref)).toEqual({ a1: "2026-01-11", a2: "2026-02-09", b1: "2026-02-10", b2: ref });
    expect(preset("semana", ref)).toEqual({ a1: "2026-03-02", a2: "2026-03-04", b1: "2026-03-09", b2: ref });
    expect(preset("mes", ref)).toEqual({ a1: "2026-02-01", a2: "2026-02-11", b1: "2026-03-01", b2: ref });
  });

  it("stops at the end of a shorter previous month", () => {
    expect(preset("mes", "2026-03-31")).toMatchObject({ a1: "2026-02-01", a2: "2026-02-28" });
    expect(preset("mes", "2026-01-15")).toMatchObject({ a1: "2025-12-01", a2: "2025-12-15" });
  });

  it("counts from today or the last day with data, orders, swaps and rejects half typed dates", () => {
    const now = new Date(2026, 2, 11, 23);
    expect(referenceDay("2026-03-01", now)).toBe("2026-03-01");
    expect(referenceDay("2026-04-01", now)).toBe(ref);
    expect(referenceDay(null, now)).toBe(ref);
    const c = { a1: "2026-03-02", a2: "2026-03-01", b1: ref, b2: ref };
    expect(ordered(c)).toMatchObject({ a1: "2026-03-01", a2: "2026-03-02" });
    expect(swap(c)).toEqual({ a1: ref, a2: ref, b1: "2026-03-02", b2: "2026-03-01" });
    expect([validDay(ref), validDay("0002-03-11"), validDay("")]).toEqual([true, false, false]);
  });
});

describe("comparison", () => {
  const c = { a1: days[0], a2: days[1], b1: days[2], b2: days[2] };
  const { a, b, days: rows } = aligned(data, c, noFilters);
  const A = summary(a, c.a1, c.a2);
  const B = summary(b, c.b1, c.b2);

  it("is the manual sum of each interval", () => {
    expect(A).toMatchObject({ days: 2, total: 700, daily: 350, read: 460, output: 15, requests: 3, sessions: 1, prompts: 2, perPrompt: 350, activeDays: 2, compactions: 0, peak: 200, score: 95, cost: null });
    expect(B).toMatchObject({ days: 1, total: 1000, daily: 1000, requests: 1, sessions: 1, prompts: 1, compactions: 1, score: 92 });
    expect(A.cacheShare).toBeCloseTo(460 / 700);
  });

  it("aligns day 1 of A with day 1 of B", () => {
    expect(rows).toEqual([
      { dayA: days[0], dayB: days[2], a: 300, b: 1000 },
      { dayA: days[1], dayB: null, a: 400, b: 0 },
    ]);
  });

  it("concludes from the daily average", () => {
    expect(headline(A, B, c)).toBe("No dia 03/03 você gastou 185,7% a mais de input por dia que de 01/03 a 02/03.");
    const reversed = swap(c);
    expect(headline(B, A, reversed)).toBe("De 01/03 a 02/03 você gastou 65% a menos de input por dia que no dia 03/03.");
    expect(headline(A, A, c)).toBe("No dia 03/03 você gastou o mesmo input por dia que de 01/03 a 02/03.");
    const none = summary(agg(data, "2020-01-01", "2020-01-01"), "2020-01-01", "2020-01-01");
    expect(headline(none, B, c)).toBe("De 01/03 a 02/03 não houve tokens.");
    expect(headline(none, none, c)).toBe("Sem tokens nos dois intervalos");
  });

  it("colors worse and better, keeps counts neutral and says what is new", () => {
    expect(change(100, 150, 1)).toEqual({ text: "+50%", tone: "worse" });
    expect(change(100, 50, 1)).toEqual({ text: "-50%", tone: "better" });
    expect(change(0.5, 0.75, -1, true)).toEqual({ text: "+25 p.p.", tone: "better" });
    expect(change(95, 92, -1).tone).toBe("worse");
    expect(change(1, 2, 0)).toEqual({ text: "+100%", tone: "" });
    expect(change(0, 5, 1)).toEqual({ text: "novo", tone: "worse" });
    expect(change(0, 0, 1)).toEqual({ text: "0%", tone: "" });
    expect(change(null, 5, 1)).toEqual({ text: "—", tone: "" });
    const worse = Object.fromEntries(indicators.map((i) => [i.key, i.worse]));
    expect([worse.sessions, worse.prompts, worse.total, worse.cacheShare, worse.score]).toEqual([0, 0, 1, -1, -1]);
  });

  it("breaks down by model and project", () => {
    expect(breakdown(a, b, "models")).toEqual([{ key: "m2", a: 400, b: 1000 }, { key: "m1", a: 300, b: 0 }]);
    expect(breakdown(a, b, "projects")).toEqual([{ key: "/r/lib", a: 0, b: 1000 }, { key: "/r/app", a: 700, b: 0 }]);
  });
});

describe("day × day", () => {
  // The synthetic samples added by hand, by local day.
  const byHand = (day: string) => {
    const of = data.requests.filter((r) => r.day === day);
    const sum = (i: number) => of.reduce((n, r) => n + (r.v[i] ?? 0), 0);
    return { total: sum(T.total), output: sum(T.output), read: sum(T.read) };
  };
  const day = (d: string) => summary(agg(data, d, d), d, d);
  const phrase = (a: string, b: string) => dayHeadline({ a, b }, day(a), day(b)).replace(/\u00a0/g, " ");

  it("starts on yesterday × today, else on the last two days with data", () => {
    expect(defaultDays(data, new Date(2026, 2, 4, 23))).toEqual({ a: days[2], b: days[3] });
    expect(defaultDays(data, new Date(2026, 4, 1))).toEqual({ a: days[2], b: days[3] });
    expect(defaultDays(data, new Date(2026, 2, 1, 23))).toEqual({ a: "2026-02-28", b: days[0] });
    const gap = buildData({ roots: [], detail: { ...detail, requests: [detail.requests[0], detail.requests[4]], events: [] } });
    expect(defaultDays(gap, new Date(2026, 4, 1))).toEqual({ a: days[0], b: days[3] });
  });

  it("says which day spent more, from the manual sums", () => {
    expect([byHand(days[0]).total, byHand(days[1]).total, byHand(days[2]).total]).toEqual([300, 400, 1000]);
    expect(phrase(days[2], days[1])).toBe("No dia 03/03 você gastou 1 mil de input, 150% a mais que em 02/03 (400).");
    expect(phrase(days[0], days[1])).toBe("No dia 01/03 você gastou 300 de input, 25% a menos que em 02/03 (400).");
    expect(phrase(days[0], days[0])).toBe("No dia 01/03 você gastou 300 de input, o mesmo que em 01/03 (300).");
    expect(phrase(days[0], "2026-03-09")).toBe("No dia 01/03 você gastou 300 de input; em 09/03 não houve uso.");
    expect(phrase("2026-03-09", days[0])).toBe("No dia 09/03 não houve uso; em 01/03 você gastou 300 de input.");
    expect(phrase("2026-03-08", "2026-03-09")).toBe("Não houve uso em 08/03 nem em 09/03.");
    expect(phrase("2025-03-01", days[0])).toBe("No dia 01/03/2025 não houve uso; em 01/03/2026 você gastou 300 de input.");
    expect(dayDetail({ a: days[2], b: "2026-03-09" }, day(days[2]), day("2026-03-09"))).toBe(
      "Output: 5 em 03/03 e sem uso em 09/03. Input vindo do cache: 90% em 03/03 e sem uso em 09/03.",
    );
  });

  it("lists every day with its manual sum and the change from the day before", () => {
    const rows = dayRows(data, "7", "2026-03-05", noFilters);
    expect(rows.map((r) => r.day)).toEqual(["2026-03-05", ...[...days].reverse(), "2026-02-28", "2026-02-27"]);
    for (const r of rows) {
      const hand = byHand(r.day);
      expect([r.total, r.output], r.day).toEqual([hand.total, hand.output]);
      expect(r.cacheShare, r.day).toBe(hand.total ? hand.read / hand.total : null);
    }
    expect(rows.slice(0, 5).map((r) => r.change)).toEqual([
      { text: "-100%", tone: "better" },
      { text: "-95%", tone: "better" },
      { text: "+150%", tone: "worse" },
      { text: "+33,3%", tone: "worse" },
      { text: "novo", tone: "worse" },
    ]);
    expect(rows[6].change.text).toBe("—");
    expect(dayRows(data, "all", "2026-03-04", noFilters).map((r) => r.day)).toEqual([...days].reverse());
    expect(dayRows(data, "7", days[3], { ...noFilters, project: "/r/lib" }).map((r) => r.total).slice(0, 3)).toEqual([0, 1000, 0]);
  });
});


it("groups Windows sessions under the original selected root", () => {
  expect(projectOf("c:/users/x/repos/app/sub", ["C:\\Users\\X\\repos\\app"])).toBe("C:\\Users\\X\\repos\\app");
});

describe("comparação de custos", () => {
  it("descreve B em relação a A e trata base zero", async () => {
    const { costChange } = await import("./compare");
    expect(costChange(20.35, 13.08)).toBe("queda · -35,7%");
    expect(costChange(0, 0)).toBe("sem base em A");
    expect(costChange(null, 1)).toBe("defina preços");
  });
  it("reconcilia agrupamentos e inverte contribuições ao trocar", async () => {
    const { costContributions } = await import("./compare");
    const prices = { m1: { i: 1, r: 2, w: 3, o: 4 }, m2: { i: 5, r: 6, w: 7, o: 8 } };
    const i = { a1: days[0], a2: days[1], b1: days[2], b2: days[3] };
    const a = agg(data, i.a1, i.a2, noFilters, prices), b = agg(data, i.b1, i.b2, noFilters, prices);
    const groups = costContributions(data, i, noFilters, prices, 1);
    const reverse = costContributions(data, swap(i), noFilters, prices, 1);
    for (const k of ["models", "sessions", "tokens"] as const) {
      expect(groups[k].reduce((sum, r) => sum + r.delta, 0)).toBeCloseTo(b.cost.usd! - a.cost.usd!, 12);
      for (const row of groups[k]) expect(reverse[k].find(r => r.key === row.key)?.delta).toBeCloseTo(-row.delta, 12);
    }
    expect(groups.sessions.some(r => r.key === "Demais")).toBe(true);
    expect(agg(data, i.a1, i.a2, noFilters, { m1: prices.m1 }).cost.partial).toBe(true);
  });
  it("usa dias corridos e não divide por zero prompts ou preço ausente", () => {
    const a = agg(data, days[0], days[1], noFilters, { m1: { i: 1 }, m2: { i: 1 } });
    const s = summary(a, days[0], "2026-03-07");
    expect(s.days).toBe(7);
    expect(s.costDaily).toBeCloseTo(s.cost! / 7);
    expect(summary(agg(data, days[3], days[3], noFilters, { m1: { i: 1 } }), days[3], days[3]).costPrompt).toBeNull();
    expect(summary(agg(data, days[0], days[0]), days[0], days[0]).costDaily).toBeNull();
  });
});


describe("cobertura de custo estimado", () => {
  it("reconcilia sessões com o total e marca preços incompletos", () => {
    const prices = { m1: { i: 2, r: 1, w: 3, o: 4 }, m2: { i: 5, r: 2, w: 3, o: 4 } };
    const a = agg(data, null, null, noFilters, prices);
    expect(a.sessions.reduce((n, s) => n + (s.cost.usd ?? 0), 0)).toBeCloseTo(a.cost.usd!, 12);
    expect(costOf(a.requests, prices)).toEqual(a.cost);
    expect(costOf(a.requests, { m1: { o: 4 } }).partial).toBe(true);
  });
  it("usa denominadores observados e trata ausência e tarifa zero", () => {
    expect(priceCoverage([], {})).toEqual({ requests: null, tokens: null });
    const r = { session: 0, ts: null, day: null, model: "m", side: false, v: [100, 60, 40, 0, 20, 0] };
    expect(priceCoverage([r], { m: { i: 0, r: 2 } })).toEqual({ requests: 0, tokens: 100 / 120 });
    expect(costOf([r], { m: { i: 0, r: 2, w: 0, o: 0 } })).toEqual({ usd: 0.00008, partial: false });
    expect(costOf([r], {}).usd).toBeNull();
  });
});

describe("título da comparação", () => {
  const i = { a1: "2026-11-01", a2: "2026-11-02", b1: "2026-11-08", b2: "2026-11-08" };
  const base = summary(agg(data, days[0], days[0]), days[0], days[0]);
  const A = { ...base, cost: 40, costDaily: 20, daily: 100 };
  const B = { ...base, cost: 13.08, costDaily: 13.08, daily: 150 };
  const title = (a: ReturnType<typeof summary>, b: ReturnType<typeof summary>, interval = i, day = false, partial: [boolean, boolean] = [false, false]) =>
    comparisonHeadline(a, b, interval, day, partial).replace(/\u00a0/g, " ");
  it("descreve queda, alta, troca e médias diárias", () => {
    expect(title(A, B)).toBe("Em 08/11 o custo estimado por dia foi 34,6% menor que de 01/11 a 02/11 (US$ 20,00 → US$ 13,08).");
    expect(title(B, A, swap(i))).toBe("De 01/11 a 02/11 o custo estimado por dia foi 52,9% maior que em 08/11 (US$ 13,08 → US$ 20,00).");
    expect(title(A, B, { a1: i.a1, a2: i.a1, b1: i.b1, b2: i.b1 }, true, [true, false])).toContain("US$ 40,00* → US$ 13,08");
  });
  it("informa base zero e usa input quando faltam preços", () => {
    expect(title({ ...A, costDaily: 0 }, B)).toContain("sem base em A");
    expect(title({ ...A, costDaily: null }, B)).toBe("Em 08/11 o input por dia foi 50% maior que de 01/11 a 02/11 (100 → 150). Defina preços.");
  });
});
