// FIXTURE: dados fictícios, usados somente por testes. Nunca em modo real.
import type { AlertsReport, CompareReport, Overview, Preview, SessionList, Tokens } from "./api";

export const tokens: Tokens = {
  samples: 1,
  input_total: 1000,
  input_uncached: 400,
  cache_read: 600,
  cache_write: null,
  output_total: null,
  reasoning_output: null,
};

const group = {
  events: 3,
  sessions: 1,
  messages: 2,
  tool_calls: 1,
  tool_results: 1,
  tool_items: 0,
  observed_bytes: 10,
  tokens,
};

const query = { project: "FIXTURE", period: "7d", timezone: "America/Sao_Paulo", from_utc: null, to_utc_exclusive: null };

export const overview: Overview = {
  query,
  totals: group,
  by_day: [{ ...group, key: "2026-11-26" }],
  by_account: [],
  by_model: [],
  by_agent: [],
  tools: [],
  coverage: [
    { provider: "claude", account: "claude2", available: true, events: 3, sessions: 1, usage_samples: 1 },
    { provider: "codex", account: "codex", available: false, events: 0, sessions: 0, usage_samples: 0 },
  ],
  quality: {
    undated_included: 0,
    undated_excluded: 0,
    cumulative_samples_not_summed: 0,
    usage_events_without_sample: 0,
    content_withheld: {},
  },
  tasks: {
    available: false,
    list: [],
    summary: null,
    correlation: {
      events: 3,
      unattributed: 3,
      usage_samples: 1,
      usage_samples_attributed: 0,
      sessions: 1,
      sessions_linked_to_a_task: 0,
    },
    definitions: {},
  },
};

export const sessionList: SessionList = {
  query,
  pagination: { page: 1, page_size: 25, total: 30 },
  sessions: [
    {
      ...group,
      session_id: "fixture-session",
      source_session_id: "fixture-source",
      provider: "claude",
      account: "claude2",
      models: [],
      agents: [],
    },
  ],
};

export const preview: Preview = {
  token: "fixture-token",
  forensic: true,
  packages: ["agentops-FIXTURE.zip"],
  events: 3,
  sessions: 1,
  contents: 1,
  content_bytes: 10,
  redactions: {},
  withheld: {},
  first_ts: "",
  last_ts: "",
  tasks: 0,
  instruction_snapshots: 0,
};

const unseen = { n: 0, median: null, min: null, max: null };

export const compareReport: CompareReport = {
  query,
  cohorts: {
    by: "strategy",
    min_sample: 5,
    tasks: 1,
    excluded_scope_change: 0,
    comparable_strata: [],
    warnings: [{ code: "small_sample", message: "FIXTURE: amostra insuficiente" }],
    rows: [
      {
        complexity: "simple",
        key: "tdd",
        tasks: 1,
        accepted: 1,
        first_attempt_acceptance: { count: 1, of: 1, rate: 1, low: 0.21, high: 1 },
        rework: { count: 0, of: 1, rate: 0, low: 0, high: 0.79 },
        cycle_ms: unseen,
        input_tokens_per_accept: { n: 0, mean: null },
        output_tokens_per_accept: { n: 0, mean: null },
        small_sample: true,
      },
    ],
  },
  periods: null,
  coverage: { usage_samples: 1, usage_samples_attributed: 0 },
  note: "FIXTURE",
};

const rule = { definition: "FIXTURE", evaluated: 0, missing: 0, total_alerts: 0, alerts: [] };

export const alertsReport: AlertsReport = {
  query,
  events: 3,
  alerts: {
    note: "FIXTURE",
    rules: [
      {
        ...rule,
        rule: "tool_repetition",
        status: "alert",
        evaluated: 5,
        total_alerts: 1,
        alerts: [
          { subject: "fixture Bash", value: 5, limit: 5, denominator: 5, evidence: "FIXTURE evidência", session_id: "fixture-session" },
        ],
      },
      { ...rule, rule: "waiting", status: "insufficient_data" },
    ],
  },
};
