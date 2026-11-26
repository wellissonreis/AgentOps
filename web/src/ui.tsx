import type { ReactNode } from "react";
import { useState } from "react";
import type { Loaded } from "./api";

export const UNAVAILABLE = "indisponível";

// null means unavailable, never zero.
export function num(v: number | null | undefined): string {
  return v === null || v === undefined ? UNAVAILABLE : v.toLocaleString("pt-BR", { maximumFractionDigits: 0 });
}

export function compact(v: number | null | undefined): string {
  return v === null || v === undefined
    ? UNAVAILABLE
    : v.toLocaleString("pt-BR", { notation: "compact", maximumFractionDigits: 1 });
}

export function when(ts: string | null | undefined, timeZone: string): string {
  if (!ts) return "sem data";
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString("pt-BR", { timeZone });
}

export function duration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined) return UNAVAILABLE;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

export function Status<T>({ state, children }: { state: Loaded<T>; children: (data: T) => ReactNode }) {
  if (state.error) return <p className="error" role="alert">{state.error}</p>;
  if (!state.data) return <p className="muted">carregando…</p>;
  return (
    <>
      {state.loading && <p className="muted" role="status">atualizando…</p>}
      {children(state.data)}
    </>
  );
}

export function Tile({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="tile">
      <span className="muted">{label}</span>
      <strong className={value === UNAVAILABLE ? "unavailable" : undefined}>{value}</strong>
      {note && <small className="muted">{note}</small>}
    </div>
  );
}

export function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="card">
      <h2>{title}</h2>
      {children}
    </section>
  );
}

export function Table({ head, rows, empty }: { head: string[]; rows: ReactNode[][]; empty: string }) {
  if (rows.length === 0) return <p className="muted">{empty}</p>;
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr>{head.map((h) => <th key={h}>{h}</th>)}</tr>
        </thead>
        <tbody>
          {rows.map((row, i) => (
            <tr key={i}>{row.map((cell, j) => <td key={j}>{cell}</td>)}</tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Columns is a single-series bar chart. A null value is a gap, not zero.
export function Columns({ title, points }: { title: string; points: { label: string; value: number | null }[] }) {
  const [active, setActive] = useState<number | null>(null);
  const max = Math.max(0, ...points.map((p) => p.value ?? 0));
  const shown = active === null ? undefined : points[active];
  if (points.length === 0) return <p className="muted">{title}: sem dados no recorte.</p>;
  return (
    <figure className="chart">
      <figcaption>
        {title} <span className="muted">máx. {compact(max)}</span>
      </figcaption>
      <div className="columns" onMouseLeave={() => setActive(null)}>
        {points.map((p, i) => (
          <button
            key={p.label}
            type="button"
            aria-label={`${p.label}: ${num(p.value)}`}
            onMouseEnter={() => setActive(i)}
            onFocus={() => setActive(i)}
          >
            {p.value === null ? (
              <span className="gap">?</span>
            ) : (
              <span className="bar" style={{ height: `${max ? (p.value / max) * 100 : 0}%` }} />
            )}
          </button>
        ))}
      </div>
      <div className="axis muted">
        <span>{points[0].label}</span>
        <span>{points[points.length - 1].label}</span>
      </div>
      <p className="readout" aria-live="polite">
        {shown ? `${shown.label}: ${num(shown.value)}` : " "}
      </p>
      <details>
        <summary>ver tabela</summary>
        <Table head={["dia", title]} rows={points.map((p) => [p.label, num(p.value)])} empty="" />
      </details>
    </figure>
  );
}

export function Pager({ page, size, total, onPage }: { page: number; size: number; total: number; onPage: (p: number) => void }) {
  const pages = Math.max(1, Math.ceil(total / size));
  return (
    <nav className="pager" aria-label="paginação">
      <button type="button" disabled={page <= 1} onClick={() => onPage(page - 1)}>anterior</button>
      <span>
        página {page} de {pages} · {num(total)} itens
      </span>
      <button type="button" disabled={page >= pages} onClick={() => onPage(page + 1)}>próxima</button>
    </nav>
  );
}
