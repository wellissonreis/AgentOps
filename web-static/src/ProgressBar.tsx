import { useRef } from "react";
import { duration, megabytes, percent, remaining, type Counts } from "./progress";

interface Props {
  label: string;
  counts: Counts;
  finished?: boolean;
  /** Estimate the time left; off while there is no reading to measure. */
  estimate?: boolean;
}

/** <progress> and not a styled div: the CSP forbids inline styles. */
export function ProgressBar({ label, counts, finished, estimate }: Props) {
  const first = useRef<{ at: number; bytes: number } | null>(null);
  if (!estimate) first.current = null;
  else first.current ??= { at: Date.now(), bytes: counts.bytesDone };
  const left = first.current ? remaining(first.current, Date.now(), counts) : null;
  const value = percent(counts, finished);
  // The file being read, counting from 1.
  const file = Math.min(counts.filesDone + (finished ? 0 : 1), counts.filesTotal);
  return (
    <div className="progress">
      <progress max={100} value={value} aria-label={label} />
      <span className="num">
        {value}% · arquivo {file} de {counts.filesTotal} · {megabytes(counts.bytesDone)} de {megabytes(counts.bytesTotal)} MB
        {left !== null && ` · cerca de ${duration(left)} restantes`}
      </span>
    </div>
  );
}
