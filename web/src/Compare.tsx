import { useState } from "react";
import type { CompareReport, CompareRow, Filters, Interval, PeriodSide, Spread } from "./api";
import { url, useApi } from "./api";
import { Card, Status, Table, compact, duration, num } from "./ui";

const percent = (v: number) => `${Math.round(v * 100)}%`;

function interval(r: Interval): string {
  if (r.rate === null || r.low === null || r.high === null) return "indisponível";
  return `${r.count}/${r.of} (${percent(r.low)}–${percent(r.high)})`;
}

function spread(s: Spread): string {
  if (s.median === null) return "indisponível";
  return `${duration(s.median)} [${duration(s.min)}–${duration(s.max)}] n=${s.n}`;
}

const dimensions = [["strategy", "estratégia"], ["model", "modelo"], ["complexity", "complexidade"]];

export function Compare({ filters, reload }: { filters: Filters; reload: number }) {
  const [by, setBy] = useState("strategy");
  const state = useApi<CompareReport>(url("/api/compare", filters, { by }), reload);
  return (
    <>
      <p>
        <label>
          comparar por{" "}
          <select value={by} onChange={(e) => setBy(e.target.value)}>
            {dimensions.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
          </select>
        </label>
      </p>
      <Status state={state}>{(d) => <CompareView d={d} />}</Status>
    </>
  );
}

function row(r: CompareRow) {
  return [
    r.complexity,
    r.small_sample ? <span>{r.key} <strong className="warn">amostra pequena</strong></span> : r.key,
    num(r.tasks),
    num(r.accepted),
    interval(r.first_attempt_acceptance),
    interval(r.rework),
    spread(r.cycle_ms),
    `${compact(r.input_tokens_per_accept.mean)} (n=${r.input_tokens_per_accept.n}/${r.accepted})`,
    `${compact(r.output_tokens_per_accept.mean)} (n=${r.output_tokens_per_accept.n}/${r.accepted})`,
  ];
}

const sides: [string, (s: PeriodSide) => string][] = [
  ["eventos", (s) => num(s.events)],
  ["sessões (com uso)", (s) => `${num(s.sessions)} (${num(s.sessions_with_usage)})`],
  ["tokens de entrada", (s) => compact(s.tokens.input_total)],
  ["tokens de saída", (s) => compact(s.tokens.output_total)],
  ["fichas instrumentadas", (s) => num(s.instrumented_tasks)],
  ["entregas aceitas", (s) => num(s.accepted)],
  ["retrabalho", (s) => (s.rework.of ? `${s.rework.count}/${s.rework.of}` : "indisponível")],
  ["cycle P50", (s) => duration(s.cycle_p50_ms)],
  ["entrada por entrega", (s) => `${compact(s.input_tokens_per_accept)} (n=${s.accepted_with_usage}/${s.accepted})`],
];

export function CompareView({ d }: { d: CompareReport }) {
  const c = d.cohorts;
  return (
    <>
      <Card title="Coortes, separadas por complexidade">
        {c.warnings.map((w) => <p key={w.code} className="notice">{w.message}</p>)}
        <p className="muted">
          {num(c.tasks)} fichas; {num(c.excluded_scope_change)} excluídas por mudança de escopo; mínimo de {c.min_sample}{" "}
          aceitas por coorte; uso atribuído em {num(d.coverage.usage_samples_attributed)} de {num(d.coverage.usage_samples)} amostras.
          {c.comparable_strata.length > 0 && ` Comparáveis: ${c.comparable_strata.join(", ")}.`}
        </p>
        <Table
          head={["complexidade", "coorte", "fichas", "aceitas", "1ª tentativa (IC 95%)", "retrabalho (IC 95%)", "cycle mediano [faixa]", "entrada/aceite", "saída/aceite"]}
          empty="Nenhuma ficha instrumentada neste recorte: não há o que comparar (indisponível, não zero)."
          rows={c.rows.map(row)}
        />
        <p className="muted">{d.note}.</p>
      </Card>
      <Card title="Período atual × anterior de mesma duração">
        {!d.periods ? (
          <p className="muted">Indisponível: escolha um período com início e fim.</p>
        ) : (
          <>
            {d.periods.warnings.map((w) => <p key={w.code} className="notice">{w.message}</p>)}
            <Table
              head={["medida", "atual", "anterior"]}
              empty=""
              rows={sides.map(([label, f]) => [label, f(d.periods!.current), f(d.periods!.previous)])}
            />
          </>
        )}
      </Card>
    </>
  );
}
