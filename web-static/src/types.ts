// Shapes of the cmd/agentops-wasm API (agentopsRun). Reading rules (parsers,
// deduplication) live in the core; the page only selects and adds its numbers.
export type Provider = "claude" | "codex";

export const tokenFields = ["input_total", "input_uncached", "cache_read", "cache_write", "output_total", "reasoning_output"] as const;
export type TokenField = (typeof tokenFields)[number];

export type Tokens = Record<TokenField, number | null> & { samples: number; missing?: Partial<Record<TokenField, number>> };

export interface Group {
  key?: string;
  events: number;
  sessions: number;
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
}

export interface Report {
  totals: Group;
  by_day: Group[];
  by_account: Group[];
  by_model: Group[];
  by_session: Session[];
  coverage: { provider: string; account: string; available: boolean; events: number; sessions: number; usage_samples: number; first_ts?: string; last_ts?: string }[];
  quality: {
    undated_included: number;
    cumulative_samples_not_summed: number;
    usage_events_without_sample: number;
    counter_resets: number;
    unattributed_total_tokens: number;
  };
}

/** Metadata of cmd/agentops-wasm/detail.go: labels, counts and times, no text. */
export interface DetailSession {
  id: string;
  provider: string;
  account: string;
  /** Working directory; "" when not observed. */
  dir: string;
  branch?: string;
  version?: string;
  /** Last share of a plan window reported by the source; not tokens. */
  quota?: { used_percent: number; window_minutes: number; plan?: string };
}

export interface Detail {
  models: string[];
  tools: string[];
  sessions: DetailSession[];
  /** [session, ts ms|null, model|-1, subagent, input total, uncached, cache read, cache write, output, reasoning] */
  requests: (number | null)[][];
  /** [session, ts ms|null, kind, tool|-1]; kind: 0 prompt, 1 tool call, 2 tool error, 3 compaction */
  events: (number | null)[][];
}

export interface Request {
  include_detail?: boolean;
  projects: { slug: string; roots: string[]; content_policy: "metadata"; sources: { provider: Provider; account: string }[] }[];
  claude_dir?: string;
  claude_account?: string;
  codex_home?: string;
  codex_account?: string;
}

/** Counters of one run, with the Go field names. */
export type Summary = Record<string, number>;

export interface Response {
  claude?: Summary;
  codex?: Summary;
  errors?: string[];
  reports: Record<string, Report>;
  detail?: Detail;
}

export interface Result {
  report: Report;
  detail: Detail;
  /** Roots that were checked; a session belongs to the deepest one holding it. */
  roots: string[];
  runs: { provider: Provider; account: string; summary: Summary }[];
  errors: string[];
}

/** API of agentopsReadSession (cmd/agentops-wasm/read.go): sanitized text, held in memory only. */
export interface SessionRef {
  provider: string;
  account: string;
  id: string;
}

export interface Limits {
  /** Limit of each message: bytes, or characters when message_chars is set. */
  message_bytes?: number;
  message_chars?: number;
  /** Bytes of all of them. */
  total_bytes: number;
  /** Include tool calls, maybe by name only; leave subagents out. */
  tools: boolean;
  tool_names_only?: boolean;
  main_only: boolean;
}

export interface ReadRequest extends Limits {
  projects: Request["projects"];
  sources: { provider: Provider; account: string; dir: string }[];
  sessions: SessionRef[];
}

export interface Message {
  ts?: string;
  role: "user" | "assistant" | "tool";
  tool?: string;
  text: string;
  /** Truncated: bytes, or characters under message_chars. */
  cut?: number;
  side?: boolean;
}

export interface Transcript extends SessionRef {
  found: boolean;
  messages: Message[];
  /** Messages left out by the total limit. */
  omitted?: number;
}

export interface ReadResponse {
  sessions: Transcript[];
  errors?: string[];
}
