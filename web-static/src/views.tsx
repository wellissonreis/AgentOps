// The tabs that read the current selection. Compare and the session dialog have
// their own files.
import { useState, type ReactNode } from "react";
import { Bar, Bars, Heat, Legend, Meter } from "./charts";
import { addDays, baseName, costOf, input, priceCoverage, span, T, value, type Agg, type Data, type Filters, type Cost, type Prices, type SessionAgg, type SessionInfo, type Sum } from "./data";
import { c, longDay, n, pct, shortDay, stampDay, usd, Value } from "./format";
import { StoredData } from "./Instructions";
import type { Rating, Ratings } from "./local";

export interface ViewProps {
  data: Data;
  /** The period and filters applied. */
  agg: Agg;
  filters: Filters;
  prices: Prices;
  ratings: Ratings;
  open(session: string): void;
  rate(session: string, change: Rating): void;
  setPrices(prices: Prices): void;
  filterProject(project: string): void;
  erase(): void;
  projectLabel(project: string): string;
}

export const series = [
  { name: "Input sem cache", tone: "s-in", column: T.uncached },
  { name: "Cache lido", tone: "s-read", column: T.read },
  { name: "Cache gravado", tone: "s-write", column: T.write },
  { name: "Output", tone: "s-out", column: T.output },
];
/** Input a source did not split into the three parts above. */
const unsplit = (s: Sum) => Math.max(0, input(s) - (s.v[T.uncached] ?? 0) - (s.v[T.read] ?? 0) - (s.v[T.write] ?? 0));
const parts = (s: Sum) => [
  ...series.slice(0, 3).map((x) => ({ name: x.name, tone: x.tone, value: s.v[x.column] ?? 0 })),
  ...(unsplit(s) ? [{ name: "Input não separado", tone: "s-rest", value: unsplit(s) }] : []),
  { name: "Output", tone: "s-out", value: s.v[T.output] ?? 0 },
];

/** Every day from the first to the last with data. */
function dayRows(a: Agg) {
  const keys = [...a.days.keys()].sort();
  if (!keys.length) return [];
  return Array.from({ length: Math.min(span(keys[0], keys.at(-1)!), 1100) }, (_, i) => {
    const key = addDays(keys[0], i);
    return { key, sum: a.days.get(key) };
  });
}

const stacked = (a: Agg) => {
  const rows = dayRows(a);
  const split = rows.map((r) => (r.sum ? unsplit(r.sum) : 0));
  const rest = split.some((v) => v > 0);
  return {
    series: [...series, ...(rest ? [{ name: "Input não separado", tone: "s-rest" }] : [])],
    rows: rows.map((r, i) => ({
      label: shortDay(r.key),
      title: longDay(r.key),
      values: [...series.map((x) => r.sum?.v[x.column] ?? 0), ...(rest ? [split[i]] : [])],
    })),
  };
};

export const Empty = () => (
  <div className="panel empty">
    <p>Nenhum token no período e filtros escolhidos.</p>
    <p>Troque o período ou os filtros acima, ou adicione pastas em <a href="#fontes">Fontes</a>.</p>
  </div>
);

export function Strip({ k, v, s, id }: { k: string; v: ReactNode; s?: ReactNode; id?: string }) {
  return (
    <div className="strip" data-total={id}>
      <div className="k">{k}</div>
      <div className="v">{v}</div>
      {s && <div className="s">{s}</div>}
    </div>
  );
}

export const Score = ({ v }: { v: number }) => (
  <span className={`score${v < 60 ? " bad" : ""}`} title="Nota heurística de 0 a 100">{v}</span>
);

export function SessionName({ s, projectLabel, ts }: { s: SessionInfo; projectLabel(p: string): string; ts: number | null }) {
  return (
    <>
      {stampDay(ts)} · {projectLabel(s.project)} <span className="muted mono">{s.id.slice(0, 8)}</span>
    </>
  );
}

const byInput = <V extends Sum>(map: Map<string, V>) => [...map].sort((a, b) => input(b[1]) - input(a[1]));
export const costText = (v: Cost) => v.usd === null ? "defina preços" : usd(v.usd) + (v.partial ? "*" : "");
const cost = (a: Agg) => costText(a.cost);

export function Overview({ agg: a, open, projectLabel }: ViewProps) {
  const [ranking, setRanking] = useState<"tokens" | "custo">("custo");
  if (!a.total.n) return <Empty />;
  const total = input(a.total);
  const rows = dayRows(a);
  const peak = rows.reduce((best, r) => (r.sum && input(r.sum) > (best?.sum ? input(best.sum) : -1) ? r : best), rows.find((r) => r.sum));
  const sessions = [...a.sessions].sort((x, y) => ranking === "tokens" ? input(y.sum) - input(x.sum) : (y.cost.usd ?? -1) - (x.cost.usd ?? -1));
  const projects = byInput(a.projects);
  const share = (x: number) => (total ? x / total : null);
  const read = value(a.total, T.read);
  const chart = stacked(a);
  return (
    <>
      <h1>
        {c(total)} tokens de input no período{read !== null && `; ${pct(share(read))} vieram do cache`}
      </h1>
      <p className="muted">
        {peak?.sum && `Pico em ${longDay(peak.key)}, com ${c(input(peak.sum))} (${pct(share(input(peak.sum)))} do total). `}
        A maior sessão sozinha consumiu {pct(share(Math.max(...sessions.map((s) => input(s.sum)))))} do input.
      </p>
      <div className="hero">
        <div className="read" data-total="input_total">
          <div className="lbl">Input total · {a.days.size} {a.days.size === 1 ? "dia" : "dias"} com uso</div>
          <div className="big"><Value sum={a.total} column={T.total} compact /></div>
          <div className="lbl">{n(value(a.total, T.total))} tokens</div>
          <Meter parts={parts(a.total)} />
        </div>
        <div className="strips">
          <Strip id="input_uncached" k="Input sem cache" v={<Value sum={a.total} column={T.uncached} compact />} s="enviado sem reuso" />
          <Strip id="cache_read" k="Cache lido" v={<Value sum={a.total} column={T.read} compact />} s={`${pct(read === null ? null : share(read))} do input`} />
          <Strip id="cache_write" k="Cache gravado" v={<Value sum={a.total} column={T.write} compact />} s="novos trechos de contexto" />
          <Strip id="output_total" k="Output" v={<Value sum={a.total} column={T.output} compact />} />
          <Strip id="reasoning_output" k="Raciocínio" v={<Value sum={a.total} column={T.reasoning} compact />} s="contido no output" />
          <Strip id="sessions" k="Sessões" v={<span data-value={a.sessions.length}>{n(a.sessions.length)}</span>} s={`${n(a.prompts)} prompts`} />
          <Strip id="requests" k="Requisições" v={<span data-value={a.total.n}>{n(a.total.n)}</span>} s={`${c(total / a.total.n)} por requisição`} />
          <Strip k="Custo estimado" v={cost(a)} s={a.cost.usd === null ? <a href="#ajustes">defina preços</a> : "pelos preços em Ajustes"} />
        </div>
      </div>
      <div className="panel">
        <div className="head"><h2>Por dia</h2><Legend series={chart.series} /></div>
        <Bars label="Tokens por dia" rows={chart.rows} series={chart.series} />
      </div>
      <div className="grid two">
        <div className="panel">
          <div className="head"><h2>Sessões que mais gastaram</h2><select aria-label="Ranking de sessões" value={ranking} onChange={(e) => setRanking(e.target.value as "tokens" | "custo")}><option value="custo">US$ estimado</option><option value="tokens">Tokens</option></select><a href="#sessoes" className="small">Todas</a></div>
          <table>
            <tbody>
              {sessions.slice(0, 6).map((s) => (
                <tr key={s.info.key}>
                  <td><button className="link" onClick={() => open(s.info.key)}><SessionName s={s.info} projectLabel={projectLabel} ts={s.first} /></button></td>
                  <td className="num">{ranking === "tokens" ? c(value(s.sum, T.total)) : costText(s.cost)}</td>
                  <td className="num"><Score v={s.info.score.value} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="panel">
          <div className="head"><h2>Projetos</h2><a href="#projetos" className="small">Detalhes</a></div>
          <table>
            <tbody>
              {projects.slice(0, 6).map(([p, v]) => (
                <tr key={p}>
                  <td><b>{projectLabel(p)}</b><Bar share={input(v) / (input(projects[0][1]) || 1)} /></td>
                  <td className="num">{c(value(v, T.total))}</td>
                  <td className="num muted">{pct(share(input(v)))}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      <p className="muted small">“—”: não informado pela fonte. “*”: soma parcial (passe o cursor).</p>
    </>
  );
}

const columns = [
  [T.total, "Input total", "input_total"],
  [T.uncached, "Sem cache", "input_uncached"],
  [T.read, "Cache lido", "cache_read"],
  [T.write, "Cache gravado", "cache_write"],
  [T.output, "Output", "output_total"],
] as const;

interface Row {
  id: string;
  name: ReactNode;
  sum: Sum;
  extra?: string;
  onClick?: () => void;
}

function Table({ title, heading, rows, extra }: { title: string; heading: string; rows: Row[]; extra?: string }) {
  const max = Math.max(1, ...rows.map((r) => input(r.sum)));
  return (
    <div className="scroll">
      <table aria-label={title}>
        <thead>
          <tr>
            <th>{heading}</th>
            <th className="plot" aria-label="Proporção" />
            {columns.map(([, label]) => <th key={label} className="num">{label}</th>)}
            {extra && <th className="num">{extra}</th>}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id} data-row={r.id} className={r.onClick ? "click" : undefined} onClick={r.onClick}>
              <th scope="row">{r.name}</th>
              <td className="plot"><Bar share={input(r.sum) / max} /></td>
              {columns.map(([column, , field]) => <td key={field} className="num" data-field={field}><Value sum={r.sum} column={column} /></td>)}
              {extra && <td className="num">{r.extra}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const metrics = [
  ["stack", "Composição"],
  ["input", "Input total"],
  ["output", "Output"],
  ["write", "Cache gravado"],
  ["cost", "Custo estimado"],
] as const;
const single = {
  input: { name: "Input total", tone: "s-read", column: T.total },
  output: { name: "Output", tone: "s-out", column: T.output },
  write: { name: "Cache gravado", tone: "s-write", column: T.write },
};

export function Usage({ agg: a, prices, data, open, projectLabel }: ViewProps) {
  const [selectedDay, setSelectedDay] = useState<string | null>(null);
  const [metric, setMetric] = useState<(typeof metrics)[number][0]>("stack");
  if (!a.total.n) return <Empty />;
  const rows = dayRows(a);
  const dailyCost = new Map<string, number[]>();
  if (metric === "cost") for (const r of a.requests) {
    if (!r.day) continue;
    const values = dailyCost.get(r.day) ?? [0, 0, 0, 0];
    const fields = ["i", "r", "w", "o"] as const;
    series.forEach((x, i) => { values[i] += (r.v[x.column] ?? 0) * (prices[r.model]?.[fields[i]] ?? 0) / 1e6; });
    dailyCost.set(r.day, values);
  }
  const chart =
    metric === "stack"
      ? stacked(a)
      : metric === "cost" ? { series, rows: rows.map((r) => ({ label: shortDay(r.key), title: longDay(r.key), values: dailyCost.get(r.key) ?? [0, 0, 0, 0] })) }
      : {
          series: [single[metric]],
          rows: rows.map((r) => ({ label: shortDay(r.key), title: longDay(r.key), values: [r.sum?.v[single[metric].column] ?? 0] })),
        };
  return (
    <>
      <h1>Consumo de tokens</h1>
      <p className="muted">Dias e horas no horário local. Contagens observadas nos logs; não são a fatura do provedor.</p>
      <div className="panel">
        <div className="head">
          <h2>Série diária</h2>
          <div className="seg" role="group" aria-label="Métrica">
            {metrics.map(([k, label]) => <button key={k} aria-pressed={metric === k} onClick={() => setMetric(k)}>{label}</button>)}
          </div>
        </div>
        <Legend series={chart.series} />
        <Bars label="Série diária" rows={chart.rows} series={chart.series} onSelect={(i) => setSelectedDay(rows[i].key)} />
        {metric === "cost" && <p className="muted">US$ estimados por tipo; valores parciais quando faltam preços ou dados. Selecione um dia para ver as sessões.</p>}
        {selectedDay && <div><h3>Sessões em {longDay(selectedDay)}</h3>{a.sessions.filter(s => a.requests.some(r => r.day === selectedDay && data.sessions[r.session] === s.info)).map(s => <p key={s.info.key}><button className="link" onClick={() => open(s.info.key)}><SessionName s={s.info} projectLabel={projectLabel} ts={s.first} /></button> · custo estimado {costText(costOf(a.requests.filter(r => r.day === selectedDay && data.sessions[r.session] === s.info), prices))}</p>)}</div>}
      </div>
      <div className="panel">
        <h2>Por dia</h2>
        <Table title="Por dia" heading="Dia" rows={rows.filter((r) => r.sum).reverse().map((r) => ({ id: r.key, name: longDay(r.key), sum: r.sum! }))} />
      </div>
      <div className="panel">
        <h2>Por modelo</h2>
        <Table title="Por modelo" heading="Modelo" rows={byInput(a.models).map(([k, v]) => ({ id: k, name: k, sum: v }))} />
      </div>
      <div className="panel">
        <h2>Por conta</h2>
        <Table title="Por conta" heading="Provedor / conta" rows={byInput(a.sources).map(([k, v]) => ({ id: k, name: k, sum: v }))} />
      </div>
      <div className="panel">
        <h2>Quando você usa</h2>
        <p className="muted small">Input total por dia da semana e hora.</p>
        <Heat cells={a.heat} />
      </div>
    </>
  );
}

const orders = {
  cost: ["Maior custo estimado", (s: SessionAgg) => -(s.cost.usd ?? -1)],
  input: ["Mais input", (s: SessionAgg) => -input(s.sum)],
  recent: ["Mais recentes", (s: SessionAgg) => -(s.first ?? 0)],
  score: ["Pior nota", (s: SessionAgg) => s.info.score.value],
  output: ["Mais output", (s: SessionAgg) => -(s.sum.v[T.output] ?? 0)],
  peak: ["Maior contexto", (s: SessionAgg) => -(s.peak ?? 0)],
} as const;

export function Sessions({ agg: a, open, projectLabel }: ViewProps) {
  const [query, setQuery] = useState("");
  const [order, setOrder] = useState<keyof typeof orders>("input");
  const [all, setAll] = useState(false);
  if (!a.sessions.length) return <Empty />;
  const q = query.toLowerCase();
  const key = orders[order][1];
  const list = a.sessions
    .filter((s) => !q || [s.info.project, s.info.id, s.model, s.info.source, s.info.branch].join(" ").toLowerCase().includes(q))
    .sort((x, y) => key(x) - key(y));
  return (
    <>
      <h1>{n(a.sessions.length)} {a.sessions.length === 1 ? "sessão" : "sessões"}</h1>
      <p className="muted">Clique numa sessão para ver o contexto requisição a requisição, ferramentas e alertas.</p>
      <div className="filters">
        <label className="grow">
          Buscar
          <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="projeto, ID, modelo, conta, branch" />
        </label>
        <label>
          Ordenar
          <select value={order} onChange={(e) => setOrder(e.target.value as keyof typeof orders)}>
            {Object.entries(orders).map(([k, [label]]) => <option key={k} value={k}>{label}</option>)}
          </select>
        </label>
      </div>
      <div className="panel">
        <div className="scroll">
          <table aria-label="Sessões">
            <thead>
              <tr>
                <th>Sessão</th><th>Modelo</th><th className="num">Prompts</th><th className="num">Input total</th><th className="num">Output</th>
                <th className="num">Custo estimado</th><th className="num">Cache</th><th className="num">Maior contexto</th><th className="num">Nota</th>
              </tr>
            </thead>
            <tbody>
              {(all ? list : list.slice(0, 40)).map((s) => (
                <tr key={s.info.key} data-row={s.info.key} className="click" onClick={() => open(s.info.key)}>
                  <th scope="row">
                    <button className="link"><SessionName s={s.info} projectLabel={projectLabel} ts={s.first} /></button>
                    <div className="muted small">{s.info.source}{s.info.branch && ` · ${s.info.branch}`}</div>
                  </th>
                  <td className="small">{s.model}</td>
                  <td className="num">{n(s.prompts)}</td>
                  <td className="num" data-field="input_total"><Value sum={s.sum} column={T.total} /></td>
                  <td className="num"><Value sum={s.sum} column={T.output} /></td>
                  <td className="num">{costText(s.cost)}</td>
                  <td className="num">{pct(input(s.sum) && s.sum.v[T.read] !== null ? s.sum.v[T.read]! / input(s.sum) : null)}</td>
                  <td className="num">{c(s.peak)}</td>
                  <td className="num"><Score v={s.info.score.value} /></td>
                </tr>
              ))}
              {!list.length && <tr><td colSpan={9} className="empty">Nada encontrado.</td></tr>}
            </tbody>
          </table>
        </div>
        {!all && list.length > 40 && <p><button onClick={() => setAll(true)}>Mostrar todas ({list.length})</button></p>}
      </div>
    </>
  );
}

export function Stars({ session, rating, rate }: { session: string; rating?: Rating; rate: ViewProps["rate"] }) {
  return (
    <span className="stars" role="group" aria-label="Avaliação">
      {[1, 2, 3, 4, 5].map((i) => (
        <button
          key={i}
          className={(rating?.v ?? 0) >= i ? "on" : ""}
          aria-pressed={(rating?.v ?? 0) >= i}
          aria-label={`${i} estrela${i > 1 ? "s" : ""}`}
          onClick={() => rate(session, { v: rating?.v === i ? 0 : i })}
        >
          ★
        </button>
      ))}
    </span>
  );
}

export const Flags = ({ s }: { s: SessionInfo }) => (
  <div>
    {s.score.flags.map((f) => <span key={f.text} className={`tag ${f.bad ? "warn" : "ok"}`}>{f.text}</span>)}
  </div>
);

const views = [["all", "Todas"], ["alerts", "Com alertas"], ["pending", "Sem avaliação"]] as const;

export function Rated({ agg: a, ratings, rate, open, projectLabel }: ViewProps) {
  const [view, setView] = useState<(typeof views)[number][0]>("all");
  const all = a.sessions;
  if (!all.length) return <Empty />;
  const stars = (s: SessionAgg) => ratings[s.info.key]?.v ?? 0;
  const rated = all.filter(stars);
  const alerts = all.filter((s) => s.info.score.value < 60);
  const perPrompt = (list: SessionAgg[]) => {
    const prompts = list.reduce((x, s) => x + s.prompts, 0);
    return prompts ? list.reduce((x, s) => x + input(s.sum), 0) / prompts : null;
  };
  const good = perPrompt(rated.filter((s) => stars(s) >= 4));
  const bad = perPrompt(rated.filter((s) => stars(s) <= 2));
  const average = (list: SessionAgg[], of: (s: SessionAgg) => number) => (list.length ? list.reduce((x, s) => x + of(s), 0) / list.length : null);
  const mine = average(rated, stars);
  const categories = new Map<string, SessionAgg[]>();
  for (const s of all) { const category = ratings[s.info.key]?.tag; if (category && stars(s)) categories.set(category, [...(categories.get(category) ?? []), s]); }
  const list = (view === "alerts" ? alerts : view === "pending" ? all.filter((s) => !stars(s)) : [...all]).sort(
    (x, y) => x.info.score.value - y.info.score.value || input(y.sum) - input(x.sum),
  );
  return (
    <>
      <h1>Avalie suas conversas</h1>
      <p className="muted">
        A nota automática (0–100) desconta contexto alto, compactações, cache baixo, erros de ferramenta e input excessivo por prompt; vale para a
        sessão inteira. As estrelas, etiquetas e notas são suas e ficam só neste navegador.
      </p>
      <div className="strips">
        <Strip k="Avaliadas" v={`${n(rated.length)} de ${n(all.length)}`} />
        <Strip k="Média das suas notas" v={mine === null ? "—" : `${mine.toLocaleString("pt-BR", { maximumFractionDigits: 1 })} ★`} />
        <Strip k="Com alertas" v={n(alerts.length)} s="nota automática abaixo de 60" />
        <Strip k="Nota automática média" v={n(average(all, (s) => s.info.score.value))} />
      </div>
      <div className="panel" data-testid="per-prompt">
        <h2>Input por prompt: bem × mal avaliadas</h2>
        <div className="strips">
          <Strip k="Bem avaliadas (4–5 ★)" v={c(good)} />
          <Strip k="Mal avaliadas (1–2 ★)" v={c(bad)} />
        </div>
        <p className="muted">
          {good !== null && bad !== null
            ? `Sessões que você avaliou mal gastaram ${c(bad)} de input por prompt, contra ${c(good)} nas bem avaliadas.`
            : "Avalie algumas sessões boas e ruins para comparar o gasto por prompt entre elas."}
        </p>
      </div>
      <div className="panel"><h2>Custo estimado por categoria</h2><p className="muted">Compare tarefas com a mesma etiqueta; são necessárias ao menos 3 avaliações por categoria. * indica custo parcial.</p>
        {[...categories].map(([tag, items]) => <p key={tag}><b>{tag}</b>: {items.length < 3 ? `${items.length} avaliações; mínimo 3` : items.map(s => `${s.info.id.slice(0, 8)}: ${costText(s.cost)}`).join(" · ")}</p>)}
        {!categories.size && <p>Defina uma etiqueta e avalie pelo menos 3 sessões da mesma categoria.</p>}
      </div>
      <div className="seg" role="group" aria-label="Mostrar">
        {views.map(([k, label]) => <button key={k} aria-pressed={view === k} onClick={() => setView(k)}>{label}</button>)}
      </div>
      <div className="cards">
        {list.slice(0, 60).map((s) => (
          <div className="card" key={s.info.key}>
            <Score v={s.info.score.value} />
            <div>
              <button className="link" onClick={() => open(s.info.key)}><b><SessionName s={s.info} projectLabel={projectLabel} ts={s.first} /></b></button>
              <div className="small muted">{c(value(s.sum, T.total))} de input · {n(s.prompts)} {s.prompts === 1 ? "prompt" : "prompts"} · {s.model}</div>
              <Flags s={s.info} />
              {ratings[s.info.key]?.tag && <div className="small">Etiqueta: {ratings[s.info.key].tag}</div>}
              {ratings[s.info.key]?.note && <div className="small">“{ratings[s.info.key].note}”</div>}
            </div>
            <div className="right"><Stars session={s.info.key} rating={ratings[s.info.key]} rate={rate} /></div>
          </div>
        ))}
        {!list.length && <div className="panel empty">Nada aqui.</div>}
      </div>
      {list.length > 60 && <p className="muted small">Mostrando 60 de {n(list.length)}. Use os filtros para refinar.</p>}
    </>
  );
}

export function Projects({ agg: a, data, prices, filterProject, projectLabel }: ViewProps) {
  if (!a.projects.size) return <Empty />;
  const total = input(a.total);
  return (
    <>
      <h1>{a.projects.size} {a.projects.size === 1 ? "projeto" : "projetos"} no período</h1>
      <p className="muted">Clique num projeto para filtrar todas as abas por ele. O percentual de tokens usa o input total do recorte atual; a participação de custo usa o custo estimado disponível no recorte atual, inclusive quando parcial.</p>
      <div className="panel">
        <Table
          title="Projetos"
          heading="Projeto"
          extra="Sessões · % do input · custo estimado · % do custo · custo estimado/sessão"
          rows={byInput(a.projects).map(([p, v]) => ({
            id: p,
            name: (
              <>
                <button className="link"><b>{projectLabel(p) === p ? p : baseName(p)}</b></button>
                <div className="mono muted">{p}</div>
              </>
            ),
            sum: v,
            extra: (() => { const pc = costOf(a.requests.filter(r => data.sessions[r.session].project === p), prices); return `${n(v.sessions.size)} · ${pct(total ? input(v) / total : null)} · ${costText(pc)} · ${pct(a.cost.usd && pc.usd !== null ? pc.usd / a.cost.usd : null)} · ${costText({ usd: pc.usd === null ? null : pc.usd / v.sessions.size, partial: pc.partial })}`; })(),
            onClick: () => filterProject(p),
          }))}
        />
      </div>
    </>
  );
}

const priceColumns = [["i", "Input sem cache"], ["r", "Cache lido"], ["w", "Cache gravado"], ["o", "Output"]] as const;

export function Settings({ data, agg: a, prices, setPrices, erase }: ViewProps) {
  return (
    <>
      <h1>Ajustes</h1>
      <div className="panel">
        <h2>Preços por modelo</h2>
        <p className="muted">
          Em US$ por milhão de tokens, pela tabela do seu plano ou da API. Em branco, o custo não é calculado. “*” no custo: há requisições sem
          preço ou sem o campo.
        </p>
        <p className="muted">Estimativa com tarifas manuais fixas; faixas de contexto e duração de cache (5 min / 1 h) não são identificadas nos dados disponíveis. Cache gravado ausente é aproximado como zero. Cobertura do recorte: {pct(priceCoverage(a.requests, prices).requests)} das requisições completas e {pct(priceCoverage(a.requests, prices).tokens)} dos tokens observados com preço.</p>
        <div className="scroll">
          <table aria-label="Preços">
            <thead>
              <tr><th>Modelo / fonte / vigência</th>{priceColumns.map(([k, label]) => <th key={k} className="num">{label}</th>)}</tr>
            </thead>
            <tbody>
              {data.models.map((m) => (
                <tr key={m}>
                  <th scope="row">{m}<div className="muted small">Manual · {prices[m]?.updatedAt ? `preenchido em ${new Date(prices[m].updatedAt!).toLocaleDateString("pt-BR")}` : "vigência não registrada"}<br />Cobertura no recorte: {pct(priceCoverage(a.requests.filter(r => r.model === m), prices).requests)} das requisições · {pct(priceCoverage(a.requests.filter(r => r.model === m), prices).tokens)} dos tokens</div></th>
                  {priceColumns.map(([k, label]) => (
                    <td key={k} className="num">
                      <input
                        type="number" min="0" step="0.01" aria-label={`${label} de ${m}`} value={prices[m]?.[k] ?? ""}
                        onChange={(e) => setPrices({ ...prices, [m]: { ...prices[m], [k]: e.target.value === "" ? undefined : Math.max(0, Number(e.target.value)), updatedDates: { ...prices[m]?.updatedDates, [k]: new Date().toISOString() } } })}
                      />
                      <div className="muted small">Manual · {prices[m]?.updatedDates?.[k] ? `preenchido em ${new Date(prices[m].updatedDates![k]!).toLocaleDateString("pt-BR")}` : "vigência não registrada"}</div>
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
      <div className="panel">
        <h2>Dados locais</h2>
        <StoredData />
        <p>
          <button onClick={erase}>Apagar dados lembrados</button>{" "}
          <span className="muted small">Apaga o resultado lembrado e também os preços, dias e intervalos comparados e avaliações deste navegador.</span>
        </p>
      </div>
    </>
  );
}
