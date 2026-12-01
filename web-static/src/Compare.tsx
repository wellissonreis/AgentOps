import { useState } from "react";
import { Bars, Swatch } from "./charts";
import {
  aligned, breakdown, change, dayDetail, dayHeadline, dayNames, dayPeriods, dayRows, defaultDays, headline, indicators, missing,
  ordered, preset, presets, referenceDay, summary, swap, validDay,
  type Change, type DayPeriod, type Days, type Intervals, type Summary,
} from "./compare";
import { addDays, agg, type Agg } from "./data";
import { c, dayLabel, formats, longDay, n, pct } from "./format";
import { read, write } from "./local";
import type { ViewProps } from "./views";

const stored = (): Intervals | null => {
  const v = read<Intervals | null>("cmp", null);
  return v && [v.a1, v.a2, v.b1, v.b2].every(validDay) ? v : null;
};
const storedDays = (): Days | null => {
  const v = read<Days | null>("cmpDays", null);
  return v && validDay(v.a) && validDay(v.b) ? v : null;
};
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
              <tr key={key} data-row={key}>
                <th scope="row">{label}</th>
                {([["a", A[key], a], ["b", B[key], b]] as const).map(([col, v, of]) => {
                  const without = missing(of, key);
                  return (
                    <td
                      key={col} className="num" data-col={col} data-value={v ?? undefined}
                      title={v === null ? "não informado" : without ? `${n(v)} · soma parcial: ${without} de ${of.total.n} amostras sem o campo` : String(v)}
                    >
                      {formats[format](v)}
                      {without ? "*" : ""}
                    </td>
                  );
                })}
                <Delta d={change(A[key], B[key], worse, format === "percent")} />
              </tr>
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
      <div className="lbl"><Swatch tone={tone} /> {name} · {longDay(days[key])}</div>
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
      <h1>{dayHeadline(days, A, B)}</h1>
      <p data-testid="detail">{dayDetail(days, A, B)}</p>
      <p className="muted small">Os filtros de projeto, modelo e conta valem aqui.</p>
      <div className="versus">
        {card("a", "Primeiro dia", A, "s-a")}
        <button aria-label="Trocar os dias" onClick={() => apply({ a: days.b, b: days.a })}>⇄ Trocar</button>
        {card("b", "Segundo dia", B, "s-b")}
      </div>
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
  const [chosen, setChosen] = useState<Intervals>(() => stored() ?? preset("7d", referenceDay(data.lastDay)));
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
  const daily = change(A.daily, B.daily, 1);
  const plural = (count: number) => `${n(count)} ${count === 1 ? "dia" : "dias"}`;
  const tables = [["models", "Por modelo", "Modelo"], ["projects", "Por projeto", "Projeto"]] as const;
  return (
    <>
      <h1>{headline(A, B)}</h1>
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
            <div data-total="daily_a"><div className="lbl"><Swatch tone="s-a" /> A</div><div className="big" data-value={A.daily ?? undefined}>{c(A.daily)}</div></div>
            <div data-total="daily_b"><div className="lbl"><Swatch tone="s-b" /> B</div><div className="big" data-value={B.daily ?? undefined}>{c(B.daily)}</div></div>
          </div>
          <div className="lbl">
            {!A.daily || daily.text === "—" ? "Sem base de comparação em A" : <>Variação: <b className={daily.tone}>{daily.text}</b></>}
          </div>
        </div>
        <div className="panel">
          <div className="head"><h2>Dia a dia, alinhado</h2><span className="legend"><span><Swatch tone="s-a" /> A</span><span><Swatch tone="s-b" /> B</span></span></div>
          <p className="muted small">Dia 1 de A ao lado do dia 1 de B.</p>
          <Bars
            label="Input por dia, A e B"
            height={220}
            grouped
            series={[{ name: "A", tone: "s-a" }, { name: "B", tone: "s-b" }]}
            rows={days.map((d, k) => ({
              label: `D${k + 1}`,
              title: `Dia ${k + 1}`,
              values: [d.a, d.b],
              tip: (
                <>
                  <b>Dia {k + 1}</b>
                  <div>A {d.dayA ? dayLabel(d.dayA) : "—"}: {d.dayA ? n(d.a) : "—"}</div>
                  <div>B {d.dayB ? dayLabel(d.dayB) : "—"}: {d.dayB ? n(d.b) : "—"}</div>
                </>
              ),
            }))}
          />
        </div>
      </div>
      <Indicators A={A} B={B} a={a} b={b} columns={["A", "B"]} />
      <div className="grid two">
        {tables.map(([by, title, heading]) => {
          const rows = breakdown(a, b, by);
          return (
            <div className="panel" key={by}>
              <h2>{title}</h2>
              <p className="muted small">Input total.</p>
              <div className="scroll">
                <table aria-label={title}>
                  <thead><tr><th>{heading}</th><th className="num">A</th><th className="num">B</th><th className="num">Variação</th></tr></thead>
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
