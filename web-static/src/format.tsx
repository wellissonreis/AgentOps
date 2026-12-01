import { dayKey, parseDay, value, type Sum } from "./data";
import type { Format } from "./compare";

const full = new Intl.NumberFormat("pt-BR");
const short = new Intl.NumberFormat("pt-BR", { notation: "compact", maximumFractionDigits: 1 });
const decimal = (x: number) => x.toLocaleString("pt-BR", { maximumFractionDigits: 1 });

export const n = (x: number | null) => (x === null ? "—" : full.format(Math.round(x)));
export const c = (x: number | null) => (x === null ? "—" : short.format(x));
export const pct = (x: number | null) => (x === null || !Number.isFinite(x) ? "—" : `${decimal(x * 100)}%`);
export const usd = (x: number | null) =>
  x === null ? "—" : `US$ ${x.toLocaleString("pt-BR", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;

export const formats: Record<Format, (x: number | null) => string> = { tokens: c, count: n, percent: pct, score: n, usd };

const months = ["jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"];
export const weekdays = ["Dom", "Seg", "Ter", "Qua", "Qui", "Sex", "Sáb"];

/** "3 jan", with the year when it is not the current one. */
export const dayLabel = (key: string) => {
  const [y, m, d] = key.split("-").map(Number);
  return `${d} ${months[m - 1]}${y === new Date().getFullYear() ? "" : ` ${y}`}`;
};
export const shortDay = (key: string) => `${key.slice(8)}/${key.slice(5, 7)}`;
export const longDay = (key: string) => `${dayLabel(key)} · ${weekdays[parseDay(key).getDay()].toLowerCase()}`;
export const stampDay = (ts: number | null) => (ts === null ? "sem data" : dayLabel(dayKey(ts)));
export const time = (ts: number) => new Date(ts).toLocaleTimeString("pt-BR", { hour: "2-digit", minute: "2-digit" });

/** A column of a sum: unavailable stays a dash, never zero; partial sums are marked. */
export function Value({ sum, column, compact }: { sum: Sum; column: number; compact?: boolean }) {
  const v = value(sum, column);
  if (v === null) return <span title="não informado pela fonte">—</span>;
  const missing = sum.missing[column];
  const note = missing ? `soma parcial: ${missing} de ${sum.n} amostras sem o campo` : "";
  return (
    <span data-value={v} title={[full.format(v), note].filter(Boolean).join(" · ")}>
      {(compact ? c : n)(v)}
      {missing ? "*" : ""}
    </span>
  );
}
