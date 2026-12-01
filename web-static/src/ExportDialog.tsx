// "Exportar para IA": preview first, then copy or download. Nothing is sent.
// The excerpts live only in this component and go away when it closes.
import { useEffect, useRef, useState } from "react";
import { defaultDays, storedDays } from "./compare";
import { reselect, type Reader, type Selection } from "./conversation";
import { agg, dayKey, periodRange, periods, type Period } from "./data";
import { exportMarkdown, largest } from "./export";
import { useModal } from "./modal";
import type { Limits, ReadResponse, Result } from "./types";
import type { ViewProps } from "./views";

const counts = [1, 3, 5, 10];
const perMessage = [200, 500, 1000, 2000];
const totalKb = [20, 40, 80, 160];

interface Props extends ViewProps {
  result: Result;
  /** The period of the page, where the dialog starts. */
  period: Period;
  selection: Selection;
  reader: Reader;
  close(): void;
}

function Choice({ label, value, options, unit, onChange }: { label: string; value: number; options: number[]; unit?: string; onChange(v: number): void }) {
  return (
    <label>
      {label}
      <select value={value} onChange={(e) => onChange(Number(e.target.value))}>
        {options.map((o) => <option key={o} value={o}>{o}{unit}</option>)}
      </select>
    </label>
  );
}

export function ExportDialog({ data, result, period: shown, filters, prices, ratings, projectLabel, selection, reader, close }: Props) {
  const button = useModal(close);
  const [period, setPeriod] = useState<Period>(shown);
  const [include, setInclude] = useState(false);
  const [top, setTop] = useState(3);
  const [bytes, setBytes] = useState(500);
  const [kb, setKb] = useState(40);
  const [loaded, setLoaded] = useState<{ key: string; response?: ReadResponse; error?: string } | null>(null);
  const [status, setStatus] = useState("");
  const preview = useRef<HTMLPreElement>(null);
  const [now] = useState(() => new Date());

  const range = periodRange(period, now);
  const refs = include
    ? largest(agg(data, range.from, range.to, filters, prices).sessions, top).map((s) => ({ provider: s.info.provider, account: s.info.account, id: s.info.id }))
    : [];
  const limits: Limits = { message_bytes: bytes, total_bytes: kb * 1024, tools: false, main_only: true };
  const live = selection.sources.length > 0;
  const key = include && live && refs.length ? JSON.stringify([refs, limits]) : "";

  useEffect(() => {
    if (!key) return;
    const controller = new AbortController();
    reader(selection, refs, limits, controller.signal).then(
      (response) => !controller.signal.aborted && setLoaded({ key, response }),
      (e) => !controller.signal.aborted && setLoaded({ key, error: e instanceof Error ? e.message : String(e) }),
    );
    return () => {
      controller.abort();
      setLoaded(null);
    };
  }, [key, selection.sources]);

  const current = key && loaded?.key === key ? loaded : null;
  const loading = !!key && !current;
  const found = current?.response?.sessions.some((s) => s.found);
  const problem = !include
    ? ""
    : !live
      ? reselect
      : !refs.length
        ? "não há sessões no período e filtros."
        : current?.error
          ? `falha ao ler (${current.error}). ${reselect}`
          : current && !found
            ? `os arquivos das sessões não puderam ser lidos. ${reselect}`
            : "";
  const partial = !problem && current?.response && (current.response.errors?.length || current.response.sessions.some((s) => !s.found));

  const markdown = exportMarkdown({
    data, result, period, filters, prices, ratings, projectLabel, now,
    days: storedDays() ?? defaultDays(data, now),
    excerpts: current?.response && found ? { limits, sessions: current.response.sessions } : undefined,
    excerptsError: problem || undefined,
  });
  useEffect(() => setStatus(""), [markdown]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(markdown);
      setStatus("Copiado.");
    } catch {
      getSelection()?.selectAllChildren(preview.current!);
      setStatus("Não foi possível copiar sozinho: a prévia está selecionada, use Ctrl+C.");
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([markdown], { type: "text/markdown;charset=utf-8" }));
    const link = Object.assign(document.createElement("a"), { href: url, download: `agentops-export-${dayKey(now)}.md` });
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  return (
    <div className="overlay" onClick={(e) => e.target === e.currentTarget && close()}>
      <div className="dialog" role="dialog" aria-modal="true" aria-label="Exportar para IA">
        <div className="head">
          <div>
            <h2>Exportar para IA</h2>
            <div className="muted small">Confira a prévia e leve o texto você mesmo. A página não envia nada.</div>
          </div>
          <button ref={button} onClick={close}>Fechar</button>
        </div>
        <div className="filters">
          <label>
            Período do export
            <select value={period} onChange={(e) => setPeriod(e.target.value as Period)}>
              {periods.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
            </select>
          </label>
        </div>
        <p className="muted small">Os filtros de projeto, modelo e conta da página também valem.</p>
        <label className="root">
          <input type="checkbox" checked={include} onChange={(e) => setInclude(e.target.checked)} /> Incluir trechos das conversas
        </label>
        {include && (
          <>
            <div className="notice">
              <p>
                <strong>Atenção: o export passa a conter texto das suas conversas</strong> (prompts e respostas). Segredos de formato conhecido e
                caminhos de credenciais são ocultados, mas isso <strong>não garante anonimização</strong>: senhas em frase corrida, nomes, e-mails,
                código e dados de clientes podem passar, inclusive o que o agente citou de um arquivo. Leia a prévia inteira e revise antes de colar
                em qualquer serviço.
              </p>
            </div>
            <div className="filters">
              <Choice label="Sessões com trechos" value={top} options={counts} onChange={setTop} />
              <Choice label="Por mensagem" value={bytes} options={perMessage} unit=" bytes" onChange={setBytes} />
              <Choice label="Total" value={kb} options={totalKb} unit=" KB" onChange={setKb} />
            </div>
          </>
        )}
        {loading && <p role="status">Lendo os trechos…</p>}
        {problem && <p role="alert" className="error">Trechos não incluídos: {problem}</p>}
        {!!partial && <p role="alert" className="error">Algumas sessões não puderam ser lidas por inteiro. {reselect}</p>}
        <p>
          <button className="primary" disabled={loading} onClick={() => void copy()}>Copiar</button>{" "}
          <button disabled={loading} onClick={download}>Baixar .md</button> {status && <span role="status">{status}</span>}
        </p>
        <pre className="preview" aria-label="Prévia do Markdown" tabIndex={0} ref={preview}>{markdown}</pre>
      </div>
    </div>
  );
}
