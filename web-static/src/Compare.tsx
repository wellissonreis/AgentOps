import { useState } from "react";
import { Bars, Swatch } from "./charts";
import { aligned, breakdown, change, headline, indicators, missing, ordered, preset, presets, referenceDay, summary, swap, validDay, type Change, type Intervals } from "./compare";
import { c, dayLabel, formats, n } from "./format";
import { read, write } from "./local";
import type { ViewProps } from "./views";

const stored = (): Intervals | null => {
  const v = read<Intervals | null>("cmp", null);
  return v && [v.a1, v.a2, v.b1, v.b2].every(validDay) ? v : null;
};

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

export function Compare({ data, filters, prices, projectLabel }: ViewProps) {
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
      <div className="panel">
        <h2>Indicadores</h2>
        <div className="scroll">
          <table aria-label="Indicadores">
            <thead><tr><th>Indicador</th><th className="num">A</th><th className="num">B</th><th className="num">Variação</th></tr></thead>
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
          Vermelho: piorou (mais gasto, menos cache ou nota menor). Azul: melhorou. “*”: soma parcial.
          {(a.cost.partial && A.cost !== null) || (b.cost.partial && B.cost !== null) ? " O custo é parcial: há requisições sem preço." : ""}
        </p>
      </div>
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
