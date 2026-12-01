// Two ranges of local days side by side: the shortcuts and the indicators.
import { addDays, agg, dayKey, input, parseDay, span, T, value, type Agg, type Data, type Filters, type Prices } from "./data";

export interface Intervals {
  a1: string;
  a2: string;
  b1: string;
  b2: string;
}

export const presets = [
  ["hoje", "Hoje × ontem"],
  ["7d", "7 dias × 7 anteriores"],
  ["semana", "Esta semana × anterior"],
  ["mes", "Este mês × anterior"],
  ["30d", "30 dias × 30 anteriores"],
] as const;
export type Preset = (typeof presets)[number][0];

/** ref is the day the shortcut counts from. Weeks start on Monday. */
export function preset(p: Preset, ref: string): Intervals {
  const back = (days: number) => ({ b1: addDays(ref, 1 - days), b2: ref, a1: addDays(ref, 1 - 2 * days), a2: addDays(ref, -days) });
  if (p === "hoje") return back(1);
  if (p === "7d") return back(7);
  if (p === "30d") return back(30);
  if (p === "semana") {
    const weekday = (parseDay(ref).getDay() + 6) % 7;
    const b1 = addDays(ref, -weekday);
    return { b1, b2: ref, a1: addDays(b1, -7), a2: addDays(ref, -7) };
  }
  const d = parseDay(ref);
  const y = d.getFullYear();
  const m = d.getMonth();
  const previousLength = new Date(y, m, 0).getDate();
  return {
    b1: dayKey(new Date(y, m, 1)),
    b2: ref,
    a1: dayKey(new Date(y, m - 1, 1)),
    a2: dayKey(new Date(y, m - 1, Math.min(d.getDate(), previousLength))),
  };
}

/** Today, or the last day with data when there is nothing up to today. */
export const referenceDay = (lastDay: string | null, now = new Date()) => {
  const today = dayKey(now);
  return lastDay && lastDay < today ? lastDay : today;
};

/** Each interval from its start to its end. */
export function ordered(c: Intervals): Intervals {
  const [a1, a2] = c.a1 <= c.a2 ? [c.a1, c.a2] : [c.a2, c.a1];
  const [b1, b2] = c.b1 <= c.b2 ? [c.b1, c.b2] : [c.b2, c.b1];
  return { a1, a2, b1, b2 };
}

export const swap = (c: Intervals): Intervals => ({ a1: c.b1, a2: c.b2, b1: c.a1, b2: c.a2 });

/** A year the page accepts: a date being typed passes through year 0002. */
export const validDay = (s: unknown): s is string => typeof s === "string" && /^(19[7-9]\d|2\d{3})-\d\d-\d\d$/.test(s);

export function summary(a: Agg, from: string, to: string) {
  const days = span(from, to);
  const total = value(a.total, T.total);
  const read = value(a.total, T.read);
  return {
    days,
    total,
    daily: total === null ? null : total / days,
    uncached: value(a.total, T.uncached),
    read,
    write: value(a.total, T.write),
    output: value(a.total, T.output),
    reasoning: value(a.total, T.reasoning),
    cacheShare: total && read !== null ? read / total : null,
    requests: a.total.n,
    sessions: a.sessions.length,
    prompts: a.prompts,
    perPrompt: a.prompts && total !== null ? total / a.prompts : null,
    peak: a.peak,
    compactions: a.compactions,
    score: a.sessions.length ? a.sessions.reduce((n, s) => n + s.info.score.value, 0) / a.sessions.length : null,
    activeDays: a.days.size,
    cost: a.total.n === 0 ? null : a.cost.usd,
  };
}
export type Summary = ReturnType<typeof summary>;

const tokenColumns: Partial<Record<keyof Summary, number>> = {
  total: T.total, uncached: T.uncached, read: T.read, write: T.write, output: T.output, reasoning: T.reasoning,
};
/** Samples of the interval without the value of an indicator, when it is a sum. */
export function missing(a: Agg, key: keyof Summary) {
  const column = tokenColumns[key];
  return column === undefined || a.total.v[column] === null ? 0 : a.total.missing[column];
}

export type Format = "tokens" | "count" | "percent" | "score" | "usd";

/** worse: +1 when an increase is worse, -1 when a decrease is, 0 neutral. */
export const indicators: { key: Exclude<keyof Summary, "days">; label: string; format: Format; worse: 1 | -1 | 0 }[] = [
  { key: "total", label: "Input total", format: "tokens", worse: 1 },
  { key: "daily", label: "Média diária de input", format: "tokens", worse: 1 },
  { key: "uncached", label: "Input sem cache", format: "tokens", worse: 1 },
  { key: "read", label: "Cache lido", format: "tokens", worse: 0 },
  { key: "write", label: "Cache gravado", format: "tokens", worse: 1 },
  { key: "output", label: "Output", format: "tokens", worse: 1 },
  { key: "reasoning", label: "Raciocínio", format: "tokens", worse: 1 },
  { key: "cacheShare", label: "% do input vindo do cache", format: "percent", worse: -1 },
  { key: "requests", label: "Requisições", format: "count", worse: 0 },
  { key: "sessions", label: "Sessões", format: "count", worse: 0 },
  { key: "prompts", label: "Prompts", format: "count", worse: 0 },
  { key: "perPrompt", label: "Input por prompt", format: "tokens", worse: 1 },
  { key: "peak", label: "Maior contexto", format: "tokens", worse: 1 },
  { key: "compactions", label: "Compactações", format: "count", worse: 1 },
  { key: "score", label: "Nota automática média", format: "score", worse: -1 },
  { key: "activeDays", label: "Dias com uso", format: "count", worse: 0 },
  { key: "cost", label: "Custo estimado", format: "usd", worse: 1 },
];

const decimal = (x: number) => x.toLocaleString("pt-BR", { maximumFractionDigits: 1 });

export interface Change {
  text: string;
  tone: "worse" | "better" | "";
}

/** Change from a to b: percent of a, or percentage points for shares. */
export function change(a: number | null, b: number | null, worse: 1 | -1 | 0, points = false): Change {
  if (a === null || b === null) return { text: "—", tone: "" };
  const diff = points ? (b - a) * 100 : a === 0 ? (b === 0 ? 0 : Infinity) : ((b - a) / Math.abs(a)) * 100;
  // What shows as zero is not a change.
  const shown = Math.abs(diff) < 0.05 ? 0 : diff;
  const tone = !worse || !shown ? "" : shown > 0 === worse > 0 ? "worse" : "better";
  if (shown === Infinity) return { text: "novo", tone };
  return { text: `${shown > 0 ? "+" : ""}${decimal(shown)}${points ? " p.p." : "%"}`, tone };
}

/** The conclusion, from the change of the daily average of input. */
export function headline(a: Summary, b: Summary) {
  if (a.daily === null || b.daily === null) return "Input total não informado em um dos intervalos";
  if (!a.daily && !b.daily) return "Sem tokens nos dois intervalos";
  if (!a.daily) return "O intervalo A não tem tokens";
  const diff = ((b.daily - a.daily) / a.daily) * 100;
  if (Math.abs(diff) < 0.05) return "B gastou o mesmo input por dia que A";
  return `B gastou ${decimal(Math.abs(diff))}% ${diff > 0 ? "mais" : "menos"} input por dia que A`;
}

/** Input total of A and B by model or project; the largest first. */
export function breakdown(a: Agg, b: Agg, by: "models" | "projects") {
  const keys = [...new Set([...a[by].keys(), ...b[by].keys()])];
  const of = (g: Agg, k: string) => {
    const s = g[by].get(k);
    return s ? s.v[T.total] : 0;
  };
  return keys
    .map((key) => ({ key, a: of(a, key), b: of(b, key) }))
    .sort((x, y) => Math.max(y.a ?? 0, y.b ?? 0) - Math.max(x.a ?? 0, x.b ?? 0) || x.key.localeCompare(y.key));
}

/** Day i of A next to day i of B. */
export function aligned(data: Data, c: Intervals, filters: Filters, prices: Prices = {}, limit = 1100) {
  const a = agg(data, c.a1, c.a2, filters, prices);
  const b = agg(data, c.b1, c.b2, filters, prices);
  const lengthA = span(c.a1, c.a2);
  const lengthB = span(c.b1, c.b2);
  const days = Array.from({ length: Math.min(Math.max(lengthA, lengthB), limit) }, (_, i) => {
    const dayA = i < lengthA ? addDays(c.a1, i) : null;
    const dayB = i < lengthB ? addDays(c.b1, i) : null;
    return {
      dayA,
      dayB,
      a: dayA && a.days.has(dayA) ? input(a.days.get(dayA)!) : 0,
      b: dayB && b.days.has(dayB) ? input(b.days.get(dayB)!) : 0,
    };
  });
  return { a, b, days };
}
