// Two local days, or two ranges of them, side by side.
import { addDays, agg, dayKey, input, parseDay, span, T, value, type Agg, type Data, type Filters, type Prices } from "./data";
import { c, pct, shortDay, usd } from "./format";
import { read } from "./local";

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

/** The intervals the user chose, when they were chosen. */
export const storedIntervals = (): Intervals | null => {
  const v = read<Intervals | null>("cmp", null);
  return v && [v.a1, v.a2, v.b1, v.b2].every(validDay) ? v : null;
};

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
    cost: a.total.n === 0 ? 0 : a.cost.usd,
    costDaily: a.total.n === 0 ? 0 : a.cost.usd === null ? null : a.cost.usd / days,
    costPrompt: a.prompts && (a.cost.usd !== null || !a.total.n) ? (a.cost.usd ?? 0) / a.prompts : null,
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
  { key: "cost", label: "Custo estimado total", format: "usd", worse: 1 },
  { key: "costDaily", label: "Custo estimado por dia", format: "usd", worse: 1 },
  { key: "costPrompt", label: "Custo estimado por prompt", format: "usd", worse: 1 },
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
export const intervalLabel = (from: string, to: string) => from === to ? shortDay(from) : `${shortDay(from)}–${shortDay(to)}`;

export function headline(a: Summary, b: Summary, i: Intervals) {
  const period = (from: string, to: string, first: boolean) => from === to
    ? `${first ? "No dia" : "no dia"} ${shortDay(from)}`
    : `${first ? "De" : "de"} ${shortDay(from)} a ${shortDay(to)}`;
  const first = period(i.b1, i.b2, true);
  const previous = period(i.a1, i.a2, false);
  if (a.daily === null || b.daily === null) return "Input total não informado em um dos intervalos";
  if (!a.daily && !b.daily) return "Sem tokens nos dois intervalos";
  if (!a.daily) return `${period(i.a1, i.a2, true)} não houve tokens.`;
  const diff = ((b.daily - a.daily) / a.daily) * 100;
  if (Math.abs(diff) < 0.05) return `${first} você gastou o mesmo input por dia que ${previous}.`;
  return `${first} você gastou ${decimal(Math.abs(diff))}% ${diff > 0 ? "a mais" : "a menos"} de input por dia que ${previous}.`;
}

/** B relative to A, using estimated cost or input when prices are missing. */
export function comparisonHeadline(a: Summary, b: Summary, i: Intervals, day: boolean, partial: [boolean, boolean]) {
  const names = dayNames({ a: i.a1, b: i.b1 });
  const date = (from: string, to: string, first: boolean, name: string) => from === to
    ? `${first ? "Em" : "em"} ${name}`
    : `${first ? "De" : "de"} ${shortDay(from)} a ${shortDay(to)}`;
  const first = date(i.b1, i.b2, true, names[1]);
  const previous = date(i.a1, i.a2, false, names[0]);
  const priced = day ? a.cost !== null && b.cost !== null : a.costDaily !== null && b.costDaily !== null;
  const av = priced ? (day ? a.cost : a.costDaily) : (day ? a.total : a.daily);
  const bv = priced ? (day ? b.cost : b.costDaily) : (day ? b.total : b.daily);
  const metric = `${priced ? "custo estimado" : "input"}${day ? "" : " por dia"}`;
  const note = priced ? "" : " Defina preços.";
  if (av === null || bv === null) return `${first} o ${metric} não foi informado; comparação ${previous} indisponível.${note}`;
  const fmt = (v: number, part: boolean) => priced ? `${usd(v)}${part ? "*" : ""}` : c(v);
  const values = `(${fmt(av, partial[0])} → ${fmt(bv, partial[1])})`;
  if (av === 0) return `${first} o ${metric} em relação a ${previous}: sem base em A ${values}.${note}`;
  const diff = (bv - av) / av * 100;
  const result = Math.abs(diff) < 0.05 ? "igual" : `${decimal(Math.abs(diff))}% ${diff > 0 ? "maior" : "menor"}`;
  return `${first} o ${metric} foi ${result} que ${previous} ${values}.${note}`;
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

// --- day × day ---
export interface Days {
  a: string;
  b: string;
}

/** The days the user chose, when they were chosen. */
export const storedDays = (): Days | null => {
  const v = read<Days | null>("cmpDays", null);
  return v && validDay(v.a) && validDay(v.b) ? v : null;
};

/** Yesterday × today, or the last two days with data when today has none. */
export function defaultDays(data: Data, now = new Date()): Days {
  const today = dayKey(now);
  // Requests come ordered by time.
  const used = [...new Set(data.requests.flatMap((r) => (r.day && r.day <= today ? [r.day] : [])))];
  const b = used.at(-1) ?? today;
  return { a: b === today ? addDays(b, -1) : (used.at(-2) ?? addDays(b, -1)), b };
}

/** "30/11", with the year when the two days are of different years. */
export function dayNames({ a, b }: Days): [string, string] {
  const name = (d: string) => (a.slice(0, 4) === b.slice(0, 4) ? shortDay(d) : `${shortDay(d)}/${d.slice(0, 4)}`);
  return [name(a), name(b)];
}

/** The conclusion about the input of the first day against the second. */
export function dayHeadline(days: Days, a: Summary, b: Summary) {
  const [x, y] = dayNames(days);
  if (!a.requests && !b.requests) return `Não houve uso em ${x} nem em ${y}.`;
  const unknown = [a.total === null && x, b.total === null && y].filter(Boolean);
  if (unknown.length) return `Input total não informado em ${unknown.join(" e ")}.`;
  const spent = (s: Summary) => `você gastou ${c(s.total)} de input`;
  if (!b.requests) return `No dia ${x} ${spent(a)}; em ${y} não houve uso.`;
  if (!a.requests) return `No dia ${x} não houve uso; em ${y} ${spent(b)}.`;
  const diff = a.total === b.total ? 0 : ((a.total! - b.total!) / b.total!) * 100;
  const than =
    Math.abs(diff) < 0.05 ? "o mesmo que"
    : !Number.isFinite(diff) ? "mais que"
    : `${decimal(Math.abs(diff))}% ${diff > 0 ? "a mais" : "a menos"} que`;
  return `No dia ${x} ${spent(a)}, ${than} em ${y} (${c(b.total)}).`;
}

export function dayDetail(days: Days, a: Summary, b: Summary) {
  const [x, y] = dayNames(days);
  const of = (s: Summary, text: string) => (s.requests ? text : "sem uso");
  return `Output: ${of(a, c(a.output))} em ${x} e ${of(b, c(b.output))} em ${y}. Input vindo do cache: ${of(a, pct(a.cacheShare))} em ${x} e ${of(b, pct(b.cacheShare))} em ${y}.`;
}

export const dayPeriods = [
  ["7", "Últimos 7 dias"],
  ["30", "Últimos 30 dias"],
  ["90", "Últimos 90 dias"],
  ["all", "Tudo"],
] as const;
export type DayPeriod = (typeof dayPeriods)[number][0];

/** Every calendar day of the period up to ref, the newest first, each against the day before it. */
export function dayRows(data: Data, period: DayPeriod, ref: string, filters: Filters, limit = 1100) {
  const first = data.requests.find((r) => r.day)?.day ?? ref;
  const from = period === "all" ? (first < ref ? first : ref) : addDays(ref, 1 - Number(period));
  // All data up to ref is read, so that the first day also has the one before it.
  const to = period === "all" && data.lastDay && data.lastDay > ref ? data.lastDay : ref;
  const { days } = agg(data, addDays(from, -1), to, filters);
  const total = (day: string) => {
    const s = days.get(day);
    return s ? value(s, T.total) : 0;
  };
  return Array.from({ length: Math.min(span(from, to), limit) }, (_, i) => {
    const day = addDays(to, -i);
    const previous = addDays(day, -1);
    const s = days.get(day);
    const read = s ? value(s, T.read) : null;
    const now = total(day);
    const before = total(previous);
    return {
      day,
      previous,
      used: !!s,
      total: now,
      output: s ? value(s, T.output) : 0,
      cacheShare: now && read !== null ? read / now : null,
      change: !s && !days.has(previous) ? change(null, null, 1) : change(before, now, 1),
    };
  });
}

/** Estimated cost contributions, using the same priced token fields as agg. */
export function costContributions(data: Data, i: Intervals, filters: Filters, prices: Prices, limit = 10) {
  type Groups = { models: Map<string, number>; sessions: Map<string, number>; tokens: Map<string, number> };
  const collect = (from: string, to: string): Groups => {
    const groups: Groups = { models: new Map(), sessions: new Map(), tokens: new Map() };
    const add = (map: Map<string, number>, key: string, amount: number) => map.set(key, (map.get(key) ?? 0) + amount);
    for (const r of data.requests) {
      const session = data.sessions[r.session];
      if (!r.day || r.day < from || r.day > to || (filters.project && session.project !== filters.project) ||
          (filters.source && session.source !== filters.source) || (filters.model && r.model !== filters.model)) continue;
      const p = prices[r.model];
      if (!p || !(p.i || p.r || p.w || p.o)) continue;
      let total = 0;
      for (const [key, rate, column] of [["Input sem cache", p.i, T.uncached], ["Cache lido", p.r, T.read], ["Cache gravado", p.w, T.write], ["Output", p.o, T.output]] as const) {
        const cost = rate && r.v[column] !== null ? rate * r.v[column]! / 1e6 : 0;
        add(groups.tokens, key, cost);
        total += cost;
      }
      add(groups.models, r.model, total);
      add(groups.sessions, session.key, total);
    }
    return groups;
  };
  const a = collect(i.a1, i.a2), b = collect(i.b1, i.b2);
  const rows = (key: keyof Groups) => [...new Set([...a[key].keys(), ...b[key].keys()])]
    .map(keyName => { const av = a[key].get(keyName) ?? 0, bv = b[key].get(keyName) ?? 0; return { key: keyName, a: av, b: bv, delta: bv - av }; })
    .sort((x, y) => Math.abs(y.delta) - Math.abs(x.delta) || x.key.localeCompare(y.key));
  const sessions = rows("sessions");
  if (sessions.length > limit) {
    const rest = sessions.splice(limit);
    sessions.push({ key: "Demais", a: rest.reduce((n, r) => n + r.a, 0), b: rest.reduce((n, r) => n + r.b, 0), delta: rest.reduce((n, r) => n + r.delta, 0) });
  }
  return { models: rows("models"), sessions, tokens: rows("tokens") };
}

export function costChange(a: number | null, b: number | null) {
  if (a === null || b === null) return "defina preços";
  if (a === 0) return "sem base em A";
  const delta = (b - a) / a * 100;
  return `${delta < -0.05 ? "queda" : delta > 0.05 ? "alta" : "sem variação"} · ${delta > 0.05 ? "+" : ""}${decimal(Math.abs(delta) < 0.05 ? 0 : delta)}%`;
}
