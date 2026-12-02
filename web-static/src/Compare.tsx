import { Fragment, useState } from "react";
import { Bars, Swatch } from "./charts";
import {
  comparisonHeadline, aligned, breakdown, change, costChange, costContributions, dayDetail, dayNames, dayPeriods, dayRows, defaultDays, indicators, missing,
  intervalLabel, ordered, preset, presets, referenceDay, storedDays, storedIntervals, summary, swap, validDay,
  type Change, type DayPeriod, type Days, type Intervals, type Summary,
} from "./compare";
import { addDays, agg, type Agg, type Data, type Filters, type Prices } from "./data";
import { c, dayLabel, formats, longDay, n, pct, usd } from "./format";
import { read, write } from "./local";
import type { ViewProps } from "./views";

const modes = [["dia", "Dia × Dia"], ["periodos", "Comparar períodos"]] as const;
type Mode = (typeof modes)[number][0];

/** Keeps what is being typed; only a complete date is applied. */
function DateInput({ label, value, onChange }: { label: string; value: string; onChange(v: string): void }) {
  const [draft, setDraft] = useState({ value, text: value });
  if (draft.value !== value) setDraft({ value, text: value });
  return (
    <input
      type="date" aria-label={label} value={draft.text}
      onChange={(e) => {
        setDraft({ value, text: e.target.value });
        if (validDay(e.target.value)) onChange(e.target.value);
      }}
    />
  );
}

const range = (from: string, to: string) => (from === to ? dayLabel(from) : `${dayLabel(from)} a ${dayLabel(to)}`);
const Delta = ({ d }: { d: Change }) => <td className={`num ${d.tone}`} data-col="d">{d.text}</td>;

interface IndicatorsProps {
  A: Summary;
  B: Summary;
  a: Agg;
  b: Agg;
  columns: [string, string];
  /** Says which way the change goes, when the columns do not. */
  direction?: string;
}

function Indicators({ A, B, a, b, columns, direction }: IndicatorsProps) {
  return (
    <div className="panel">
      <h2>Indicadores</h2>
      <div className="scroll">
        <table aria-label="Indicadores" className="tight">
          <thead>
            <tr><th>Indicador</th><th className="num">{columns[0]}</th><th className="num">{columns[1]}</th><th className="num">Variação</th></tr>
          </thead>
          <tbody>
            {indicators.map(({ key, label, format, worse }) => (
              <Fragment key={key}>
              {(["total", "requests", "perPrompt"].includes(key)) && <tr><th colSpan={4}>{key === "total" ? "Tokens e contexto" : key === "requests" ? "Atividade" : "Métricas normalizadas"}</th></tr>}
              <tr key={key} data-row={key}>
                <th scope="row">{label}</th>
                {([["a", A[key], a], ["b", B[key], b]] as const).map(([col, v, of]) => {
                  const without = missing(of, key);
                  return (
                    <td
                      key={col} className="num" data-col={col} data-value={v ?? undefined}
                      title={v === null ? "não informado" : without ? `${n(v)} · soma parcial: ${without} de ${of.total.n} amostras sem o campo` : String(v)}
                    >
                      {v === null && key === "costPrompt" && !of.prompts ? "sem prompts" : v === null && format === "usd" ? "defina preços" : formats[format](v)}
                      {without || (format === "usd" && v !== null && of.cost.partial) ? "*" : ""}
                    </td>
                  );
                })}
                <Delta d={(key === "costPrompt" || key === "perPrompt") && (!A.prompts || !B.prompts) ? { text: "sem prompts", tone: "" } : format === "usd" && (A[key] === null || B[key] === null) ? { text: "defina preços", tone: "" } : A[key] === 0 && format !== "percent" ? { text: "sem base em A", tone: "" } : change(A[key], B[key], worse, format === "percent")} />
              </tr>
              </Fragment>
            ))}
          </tbody>
        </table>
      </div>
      <p className="muted small">
        {direction}
        Vermelho: piorou (mais gasto, menos cache ou nota menor). Azul: melhorou. “*”: soma parcial.
        {(a.cost.partial && A.cost !== null) || (b.cost.partial && B.cost !== null) ? " O custo é parcial: há requisições sem preço." : ""}
      </p>
    </div>
  );
}


function CostComparison({ data, filters, prices, i, a, b, A, B }: { data: Data; filters: Filters; prices: Prices; i: Intervals; a: Agg; b: Agg; A: Summary; B: Summary }) {
  const contributions = costContributions(data, i, filters, prices);
  const partial = a.cost.partial || b.cost.partial;
  const display = (v: number | null, aggregate: Agg, prompt = false) => v === null
    ? prompt && !aggregate.prompts ? "sem prompts" : "defina preços"
    : `${usd(v)}${aggregate.cost.partial ? "*" : ""}`;
  const metrics = [["Custo estimado total", A.cost, B.cost, false], ["Custo estimado por dia", A.costDaily, B.costDaily, false], ["Custo estimado por prompt", A.costPrompt, B.costPrompt, true]] as const;
  return <section className="panel">
    <h2>Custo estimado: B em relação a A</h2>
    <p><b>{costChange(A.cost, B.cost)}</b>{partial ? " · custo parcial*" : ""}</p>
    <div className="scroll"><table aria-label="Custos estimados"><thead><tr><th>Métrica</th><th>A</th><th>B</th><th>B − A</th><th>Variação</th></tr></thead><tbody>
      {metrics.map(([label, av, bv, prompt]) => <tr key={label}><th>{label}</th><td>{display(av, a, prompt)}</td><td>{display(bv, b, prompt)}</td><td>{av === null || bv === null ? "—" : usd(bv - av)}</td><td>{prompt && (!a.prompts || !b.prompts) ? "sem prompts" : costChange(av, bv)}</td></tr>)}
    </tbody></table></div>
    <p className="muted small">Média diária: A ÷ {A.days} {A.days === 1 ? "dia" : "dias"} do período; B ÷ {B.days} {B.days === 1 ? "dia" : "dias"} do período. Contam todos os dias corridos do intervalo, inclusive sem uso.</p>
    {partial && <p className="notice">* Custo parcial: faltam preços ou dados. As contribuições não reconciliam o custo total real.</p>}
    <div className="grid two">{([["models", "Por modelo"], ["sessions", "Por sessão (10 maiores e demais)"], ["tokens", "Por tipo de token"]] as const).map(([key, title]) => <div key={key}>
      <h3>{title}</h3><div className="scroll"><table aria-label={`Contribuição ${title.toLowerCase()}`}><thead><tr><th>Grupo</th><th>A estimado</th><th>B estimado</th><th>Contribuição B − A</th></tr></thead><tbody>
      {contributions[key].map(row => <tr key={row.key}><th scope="row">{row.key}</th><td>{usd(row.a)}</td><td>{usd(row.b)}</td><td>{usd(row.delta)}</td></tr>)}
      {!contributions[key].length && <tr><td colSpan={4}>Sem custo calculável; defina preços.</td></tr>}
      </tbody></table></div></div>)}</div>
  </section>;
}

export function Compare(props: ViewProps) {
  const [mode, setMode] = useState<Mode>(() => (read<string>("cmpMode", "dia") === "periodos" ? "periodos" : "dia"));
  return (
    <>
      <div className="seg" role="group" aria-label="Modo de comparação">
        {modes.map(([id, label]) => (
          <button
            key={id} aria-pressed={mode === id}
            onClick={() => {
              setMode(id);
              write("cmpMode", id);
            }}
          >
            {label}
          </button>
        ))}
      </div>
      {mode === "dia" ? <ByDay {...props} /> : <ByPeriod {...props} />}
    </>
  );
}

function ByDay({ data, filters, prices }: ViewProps) {
  const [chosen, setChosen] = useState<Days | null>(storedDays);
  const [period, setPeriod] = useState<DayPeriod>("30");
  // Without a choice of the user, the default follows the data.
  const days = chosen ?? defaultDays(data);
  const apply = (next: Days) => {
    setChosen(next);
    write("cmpDays", next);
  };
  const a = agg(data, days.a, days.a, filters, prices);
  const b = agg(data, days.b, days.b, filters, prices);
  const A = summary(a, days.a, days.a);
  const B = summary(b, days.b, days.b);
  const names = dayNames(days);
  const rows = dayRows(data, period, referenceDay(data.lastDay), filters);
  const pick = (next: Days) => {
    apply(next);
    document.documentElement.scrollTop = 0;
  };
  const card = (key: keyof Days, name: string, s: Summary, tone: string) => (
    <div className="panel day" role="group" aria-label={name}>
      <div className="lbl"><Swatch tone={tone} /> {key.toUpperCase()} · {name} · {longDay(days[key])}</div>
      <div className="stepper">
        <button aria-label={`${name}: um dia antes`} onClick={() => apply({ ...days, [key]: addDays(days[key], -1) })}>◀</button>
        <DateInput label={name} value={days[key]} onChange={(v) => apply({ ...days, [key]: v })} />
        <button aria-label={`${name}: um dia depois`} onClick={() => apply({ ...days, [key]: addDays(days[key], 1) })}>▶</button>
      </div>
      {s.requests ? (
        <>
          <div className="big" data-total={`day_${key}`} data-value={s.total ?? undefined} title={n(s.total)}>{c(s.total)}</div>
          <div className="muted small">de input</div>
          <div>Output {c(s.output)} · cache {pct(s.cacheShare)} · {n(s.requests)} {s.requests === 1 ? "requisição" : "requisições"}</div>
        </>
      ) : (
        <div className="big muted">sem uso</div>
      )}
    </div>
  );
  return (
    <>
      <h1>{comparisonHeadline(A, B, { a1: days.a, a2: days.a, b1: days.b, b2: days.b }, true, [a.cost.partial, b.cost.partial])}</h1>
      <p data-testid="detail">{dayDetail(days, A, B)}</p>
      <p className="muted small">Os filtros de projeto, modelo e conta valem aqui.</p>
      <div className="versus">
        {card("a", "Primeiro dia", A, "s-a")}
        <button aria-label="Trocar os dias" onClick={() => apply({ a: days.b, b: days.a })}>⇄ Trocar</button>
        {card("b", "Segundo dia", B, "s-b")}
      </div>
      <CostComparison data={data} filters={filters} prices={prices} i={{ a1: days.a, a2: days.a, b1: days.b, b2: days.b }} a={a} b={b} A={A} B={B} />
      <Indicators A={A} B={B} a={a} b={b} columns={names} direction={`Variação: de ${names[0]} para ${names[1]}. `} />
      <div className="panel">
        <div className="head">
          <h2>Dia a dia</h2>
          <select aria-label="Dias mostrados" value={period} onChange={(e) => setPeriod(e.target.value as DayPeriod)}>
            {dayPeriods.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
          </select>
        </div>
        <p className="muted small">
          Clique num dia para compará-lo com o anterior. Vermelho: gastou mais input que no dia anterior; azul: menos. Os dias contam até hoje, ou
          até o último dia com dados.
        </p>
        <div className="scroll">
          <table aria-label="Dia a dia" className="tight daily">
            <thead>
              <tr><th>Dia</th><th className="num">Input total</th><th className="num">Output</th><th className="num">% cache</th><th className="num">vs anterior</th></tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.day} data-row={r.day} className="click" onClick={() => pick({ a: r.previous, b: r.day })}>
                  <th scope="row"><button className="link">{longDay(r.day)}</button></th>
                  <td className="num" data-col="total" data-value={r.total ?? undefined} title={n(r.total)}>{r.used ? c(r.total) : "sem uso"}</td>
                  <td className="num" data-col="output" data-value={r.output ?? undefined} title={n(r.output)}>{r.used ? c(r.output) : "—"}</td>
                  <td className="num" data-col="cache" data-value={r.cacheShare ?? undefined}>{pct(r.cacheShare)}</td>
                  <Delta d={r.change} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </>
  );
}

function ByPeriod({ data, filters, prices, projectLabel }: ViewProps) {
  const ref = referenceDay(data.lastDay);
  const [chosen, setChosen] = useState<Intervals>(() => storedIntervals() ?? preset("7d", referenceDay(data.lastDay)));
  const apply = (next: Intervals) => {
    setChosen(next);
    write("cmp", next);
  };
  const i = ordered(chosen);
  // A date being edited may pass the other end: the inputs keep what was typed.
  const set = (key: keyof Intervals) => (v: string) => apply({ ...chosen, [key]: v });
  const { a, b, days } = aligned(data, i, filters, prices);
  const A = summary(a, i.a1, i.a2);
  const B = summary(b, i.b1, i.b2);
  const labels: [string, string] = [intervalLabel(i.a1, i.a2), intervalLabel(i.b1, i.b2)];
  const daily = change(A.daily, B.daily, 1);
  const plural = (count: number) => `${n(count)} ${count === 1 ? "dia" : "dias"}`;
  const tables = [["models", "Por modelo", "Modelo"], ["projects", "Por projeto", "Projeto"]] as const;
  return (
    <>
      <h1>{comparisonHeadline(A, B, i, false, [a.cost.partial, b.cost.partial])}</h1>
      <p className="muted">
        A: {range(i.a1, i.a2)} ({plural(A.days)}) · B: {range(i.b1, i.b2)} ({plural(B.days)}). Os filtros de projeto, modelo e conta valem aqui.
      </p>
      {A.days !== B.days && <p className="notice" data-testid="sizes">Intervalos de tamanhos diferentes: compare pela média diária.</p>}
      <div className="panel">
        <div className="seg wrapping" role="group" aria-label="Atalhos">
          {presets.map(([k, label]) => <button key={k} onClick={() => apply(preset(k, ref))}>{label}</button>)}
        </div>
        <div className="intervals">
          <fieldset>
            <legend><Swatch tone="s-a" /> Intervalo A</legend>
            <DateInput label="Início de A" value={chosen.a1} onChange={set("a1")} /> a <DateInput label="Fim de A" value={chosen.a2} onChange={set("a2")} />
          </fieldset>
          <button onClick={() => apply(swap(chosen))} aria-label="Trocar A e B">⇄ Trocar</button>
          <fieldset>
            <legend><Swatch tone="s-b" /> Intervalo B</legend>
            <DateInput label="Início de B" value={chosen.b1} onChange={set("b1")} /> a <DateInput label="Fim de B" value={chosen.b2} onChange={set("b2")} />
          </fieldset>
        </div>
        <p className="muted small">Os atalhos contam a partir de hoje, ou do último dia com dados se não houver dados até hoje. Semanas começam na segunda.</p>
      </div>
      <div className="hero">
        <div className="read">
          <div className="lbl">Média diária de input</div>
          <div className="pair">
            <div data-total="daily_a"><div className="lbl"><Swatch tone="s-a" /> {labels[0]}</div><div className="big" data-value={A.daily ?? undefined}>{c(A.daily)}</div></div>
            <div data-total="daily_b"><div className="lbl"><Swatch tone="s-b" /> {labels[1]}</div><div className="big" data-value={B.daily ?? undefined}>{c(B.daily)}</div></div>
          </div>
          <div className="lbl">
            {!A.daily || daily.text === "—" ? `Sem base de comparação em ${labels[0]}` : <>Variação: <b className={daily.tone}>{daily.text}</b></>}
          </div>
        </div>
        <div className="panel">
          <div className="head"><h2>Dia a dia, alinhado</h2><span className="legend"><span><Swatch tone="s-a" /> {labels[0]}</span><span><Swatch tone="s-b" /> {labels[1]}</span></span></div>
          <p className="muted small">Dia 1 de {labels[0]} ao lado do dia 1 de {labels[1]}.</p>
          <Bars
            label={`Input por dia, ${labels[0]} e ${labels[1]}`}
            height={220}
            grouped
            series={[{ name: labels[0], tone: "s-a" }, { name: labels[1], tone: "s-b" }]}
            rows={days.map((d, k) => ({
              label: `D${k + 1}`,
              title: `Dia ${k + 1}`,
              values: [d.a, d.b],
              tip: (
                <>
                  <b>Dia {k + 1}</b>
                  <div>{labels[0]} · {d.dayA ? dayLabel(d.dayA) : "—"}: {d.dayA ? n(d.a) : "—"}</div>
                  <div>{labels[1]} · {d.dayB ? dayLabel(d.dayB) : "—"}: {d.dayB ? n(d.b) : "—"}</div>
                </>
              ),
            }))}
          />
        </div>
      </div>
      <CostComparison data={data} filters={filters} prices={prices} i={i} a={a} b={b} A={A} B={B} />
      <Indicators A={A} B={B} a={a} b={b} columns={labels} />
      <div className="grid two">
        {tables.map(([by, title, heading]) => {
          const rows = breakdown(a, b, by);
          return (
            <div className="panel" key={by}>
              <h2>{title}</h2>
              <p className="muted small">Input total.</p>
              <div className="scroll">
                <table aria-label={title}>
                  <thead><tr><th>{heading}</th><th className="num">{labels[0]}</th><th className="num">{labels[1]}</th><th className="num">Variação</th></tr></thead>
                  <tbody>
                    {rows.map((r) => (
                      <tr key={r.key} data-row={r.key}>
                        <th scope="row" title={r.key}>{by === "projects" ? projectLabel(r.key) : r.key}</th>
                        <td className="num" data-col="a" data-value={r.a ?? undefined}>{n(r.a)}</td>
                        <td className="num" data-col="b" data-value={r.b ?? undefined}>{n(r.b)}</td>
                        <Delta d={change(r.a, r.b, 1)} />
                      </tr>
                    ))}
                    {!rows.length && <tr><td colSpan={4} className="muted">Nada nos intervalos.</td></tr>}
                  </tbody>
                </table>
              </div>
            </div>
          );
        })}
      </div>
    </>
  );
}
