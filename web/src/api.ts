import { useEffect, useState } from "react";

// Shapes of the local API. Every number is computed by the server.
export interface Tokens {
  samples: number;
  input_total: number | null;
  input_uncached: number | null;
  cache_read: number | null;
  cache_write: number | null;
  output_total: number | null;
  reasoning_output: number | null;
  missing?: Record<string, number>;
}

export interface Group {
  key?: string;
  events: number;
  sessions: number;
  messages: number;
  tool_calls: number;
  tool_results: number;
  tool_items: number;
  observed_bytes: number;
  first_ts?: string;
  last_ts?: string;
  tokens: Tokens;
}

export interface Session extends Group {
  session_id: string;
  source_session_id: string;
  provider: string;
  account: string;
  models: string[];
  agents: string[];
}

export interface Echo {
  project: string;
  period: string;
  timezone: string;
  from_utc: string | null;
  to_utc_exclusive: string | null;
}

export interface Page {
  page: number;
  page_size: number;
  total: number;
}

export interface Coverage {
  provider: string;
  account: string;
  available: boolean;
  events: number;
  sessions: number;
  usage_samples: number;
  first_ts?: string;
  last_ts?: string;
}

export interface TaskItem {
  task_id: string;
  state: string;
  complexity: string;
  strategy: string;
  created_at?: string;
  accepted_at?: string;
  lead_ms: number | null;
  cycle_ms: number | null;
  attempts: number;
  tokens: Tokens;
}

export interface Percentiles {
  n: number;
  p50_ms: number | null;
  p95_ms: number | null;
}

export interface Ratio {
  count: number;
  of: number;
  rate: number | null;
}

export interface TaskSummary {
  instrumented_tasks: number;
  accepted: number;
  lead: Percentiles;
  cycle: Percentiles;
  first_attempt_acceptance: Ratio;
  rework: Ratio;
  tokens_per_accept: {
    accepted: number;
    accepted_with_usage: number;
    input_total: number | null;
    output_total: number | null;
  };
  attributed_tokens: Tokens;
  unattributed_tokens: Tokens;
  human_interventions: number;
}

export interface Overview {
  query: Echo;
  totals: Group;
  by_day: Group[];
  by_account: Group[];
  by_model: Group[];
  by_agent: Group[];
  tools: { provider: string; tool: string; level: string; started: number; completed: number; errors: number }[];
  coverage: Coverage[];
  quality: {
    undated_included: number;
    undated_excluded: number;
    cumulative_samples_not_summed: number;
    usage_events_without_sample: number;
    content_withheld: Record<string, number>;
  };
  tasks: {
    available: boolean;
    list: TaskItem[];
    summary: TaskSummary | null;
    correlation: {
      events: number;
      unattributed: number;
      usage_samples: number;
      usage_samples_attributed: number;
      sessions: number;
      sessions_linked_to_a_task: number;
    };
    definitions: Record<string, string>;
  };
}

export interface SessionList {
  query: Echo;
  pagination: Page;
  sessions: Session[];
}

export interface ShownEvent {
  event_id: string;
  ts?: string;
  kind: string;
  status?: string;
  quality: string;
  agent?: string;
  model?: string;
  tool?: unknown;
  observed_bytes?: number;
  usage?: { input_total: number | null; cache_read: number | null; output_total: number | null; sample_kind: string };
  content?: { text: string; original_bytes: number; omitted_bytes?: number; redactions?: string[] };
  content_withheld?: string;
}

export interface SessionDetail {
  query: Echo;
  content_policy: string;
  session: Session;
  pagination: Page;
  events: ShownEvent[];
}

export interface TaskDetail {
  query: Echo;
  task: {
    task_id: string;
    state: string;
    lead_ms: number | null;
    cycle_ms: number | null;
    reopens: number;
    rework_cause?: string;
    human_interventions: number;
    tokens: Tokens;
    phases: Record<string, { wall_ms: number | null; sum_ms: number | null; intervals: number; incomplete: number }>;
    attempts: { attempt_id: string; agent?: string; model?: string; first_ts?: string; last_ts?: string; outcome?: string }[];
    timeline: {
      event_id: string;
      ts?: string;
      kind: string;
      status?: string;
      attempt_id?: string;
      agent?: string;
      quality: string;
      outside_selection?: boolean;
    }[];
  };
}

export interface ContextReport {
  query: Echo;
  counts: {
    file_reads: number;
    reads_without_path: number;
    rereads: Record<string, number>;
    exact_duplicate_groups: number;
    memory_calls: number;
    repeated_memory_queries: number;
    compactions: number;
  };
  listed_limit: number;
  note: string;
  sources: { name: string; status: string; count: number; note: string }[];
  rereads: { session_id: string; path: string; range?: string; class: string; after_compaction: boolean }[];
  duplicates: { sha256: string; count: number; bytes_each: number | null }[];
  compactions: { session_id: string; ts?: string; pre_tokens: number | null; post_tokens: number | null }[];
  memory_calls: { session_id: string; tool: string; status?: string; latency_ms: number | null; response_bytes: number | null }[];
}

export interface Preview {
  token: string;
  forensic: boolean;
  packages: string[];
  events: number;
  sessions: number;
  contents: number;
  content_bytes: number;
  redactions: Record<string, number>;
  withheld: Record<string, number>;
  first_ts: string;
  last_ts: string;
  tasks: number;
  instruction_snapshots: number;
}

export interface Interval extends Ratio {
  low: number | null;
  high: number | null;
}

export interface Spread {
  n: number;
  median: number | null;
  min: number | null;
  max: number | null;
}

export interface Warning {
  code: string;
  message: string;
}

export interface CompareRow {
  complexity: string;
  key: string;
  tasks: number;
  accepted: number;
  first_attempt_acceptance: Interval;
  rework: Interval;
  cycle_ms: Spread;
  input_tokens_per_accept: { n: number; mean: number | null };
  output_tokens_per_accept: { n: number; mean: number | null };
  small_sample: boolean;
}

export interface PeriodSide {
  events: number;
  sessions: number;
  sessions_with_usage: number;
  tokens: Tokens;
  instrumented_tasks: number;
  accepted: number;
  rework: Ratio;
  cycle_p50_ms: number | null;
  input_tokens_per_accept: number | null;
  accepted_with_usage: number;
}

export interface CompareReport {
  query: Echo;
  cohorts: {
    by: string;
    min_sample: number;
    tasks: number;
    excluded_scope_change: number;
    rows: CompareRow[];
    comparable_strata: string[];
    warnings: Warning[];
  };
  periods: { current: PeriodSide; previous: PeriodSide; warnings: Warning[] } | null;
  coverage: { usage_samples: number; usage_samples_attributed: number };
  note: string;
}

export interface AlertRule {
  rule: string;
  status: string;
  definition: string;
  evaluated: number;
  missing: number;
  total_alerts: number;
  alerts: {
    subject: string;
    value: number;
    limit: number;
    denominator: number;
    evidence: string;
    session_id?: string;
    task_id?: string;
  }[];
}

export interface AlertsReport {
  query: Echo;
  events: number;
  alerts: { rules: AlertRule[]; note: string };
}

export interface Meta {
  version: string;
  project: string;
  projects: { slug: string; content_policy: string; sources: { provider: string; account: string }[] }[];
  models: string[];
  agents: string[];
  default_period: string;
  default_timezone: string;
}

export interface Filters {
  project: string;
  period: string;
  from: string;
  to: string;
  provider: string;
  account: string;
  model: string;
  agent: string;
}

export const emptyFilters: Filters = {
  project: "",
  period: "7d",
  from: "",
  to: "",
  provider: "",
  account: "",
  model: "",
  agent: "",
};

// activeFilters drops empty values; explicit dates replace the named period.
export function activeFilters(f: Filters): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(f)) {
    if (v) out[k] = v;
  }
  if (out.from || out.to) delete out.period;
  return out;
}

export function url(path: string, f: Filters, extra: Record<string, string | number> = {}): string {
  const q = new URLSearchParams(activeFilters(f));
  for (const [k, v] of Object.entries(extra)) q.set(k, String(v));
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}

export async function problem(res: Response): Promise<Error> {
  try {
    const body = await res.json();
    if (typeof body.error === "string") return new Error(body.error);
  } catch {
    // Not JSON: report the status only.
  }
  return new Error(`erro HTTP ${res.status}`);
}

export interface Loaded<T> {
  data?: T;
  error?: string;
  loading: boolean;
}

// useApi keeps the previous data of the same URL while reloading.
export function useApi<T>(path: string, reload = 0): Loaded<T> {
  const [state, setState] = useState<Loaded<T> & { path?: string }>({ loading: true });
  useEffect(() => {
    const abort = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    fetch(path, { signal: abort.signal })
      .then(async (res) => {
        if (!res.ok) throw await problem(res);
        const data = (await res.json()) as T;
        setState({ data, path, loading: false });
      })
      .catch((e: Error) => {
        if (!abort.signal.aborted) setState({ error: e.message, path, loading: false });
      });
    return () => abort.abort();
  }, [path, reload]);
  // Data of another URL must not be shown under the new one.
  return state.path === path ? state : { loading: true };
}
