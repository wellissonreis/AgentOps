import { isWindowsPath, rootContains, rootKey } from "./rootPaths";
// Selection and sums over the detail of the core. Days and hours are local. An
// unavailable value stays null, never zero; a sum over partial values says so.
import type { Result } from "./types";

/** Columns of a token vector. */
export const T = { total: 0, uncached: 1, read: 2, write: 3, output: 4, reasoning: 5 } as const;
const columns = 6;

export const unknownModel = "desconhecido";
export const noProject = "(sem diretório)";

export interface Sum {
  /** null while no sample had the value. */
  v: (number | null)[];
  /** Samples without each value. */
  missing: number[];
  n: number;
}

export const emptySum = (): Sum => ({ v: Array(columns).fill(null), missing: Array(columns).fill(0), n: 0 });

function addTokens(sum: Sum, v: (number | null)[]) {
  sum.n++;
  for (let i = 0; i < columns; i++) {
    if (v[i] === null) sum.missing[i]++;
    else sum.v[i] = (sum.v[i] ?? 0) + v[i]!;
  }
}

/** A column of a sum: zero without any sample, null when no sample reports it. */
export const value = (s: Sum, i: number) => (s.n === 0 ? 0 : s.v[i]);
/** Input total, for ordering and bars. */
export const input = (s: Sum) => s.v[T.total] ?? 0;

// --- local dates, as "YYYY-MM-DD" keys ---
const pad = (n: number) => String(n).padStart(2, "0");
export const dayKey = (d: Date | number) => {
  const x = new Date(d);
  return `${x.getFullYear()}-${pad(x.getMonth() + 1)}-${pad(x.getDate())}`;
};
export const parseDay = (key: string) => {
  const [y, m, d] = key.split("-").map(Number);
  return new Date(y, m - 1, d);
};
export const addDays = (key: string, n: number) => {
  const d = parseDay(key);
  d.setDate(d.getDate() + n);
  return dayKey(d);
};
/** Calendar days from a to b, both included. */
export const span = (a: string, b: string) => {
  const utc = (k: string) => {
    const [y, m, d] = k.split("-").map(Number);
    return Date.UTC(y, m - 1, d);
  };
  return Math.round((utc(b) - utc(a)) / 864e5) + 1;
};

export interface Range {
  from: string | null;
  to: string | null;
}
export const everything: Range = { from: null, to: null };

export const periods = [
  ["7", "Últimos 7 dias"],
  ["30", "Últimos 30 dias"],
  ["mes", "Este mês"],
  ["mesant", "Mês passado"],
  ["90", "Últimos 90 dias"],
  ["all", "Tudo"],
] as const;
export type Period = (typeof periods)[number][0];

export function periodRange(p: Period, now = new Date()): Range {
  const today = dayKey(now);
  if (p === "all") return everything;
  if (p === "mes") return { from: dayKey(new Date(now.getFullYear(), now.getMonth(), 1)), to: today };
  if (p === "mesant")
    return { from: dayKey(new Date(now.getFullYear(), now.getMonth() - 1, 1)), to: dayKey(new Date(now.getFullYear(), now.getMonth(), 0)) };
  return { from: addDays(today, 1 - Number(p)), to: today };
}

// --- data ---
export interface Req {
  session: number;
  ts: number | null;
  day: string | null;
  model: string;
  side: boolean;
  v: (number | null)[];
}

export const kinds = { prompt: 0, toolCall: 1, toolError: 2, compaction: 3 } as const;

export interface Ev {
  session: number;
  ts: number | null;
  day: string | null;
  kind: number;
  tool: string | null;
}

export interface Score {
  value: number;
  flags: { text: string; bad: boolean }[];
  cacheShare: number | null;
  perPrompt: number | null;
}

export interface SessionInfo {
  key: string;
  id: string;
  provider: string;
  account: string;
  /** "provider/account", the account filter. */
  source: string;
  project: string;
  branch: string;
  version: string;
  quota?: { used_percent: number; window_minutes: number; plan?: string };
  requests: Req[];
  events: Ev[];
  models: Set<string>;
  /** Of the whole session, whatever the filters. */
  score: Score;
}

export interface Data {
  sessions: SessionInfo[];
  requests: Req[];
  events: Ev[];
  models: string[];
  projects: string[];
  sources: string[];
  lastDay: string | null;
}

/** The deepest checked root holding dir, else dir itself. */
export function projectOf(dir: string, roots: string[]) {
  let best = "";
  for (const raw of roots) {
    const root = isWindowsPath(raw) ? raw : rootKey(raw);
    if (rootContains(root, dir) && rootKey(root).length > rootKey(best).length) best = root;
  }
  return best || dir || noProject;
}

export const baseName = (path: string) => path.split(/[\\/]/).filter(Boolean).at(-1) ?? path;

const compact = new Intl.NumberFormat("pt-BR", { notation: "compact", maximumFractionDigits: 1 });
const percent = (x: number) => `${(x * 100).toLocaleString("pt-BR", { maximumFractionDigits: 1 })}%`;

/** Heuristic from 0 to 100 over counts only. */
export function score(s: Pick<SessionInfo, "requests" | "events">): Score {
  let total = 0, read = 0, side = 0, peak = 0, informed = false;
  for (const r of s.requests) {
    const t = r.v[T.total] ?? 0;
    total += t;
    read += r.v[T.read] ?? 0;
    informed ||= r.v[T.read] !== null;
    if (r.side) side += t;
    else peak = Math.max(peak, t);
  }
  const count = [0, 0, 0, 0];
  for (const e of s.events) count[e.kind]++;
  const [prompts, calls, errors, compactions] = count;
  const cacheShare = total && informed ? read / total : null;
  const perPrompt = prompts ? total / prompts : null;
  const flags: Score["flags"] = [];
  let off = 0;
  const bad = (points: number, text: string) => {
    off += points;
    flags.push({ text, bad: true });
  };
  if (peak > 180e3) bad(25, `Contexto perto do limite: ${compact.format(peak)}`);
  else if (peak > 140e3) bad(12, `Contexto alto: ${compact.format(peak)}`);
  if (compactions) bad(Math.min(24, compactions * 8), `${compactions} ${compactions > 1 ? "compactações" : "compactação"}`);
  if (total > 5e4 && cacheShare !== null && cacheShare < 0.8) bad(15, `Cache baixo: ${percent(cacheShare)}`);
  if (calls >= 10 && errors / calls > 0.1) bad(15, `Erros de ferramenta: ${errors} de ${calls}`);
  if (perPrompt !== null && perPrompt > 2.5e6) bad(12, `${compact.format(perPrompt)} de input por prompt`);
  if (side > total * 0.3) bad(5, `Subagentes: ${percent(side / total)} do input`);
  if (!flags.length) flags.push({ text: "Sem alertas", bad: false });
  if (cacheShare !== null && cacheShare >= 0.95 && total > 1e5) flags.push({ text: `Cache ${percent(cacheShare)}`, bad: false });
  return { value: Math.max(0, 100 - off), flags, cacheShare, perPrompt };
}

export function buildData(result: Pick<Result, "detail" | "roots">): Data {
  const d = result.detail;
  const sessions: SessionInfo[] = d.sessions.map((s) => ({
    key: `${s.provider}/${s.account}/${s.id}`,
    id: s.id,
    provider: s.provider,
    account: s.account,
    source: `${s.provider}/${s.account}`,
    project: projectOf(s.dir, result.roots),
    branch: s.branch ?? "",
    version: s.version ?? "",
    quota: s.quota,
    requests: [],
    events: [],
    models: new Set(),
    score: { value: 100, flags: [], cacheShare: null, perPrompt: null },
  }));
  const when = (ts: number | null) => ({ ts, day: ts === null ? null : dayKey(ts) });
  const requests: Req[] = d.requests.map(([session, ts, model, side, ...v]) => ({
    session: session!,
    ...when(ts),
    model: model! < 0 ? unknownModel : d.models[model!],
    side: side === 1,
    v,
  }));
  const events: Ev[] = d.events.map(([session, ts, kind, tool]) => ({
    session: session!,
    ...when(ts),
    kind: kind!,
    tool: tool! < 0 ? null : d.tools[tool!],
  }));
  const order = (a: { ts: number | null }, b: { ts: number | null }) => (a.ts ?? Infinity) - (b.ts ?? Infinity);
  requests.sort(order);
  let lastDay: string | null = null;
  for (const r of requests) {
    sessions[r.session].requests.push(r);
    sessions[r.session].models.add(r.model);
    if (r.day && (!lastDay || r.day > lastDay)) lastDay = r.day;
  }
  for (const e of events) sessions[e.session].events.push(e);
  for (const s of sessions) s.score = score(s);
  const used = sessions.filter((s) => s.requests.length);
  const unique = (list: string[]) => [...new Set(list)].sort();
  return {
    sessions,
    requests,
    events,
    models: unique(requests.map((r) => r.model)),
    projects: unique(used.map((s) => s.project)),
    sources: unique(used.map((s) => s.source)),
    lastDay,
  };
}

// --- aggregation ---
export interface Filters {
  project: string;
  model: string;
  source: string;
}
export const noFilters: Filters = { project: "", model: "", source: "" };

/** US$ per million tokens. */
export interface Price {
  i?: number;
  r?: number;
  w?: number;
  o?: number;
  updatedAt?: string;
  updatedDates?: Partial<Record<"i" | "r" | "w" | "o", string>>;
}
export type Prices = Record<string, Price>;

export interface Cost {
  /** null while no sample could be priced. */
  usd: number | null;
  /** Some sample has no price, or a priced value is unavailable. */
  partial: boolean;
}

export function addCost(cost: Cost, r: Req, prices: Prices) {
  const p = prices[r.model];
  if (!p || ![p.i, p.r, p.w, p.o].some((x) => x !== undefined)) {
    cost.partial = true;
    return;
  }
  let usd = 0;
  for (const [price, column] of [[p.i, T.uncached], [p.r, T.read], [p.w, T.write], [p.o, T.output]] as const) {
    if (price === undefined) { if ((r.v[column] ?? 0) > 0 || (r.v[column] === null && column !== T.write)) cost.partial = true; continue; }
    // A source without a cache write counter has no cache writes to charge.
    if (r.v[column] === null) cost.partial ||= column !== T.write;
    else usd += (price * r.v[column]!) / 1e6;
  }
  if ((r.v[T.total] ?? 0) > (r.v[T.uncached] ?? 0) + (r.v[T.read] ?? 0) + (r.v[T.write] ?? 0)) cost.partial = true;
  cost.usd = (cost.usd ?? 0) + usd;
}

export interface Counts {
  prompts: number;
  toolCalls: number;
  toolErrors: number;
  compactions: number;
}
const counters = ["prompts", "toolCalls", "toolErrors", "compactions"] as const;

export interface SessionAgg extends Counts {
  info: SessionInfo;
  sum: Sum;
  first: number | null;
  last: number | null;
  /** Largest input of one request of the main agent. */
  peak: number | null;
  models: Map<string, number>;
  /** Model with the most input. */
  model: string;
  cost: Cost;
}

export interface Agg extends Counts {
  total: Sum;
  requests: Req[];
  days: Map<string, Sum>;
  models: Map<string, Sum>;
  projects: Map<string, Sum & { sessions: Set<number> }>;
  sources: Map<string, Sum>;
  /** Sessions with at least one request in the selection. */
  sessions: SessionAgg[];
  /** Input total by [weekday, hour], Sunday first. */
  heat: number[][];
  peak: number | null;
  cost: Cost;
}

function bucket<V extends Sum>(map: Map<string, V>, key: string, make: () => V): V {
  let s = map.get(key);
  if (!s) map.set(key, (s = make()));
  return s;
}

/**
 * Sums everything between the local days from and to, both included, under the
 * filters. An open range also takes what has no date.
 */
export function agg(data: Data, from: string | null, to: string | null, filters: Filters = noFilters, prices: Prices = {}): Agg {
  const bounded = from !== null || to !== null;
  const inRange = (day: string | null) => !bounded || (day !== null && (from === null || day >= from) && (to === null || day <= to));
  const passes = data.sessions.map(
    (s) => (!filters.project || s.project === filters.project) && (!filters.source || s.source === filters.source),
  );
  const out: Agg = {
    total: emptySum(), requests: [], days: new Map(), models: new Map(), projects: new Map(), sources: new Map(), sessions: [],
    heat: Array.from({ length: 7 }, () => Array(24).fill(0)), peak: null, cost: { usd: null, partial: false },
    prompts: 0, toolCalls: 0, toolErrors: 0, compactions: 0,
  };
  const sessions = new Map<number, SessionAgg>();
  for (const r of data.requests) {
    if (!passes[r.session] || (filters.model && r.model !== filters.model) || !inRange(r.day)) continue;
    const info = data.sessions[r.session];
    let s = sessions.get(r.session);
    if (!s) {
      s = { info, sum: emptySum(), first: null, last: null, peak: null, models: new Map(), model: "",
        cost: { usd: null, partial: false }, prompts: 0, toolCalls: 0, toolErrors: 0, compactions: 0 };
      sessions.set(r.session, s);
    }
    out.requests.push(r);
    addTokens(out.total, r.v);
    addTokens(s.sum, r.v);
    if (r.day) addTokens(bucket(out.days, r.day, emptySum), r.v);
    addTokens(bucket(out.models, r.model, emptySum), r.v);
    addTokens(bucket(out.sources, info.source, emptySum), r.v);
    const project = bucket(out.projects, info.project, () => ({ ...emptySum(), sessions: new Set<number>() }));
    addTokens(project, r.v);
    project.sessions.add(r.session);
    const t = r.v[T.total];
    s.models.set(r.model, (s.models.get(r.model) ?? 0) + (t ?? 0));
    if (r.ts !== null) {
      s.first ??= r.ts;
      s.last = r.ts;
      const d = new Date(r.ts);
      out.heat[d.getDay()][d.getHours()] += t ?? 0;
    }
    if (!r.side && t !== null) {
      s.peak = Math.max(s.peak ?? 0, t);
      out.peak = Math.max(out.peak ?? 0, t);
    }
    addCost(out.cost, r, prices);
    addCost(s.cost, r, prices);
  }
  // Events have no model: under that filter, those of the sessions that used it.
  for (const e of data.events) {
    if (!passes[e.session] || (filters.model && !data.sessions[e.session].models.has(filters.model)) || !inRange(e.day)) continue;
    const counter = counters[e.kind];
    out[counter]++;
    const s = sessions.get(e.session);
    if (s) s[counter]++;
  }
  for (const s of sessions.values()) s.model = [...s.models].sort((a, b) => b[1] - a[1])[0][0];
  out.sessions = [...sessions.values()];
  return out;
}

/** Custo estimado para um conjunto de requisições, mantendo dados parciais. */
export function costOf(requests: Req[], prices: Prices): Cost {
  const result: Cost = { usd: null, partial: false };
  for (const r of requests) addCost(result, r, prices);
  return result;
}

/** Cobertura por requisições completas e por tokens observados cobrados. */
export function priceCoverage(requests: Req[], prices: Prices) {
  let complete = 0, priced = 0, total = 0;
  for (const r of requests) {
    const p = prices[r.model];
    const pairs = [[p?.i, T.uncached], [p?.r, T.read], [p?.w, T.write], [p?.o, T.output]] as const;
    const result = costOf([r], prices);
    if (result.usd !== null && !result.partial) complete++;
    for (const [price, col] of pairs) { const v = r.v[col] ?? 0; total += v; if (price !== undefined) priced += v; }
    total += Math.max(0, (r.v[T.total] ?? 0) - (r.v[T.uncached] ?? 0) - (r.v[T.read] ?? 0) - (r.v[T.write] ?? 0));
  }
  return { requests: requests.length ? complete / requests.length : null, tokens: total ? priced / total : null };
}
