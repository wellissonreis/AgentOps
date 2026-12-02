// Charts as SVG with presentation attributes and classes: no style sheet is
// created at run time, which the CSP would refuse.
import { useEffect, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { c, n, weekdays } from "./format";

function useWidth() {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(640);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => el.clientWidth && setWidth(el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}

interface Tip {
  x: number;
  y: number;
  content: ReactNode;
}

function Tooltip({ tip }: { tip: Tip | null }) {
  if (!tip) return null;
  const flip = tip.x > window.innerWidth - 280;
  return (
    <div className="tip" role="tooltip" style={{ left: flip ? tip.x - 14 : tip.x + 14, top: tip.y + 14, transform: flip ? "translateX(-100%)" : "none" }}>
      {tip.content}
    </div>
  );
}

const nice = (max: number) => {
  const e = 10 ** Math.floor(Math.log10(max));
  const f = max / e;
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * e;
};
/** Top of an axis with four steps. */
const top = (max: number) => nice(Math.max(max, 1) / 4) * 4;

const pad = { left: 52, right: 8, top: 10, bottom: 24 };

function Grid({ width, height, max }: { width: number; height: number; max: number }) {
  const ih = height - pad.top - pad.bottom;
  return (
    <g className="grid-lines">
      {[0, 1, 2, 3, 4].map((i) => {
        const y = pad.top + ih - (i / 4) * ih;
        return (
          <g key={i}>
            <line x1={pad.left} x2={width - pad.right} y1={y} y2={y} />
            <text x={pad.left - 6} y={y + 4} textAnchor="end">{c((max / 4) * i)}</text>
          </g>
        );
      })}
    </g>
  );
}

export interface Series {
  name: string;
  tone: string;
}

interface BarsProps {
  label: string;
  rows: { label: string; title: string; values: number[]; tip?: ReactNode }[];
  series: Series[];
  /** Series side by side instead of stacked. */
  grouped?: boolean;
  height?: number;
  onSelect?: (index: number) => void;
}

export function Bars({ label, rows, series, grouped, height = 280, onSelect }: BarsProps) {
  const [ref, width] = useWidth();
  const [tip, setTip] = useState<Tip | null>(null);
  const ih = height - pad.top - pad.bottom;
  const max = top(rows.reduce((m, r) => Math.max(m, grouped ? Math.max(...r.values) : r.values.reduce((a, b) => a + b, 0)), 0));
  const bw = (width - pad.left - pad.right) / Math.max(rows.length, 1);
  const h = (v: number) => (v / max) * ih;
  const every = Math.ceil(rows.length / Math.max(1, Math.floor(width / 60)));
  return (
    <div className="chart" ref={ref}>
      <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label={label} onMouseLeave={() => setTip(null)}>
        <Grid width={width} height={height} max={max} />
        {rows.map((r, i) => {
          const x = pad.left + i * bw;
          const w = Math.max(1, bw * (grouped ? 0.8 / series.length : 0.72));
          let base = pad.top + ih;
          return (
            <g key={i}>
              {r.values.map((v, k) => {
                if (!v) return null;
                const y = grouped ? pad.top + ih - h(v) : (base -= h(v));
                return <rect key={k} className={series[k].tone} x={x + bw * (grouped ? 0.1 : 0.14) + (grouped ? k * w : 0)} y={y} width={w} height={h(v)} />;
              })}
              {i % every === 0 && <text x={x + bw / 2} y={height - 7} textAnchor="middle">{r.label}</text>}
              <rect
                className="hit" data-i={i} role={onSelect ? "button" : undefined} tabIndex={onSelect ? 0 : undefined} aria-label={onSelect ? r.title : undefined} onClick={() => onSelect?.(i)} onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onSelect?.(i); } }} x={x} y={pad.top} width={bw} height={ih}
                onMouseMove={(e) =>
                  setTip({
                    x: e.clientX, y: e.clientY,
                    content: r.tip ?? (
                      <>
                        <b>{r.title}</b>
                        {series.map((s, k) => <div key={s.name}>{s.name}: {n(r.values[k])}</div>)}
                      </>
                    ),
                  })
                }
              />
            </g>
          );
        })}
      </svg>
      <Tooltip tip={tip} />
    </div>
  );
}

/** Input of each request of a session, with the usual context limit. */
export function Line({ points, height = 220 }: { points: { v: number; tip: ReactNode }[]; height?: number }) {
  const [ref, width] = useWidth();
  const [tip, setTip] = useState<Tip | null>(null);
  const ih = height - pad.top - pad.bottom;
  const iw = width - pad.left - pad.right;
  const max = top(points.reduce((m, p) => Math.max(m, p.v), 0));
  const x = (i: number) => pad.left + (points.length < 2 ? iw / 2 : (i / (points.length - 1)) * iw);
  const y = (v: number) => pad.top + ih - (v / max) * ih;
  const path = points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(p.v).toFixed(1)}`).join("");
  function move(e: MouseEvent<SVGSVGElement>) {
    const box = e.currentTarget.getBoundingClientRect();
    const i = Math.round(((e.clientX - box.left - pad.left) / iw) * (points.length - 1));
    const p = points[Math.max(0, Math.min(points.length - 1, i))];
    if (p) setTip({ x: e.clientX, y: e.clientY, content: p.tip });
  }
  return (
    <div className="chart" ref={ref}>
      <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label="Contexto por requisição" onMouseMove={move} onMouseLeave={() => setTip(null)}>
        <Grid width={width} height={height} max={max} />
        {points.length > 0 && (
          <>
            <path className="area" d={`${path}L${x(points.length - 1)} ${y(0)}L${x(0)} ${y(0)}Z`} />
            <path className="line" d={path} />
          </>
        )}
        {200e3 <= max && (
          <g className="limit">
            <line x1={pad.left} x2={width - pad.right} y1={y(200e3)} y2={y(200e3)} />
            <text x={width - pad.right} y={y(200e3) - 5} textAnchor="end">200 mil</text>
          </g>
        )}
        <text x={pad.left} y={height - 6}>1ª requisição</text>
        <text x={width - pad.right} y={height - 6} textAnchor="end">{n(points.length)}ª</text>
      </svg>
      <Tooltip tip={tip} />
    </div>
  );
}

/** A share of the largest value of its list. */
export function Bar({ share }: { share: number }) {
  return (
    <svg className="share" width="100%" height="8" aria-hidden="true">
      <rect className="s-read" height="8" rx="2" width={`${Math.max(0, Math.min(1, share)) * 100}%`} />
    </svg>
  );
}

/** Composition of a total, as one strip with a legend. */
export function Meter({ parts }: { parts: { name: string; tone: string; value: number }[] }) {
  const sum = parts.reduce((a, p) => a + p.value, 0) || 1;
  let at = 0;
  return (
    <>
      <svg className="meter" width="100%" height="16" aria-hidden="true">
        {parts.map((p) => {
          const x = at;
          at += (p.value / sum) * 100;
          return <rect key={p.name} className={p.tone} x={`${x}%`} width={`${(p.value / sum) * 100}%`} height="16" />;
        })}
      </svg>
      <Legend series={parts.map((p) => ({ tone: p.tone, name: `${p.name} ${((p.value / sum) * 100).toLocaleString("pt-BR", { maximumFractionDigits: 1 })}%` }))} />
    </>
  );
}

export function Swatch({ tone }: { tone: string }) {
  return (
    <svg className="swatch" width="10" height="10" aria-hidden="true">
      <rect className={tone} width="10" height="10" rx="2" />
    </svg>
  );
}

export function Legend({ series }: { series: Series[] }) {
  return (
    <div className="legend">
      {series.map((s) => (
        <span key={s.name}><Swatch tone={s.tone} /> {s.name}</span>
      ))}
    </div>
  );
}

export function Heat({ cells }: { cells: number[][] }) {
  const max = Math.max(1, ...cells.flat());
  const cell = 20;
  return (
    <div className="scroll">
      <svg className="heat" viewBox={`0 0 ${34 + 24 * cell} ${7 * cell + 18}`} role="img" aria-label="Input total por dia da semana e hora">
        {cells.map((row, d) => (
          <g key={d}>
            <text x="0" y={d * cell + 14}>{weekdays[d]}</text>
            {row.map((v, h) => (
              <rect key={h} className={v ? "s-read" : "none"} x={34 + h * cell} y={d * cell} width={cell - 2} height={cell - 2} rx="2" fillOpacity={v ? 0.12 + 0.88 * (v / max) : 1}>
                <title>{`${weekdays[d]} ${h}h: ${n(v)}`}</title>
              </rect>
            ))}
          </g>
        ))}
        {Array.from({ length: 8 }, (_, i) => (
          <text key={i} x={34 + i * 3 * cell + cell / 2 - 1} y={7 * cell + 13} textAnchor="middle">{i * 3}</text>
        ))}
      </svg>
    </div>
  );
}
