// The Markdown the user takes to an AI of their choice. It is built here and
// goes nowhere by itself. Numbers are those of agg/summary; no typed notes,
// paths or error texts. The conversations are added by conversationExport.ts.
import { change, dayHeadline, dayNames, indicators, missing, summary, type Days, type Format } from "./compare";
import { counters } from "./Coverage";
import { addDays, agg, dayKey, input, periodRange, periods, T, value, type Data, type Filters, type Period, type Prices, type SessionAgg, type Sum } from "./data";
import { n, pct, usd } from "./format";
import type { Ratings } from "./local";
import type { Result } from "./types";

export const topSessions = 10;
const dayRowsLimit = 92;

export interface ExportInput {
  data: Data;
  result: Result;
  period: Period;
  filters: Filters;
  prices: Prices;
  ratings: Ratings;
  /** The day × day comparison on screen. */
  days: Days;
  projectLabel(project: string): string;
  now?: Date;
  /** Narrows the metrics to chosen days (comparison) in place of the period. */
  only?: { label: string; days?(day: string): boolean };
  /** Conversations follow; or why they do not. */
  question?: string;
  conversations?: boolean;
  conversationsError?: string;
}

/** Sessions of the selection, the largest input first. */
export const largest = (sessions: SessionAgg[], count = Infinity) => [...sessions].sort((a, b) => input(b.sum) - input(a.sum)).slice(0, count);

/** The data of the chosen days only. */
export function onDays(data: Data, days: (day: string) => boolean): Data {
  const keep = (r: { day: string | null }) => r.day !== null && days(r.day);
  return { ...data, requests: data.requests.filter(keep), events: data.events.filter(keep) };
}

const cell = (v: string) => v.replace(/[\r\n]+/g, " ").replace(/\|/g, "\\|");
const table = (head: string[], rows: string[][]) =>
  [head, head.map(() => "---"), ...rows].map((r) => `| ${r.map(cell).join(" | ")} |`).join("\n");
/** "—" is not informed; "*" a partial sum. */
const tokens = (s: Sum, column: number) => {
  const v = value(s, column);
  return v === null ? "—" : `${n(v)}${s.missing[column] ? "*" : ""}`;
};
const share = (part: number | null, whole: number | null) => (part === null || !whole ? "—" : pct(part / whole));
const exact: Record<Format, (x: number | null) => string> = { tokens: n, count: n, percent: pct, score: n, usd };
const plural = (count: number, one: string, many: string) => `${n(count)} ${count === 1 ? one : many}`;

const flagKind = (text: string) =>
  /^\d+ compactaç/.test(text) ? "Compactações" : text.endsWith("input por prompt") ? "Muito input por prompt" : text.replace(/:.*$/, "");

/** Repeated folder names are labeled by full path on the page: keeps the last two parts. */
export const shortLabel = (label: string) => (label.includes("/") ? label.split("/").filter(Boolean).slice(-2).join("/") : label);

export const analysisRequest = "Analise meu consumo de tokens e conversas do AgentOps e me mostre onde posso melhorar.";

export function exportMarkdown(x: ExportInput): string {
  const { data, result, filters, prices, ratings, days, now = new Date() } = x;
  const projectLabel = (p: string) => shortLabel(x.projectLabel(p));
  const range = periodRange(x.only ? "all" : x.period, now);
  const a = agg(x.only?.days ? onDays(data, x.only.days) : data, range.from, range.to, filters, prices);
  const total = value(a.total, T.total);
  const label = x.only?.label ?? periods.find(([k]) => k === x.period)![1];
  const out: string[] = [];
  const section = (title: string, ...blocks: string[]) => out.push(`## ${title}`, ...blocks);

  out.push(
    x.question ?? analysisRequest,
    "# AgentOps — tokens dos meus agentes de código",
    `Gerado em ${now.toLocaleString("pt-BR")} no navegador; a página não envia nada. “—” = não informado pela fonte (não é zero); “*” = soma parcial. Contagens observadas nos logs; não são a fatura do provedor.`,
  );
  section(
    "Período e filtros",
    table(["Item", "Valor"], [
      ["Período", range.from ? `${label} (${range.from} a ${range.to})` : label],
      ["Projeto", filters.project ? projectLabel(filters.project) : "Todos"],
      ["Modelo", filters.model || "Todos"],
      ["Conta", filters.source || "Todas"],
    ]),
  );

  const scores = a.sessions.map((s) => s.info.score.value);
  section(
    "Totais",
    table(["Métrica", "Valor"], [
      ["Input total", tokens(a.total, T.total)],
      ["Input sem cache", tokens(a.total, T.uncached)],
      ["Cache lido", tokens(a.total, T.read)],
      ["Cache gravado", tokens(a.total, T.write)],
      ["Output", tokens(a.total, T.output)],
      ["Raciocínio (contido no output)", tokens(a.total, T.reasoning)],
      ["Requisições", n(a.total.n)],
      ["Sessões", n(a.sessions.length)],
      ["Dias com uso", n(a.days.size)],
      ["Prompts", n(a.prompts)],
      ["Chamadas de ferramenta", n(a.toolCalls)],
      ["Erros de ferramenta", n(a.toolErrors)],
      ["Compactações", n(a.compactions)],
      ["Maior contexto de uma requisição", n(a.peak)],
      ["Custo estimado", a.cost.usd === null ? "— (sem preços informados)" : `${usd(a.cost.usd)}${a.cost.partial ? "*" : ""}`],
    ]),
  );

  const read = value(a.total, T.read);
  const rest = total === null ? null : Math.max(0, total - (a.total.v[T.uncached] ?? 0) - (a.total.v[T.read] ?? 0) - (a.total.v[T.write] ?? 0));
  section(
    "Composição do cache",
    table(["Parte do input", "Tokens", "% do input"], [
      ...([["Input sem cache", T.uncached], ["Cache lido", T.read], ["Cache gravado", T.write]] as const).map(([name, column]) => [
        name, tokens(a.total, column), share(value(a.total, column), total),
      ]),
      ...(rest ? [["Input não separado pela fonte", n(rest), share(rest, total)]] : []),
    ]),
    `Fatia do input vinda do cache: ${share(read, total)}.`,
  );

  const first = agg(data, days.a, days.a, filters, prices);
  const second = agg(data, days.b, days.b, filters, prices);
  const A = summary(first, days.a, days.a);
  const B = summary(second, days.b, days.b);
  const names = dayNames(days);
  section(
    "Dia × Dia",
    `${dayHeadline(days, A, B)} Dias ${days.a} e ${days.b}, com os filtros de projeto, modelo e conta (o período acima não se aplica). Variação: de ${names[0]} para ${names[1]}.`,
    table(["Indicador", ...names, "Variação"], indicators.map(({ key, label, format, worse }) => [
      label,
      ...([[A[key], first], [B[key], second]] as const).map(([v, of]) => `${exact[format](v)}${missing(of, key) ? "*" : ""}`),
      change(A[key], B[key], worse, format === "percent").text,
    ])),
  );

  // The day before may be outside the period.
  const every = agg(data, null, null, filters).days;
  const before = (day: string) => {
    const s = every.get(day);
    return s ? value(s, T.total) : 0;
  };
  const used = [...a.days.keys()].sort();
  section(
    "Dia a dia",
    used.length > dayRowsLimit ? `Os ${dayRowsLimit} dias com uso mais recentes, de ${used.length}.` : "Dias com uso no período.",
    table(["Dia", "Input total", "Output", "Cache lido", "% cache", "Requisições", "vs dia anterior"], used.slice(-dayRowsLimit).map((day) => {
      const s = a.days.get(day)!;
      return [day, tokens(s, T.total), tokens(s, T.output), tokens(s, T.read), share(value(s, T.read), value(s, T.total)), n(s.n),
        change(before(addDays(day, -1)), value(s, T.total), 1).text];
    })),
  );

  const stamp = (ts: number | null) => (ts === null ? "sem data" : dayKey(ts));
  const top = largest(a.sessions, topSessions);
  section(
    "Sessões que mais gastaram",
    `Até ${topSessions}, por input no período; sem texto.`,
    table(
      ["#", "Início", "Projeto", "Sessão", "Conta", "Modelo principal", "Input", "Output", "% cache", "Requisições", "Prompts", "Maior contexto", "Compactações", "Erros/chamadas", "Nota", "Minha avaliação"],
      top.map((s, i) => {
        const rating = ratings[s.info.key];
        return [
          String(i + 1), stamp(s.first), projectLabel(s.info.project), s.info.id.slice(0, 8), s.info.source, s.model,
          tokens(s.sum, T.total), tokens(s.sum, T.output), share(value(s.sum, T.read), value(s.sum, T.total)), n(s.sum.n), n(s.prompts),
          n(s.peak), n(s.compactions), `${n(s.toolErrors)}/${n(s.toolCalls)}`, String(s.info.score.value),
          [rating?.v ? `${rating.v}★` : "", rating?.tag ?? ""].filter(Boolean).join(" ") || "—",
        ];
      }),
    ),
  );

  const kinds = new Map<string, number>();
  for (const s of a.sessions) for (const f of s.info.score.flags) if (f.bad) kinds.set(flagKind(f.text), (kinds.get(flagKind(f.text)) ?? 0) + 1);
  const worst = a.sessions.filter((s) => s.info.score.value < 60).sort((p, q) => p.info.score.value - q.info.score.value);
  section(
    "Alertas e nota automática",
    "Nota de 0 a 100 sobre a sessão inteira (não só o período): desconta contexto acima de 140 mil, compactações, cache abaixo de 80%, mais de 10% de erros de ferramenta, mais de 2,5 milhões de input por prompt e subagentes acima de 30% do input.",
    `Nota média: ${scores.length ? n(scores.reduce((p, q) => p + q, 0) / scores.length) : "—"}. Sessões abaixo de 60: ${n(worst.length)}.`,
    kinds.size ? table(["Alerta", "Sessões"], [...kinds].sort((p, q) => q[1] - p[1]).map(([k, v]) => [k, n(v)])) : "Sem alertas.",
    ...(worst.length
      ? [worst.slice(0, topSessions).map((s) => `- ${s.info.id.slice(0, 8)} (nota ${s.info.score.value}): ${s.info.score.flags.filter((f) => f.bad).map((f) => f.text).join("; ")}`).join("\n")]
      : []),
  );

  const { report } = result;
  const day = (ts?: string) => (ts ? dayKey(Date.parse(ts)) : "—");
  const failed = result.errors.length;
  section(
    "Cobertura e lacunas",
    "De toda a análise, sem os filtros acima.",
    [
      ...report.coverage.map((c) =>
        `- ${c.provider}/${c.account}: ${c.available ? `${n(c.events)} eventos, ${n(c.sessions)} sessões, ${n(c.usage_samples)} amostras de uso, ${day(c.first_ts)} a ${day(c.last_ts)}` : "sem dados nos projetos marcados"}`),
      ...result.runs.map((r) => {
        const gaps = Object.entries(counters).filter(([k]) => r.summary[k] > 0).map(([k, text]) => `; ${r.summary[k]} ${text}`);
        return `- ${r.provider}/${r.account}: ${r.summary.Files ?? 0} arquivos${gaps.join("")}`;
      }),
      `- Eventos sem data (entram só em “Tudo”): ${report.quality.undated_included}; amostras cumulativas não somadas: ${report.quality.cumulative_samples_not_summed}; uso sem amostra: ${report.quality.usage_events_without_sample}; resets: ${report.quality.counter_resets}; tokens não atribuídos: ${n(report.quality.unattributed_total_tokens)}`,
      ...(failed ? [`- ${plural(failed, "fonte com falha", "fontes com falha")}: os totais estão incompletos.`] : []),
      "- Só entram os projetos marcados e os logs selecionados; o contexto interno dos agentes não é capturado.",
    ].join("\n"),
  );

  if (x.conversationsError) section("Conversas", `Conversas não incluídas: ${x.conversationsError}`);

  section(
    "Perguntas sugeridas",
    [
      "Responda só com base nos dados acima, dizendo o que não dá para concluir.",
      "",
      "1. Onde está o maior desperdício de input e o que eu deveria mudar primeiro?",
      "2. A composição do cache indica bom reaproveitamento? O que pode estar derrubando a taxa?",
      `3. O que explica a diferença entre ${names[0]} e ${names[1]}?`,
      "4. Quais das maiores sessões valeria ter dividido, compactado antes ou reiniciado?",
      "5. Os alertas, compactações e erros de ferramenta apontam algum hábito a mudar?",
      ...(x.conversations ? ["6. Pelas conversas, como eu poderia pedir as mesmas coisas gastando menos?"] : []),
    ].join("\n"),
  );
  return `${out.join("\n\n")}\n`;
}
