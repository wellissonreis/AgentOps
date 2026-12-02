// "Exportar para IA": preview, confirm, then copy or download. Nothing is sent.
// The conversations live only in this component and go away when it closes.
import { useEffect, useMemo, useRef, useState } from "react";
import { costContributions, defaultDays, ordered, preset, referenceDay, storedDays, storedIntervals } from "./compare";
import { reselect, type Reader, type Selection } from "./conversation";
import { bundle, bytes, type Bundle } from "./conversationExport";
import { addDays, agg, dayKey, noFilters, periodRange, periods, type Data, type Period, type SessionInfo } from "./data";
import { exportMarkdown, largest, onDays, shortLabel, type ExportInput } from "./export";
import { n } from "./format";
import { read, write } from "./local";
import { useModal } from "./modal";
import type { Limits, ReadResponse, Result } from "./types";
import type { ViewProps } from "./views";
import { zip } from "./zip";

const perMessage = [2000, 20_000, 100_000];
const totalMb = [5, 20, 50];
const fileMb = [0.5, 1, 2, 5];
const mb = 1 << 20;

const size = (b: number) =>
  b < mb ? `${n(Math.max(1, b / 1024))} KB` : `${(b / mb).toLocaleString("pt-BR", { maximumFractionDigits: 1 })} MB`;

/** The days on the comparison screen, in its current mode. */
function compared(data: Data): NonNullable<ExportInput["only"]> {
  if (read<string>("cmpMode", "dia") === "periodos") {
    const i = ordered(storedIntervals() ?? preset("7d", referenceDay(data.lastDay)));
    return {
      label: `Períodos A e B: ${i.a1} a ${i.a2} e ${i.b1} a ${i.b2}`,
      days: (d) => (d >= i.a1 && d <= i.a2) || (d >= i.b1 && d <= i.b2),
    };
  }
  const { a, b } = storedDays() ?? defaultDays(data);
  return { label: `Dias comparados: ${a} e ${b}`, days: (d) => d === a || d === b };
}

interface Props extends ViewProps {
  result: Result;
  /** The period of the page, where the dialog starts. */
  period: Period;
  /** Opened over the comparison: starts with the compared days. */
  comparing: boolean;
  /** Only this session, whole, whatever the filters. */
  session?: SessionInfo;
  selection: Selection;
  reader: Reader;
  close(): void;
}

function Choice({ label, value, options, format, onChange }: { label: string; value: number; options: number[]; format(v: number): string; onChange(v: number): void }) {
  return (
    <label>
      {label}
      <select value={value} onChange={(e) => onChange(Number(e.target.value))}>
        {options.map((o) => <option key={o} value={o}>{format(o)}</option>)}
      </select>
    </label>
  );
}

export function ExportDialog(props: Props) {
  const { data, result, period: shown, comparing, session, prices, ratings, projectLabel, selection, reader, close } = props;
  const button = useModal(close);
  const [period, setPeriod] = useState<Period | "compared" | "today" | "custom">(comparing ? "compared" : shown);
  const [include, setInclude] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [chars, setChars] = useState(20_000);
  const [total, setTotal] = useState(20);
  const [file, setFile] = useState(1);
  const [loaded, setLoaded] = useState<{ key: string; response?: ReadResponse; error?: string } | null>(null);
  const [confirmed, setConfirmed] = useState<Bundle | null>(null);
  const [status, setStatus] = useState("");
  const [question, setQuestion] = useState(() => read("analysisQuestion", comparing && !session ? "Explique a variação de custo estimado em US$ considerando volume de atividade, mix de modelos e cache. Apresente evidências para cada conclusão e indique lacunas nos dados." : "Identifique pontos de crescimento de contexto e ajustes que vale testar. Apresente evidências para cada conclusão e indique lacunas nos dados."));
  const [editing, setEditing] = useState(false);
  const [attachment, setAttachment] = useState<{ blob: Blob; name: string; url: string } | null>(null);
  const preview = useRef<HTMLPreElement>(null);
  const [now] = useState(() => new Date());
  const [from, setFrom] = useState(() => addDays(dayKey(now), -6));
  const [to, setTo] = useState(() => dayKey(now));
  const allRef = useRef<HTMLInputElement>(null);
  const invalidRange = !session && period === "custom" && (!from || !to || from > to);

  const index = session ? data.sessions.indexOf(session) : -1;
  const scope: Data = session ? { ...data, requests: session.requests, events: data.events.filter((e) => e.session === index) } : data;
  const filters = session ? noFilters : props.filters;
  const only = session ? { label: "Uma sessão, inteira" } : period === "compared" ? compared(data)
    : period === "today" || period === "custom" ? {
      label: period === "today" ? `Hoje: ${dayKey(now)}` : `Personalizado: ${from} a ${to}`,
      days: (d: string) => !invalidRange && (period === "today" ? d === dayKey(now) : d >= from && d <= to),
    } : undefined;
  const chosen: Period = session || period === "compared" || period === "today" || period === "custom" ? "all" : period;
  const range = periodRange(chosen, now);
  const found = agg(only?.days ? onDays(scope, only.days) : scope, range.from, range.to, filters, prices);
  const sessions = largest(found.sessions);
  // A session without usage samples is not in the aggregation, but has its text.
  const infos = session ? [session] : sessions.map((s) => s.info);
  const selectedCount = infos.filter((s) => selected.includes(s.key)).length;
  useEffect(() => { if (allRef.current) allRef.current.indeterminate = selectedCount > 0 && selectedCount < infos.length; });
  const selectedInfos = include ? infos.filter((s) => selected.includes(s.key)) : [];
  const refs = selectedInfos.map((s) => ({ provider: s.provider, account: s.account, id: s.id }));
  const limits: Limits = { message_chars: chars, total_bytes: total * mb, tools: true, tool_names_only: true, main_only: true };
  const live = selection.sources.length > 0;
  const key = live && refs.length ? JSON.stringify([refs, limits]) : "";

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
  const response = current?.response?.sessions.some((s) => s.found) ? current.response : undefined;
  const problem = !include
    ? ""
    : !live
      ? reselect
      : !refs.length
        ? ""
        : current?.error
          ? `falha ao ler (${current.error}). ${reselect}`
          : current && !response
            ? `os arquivos das sessões não puderam ser lidos. ${reselect}`
            : "";
  const partial = response && (response.errors?.length || response.sessions.some((s) => !s.found));

  const summary = exportMarkdown({
    data: scope, result, period: chosen, only, filters, prices, ratings, projectLabel, now,
    days: storedDays() ?? defaultDays(scope, now),
    question, conversations: !!response,
    conversationsError: problem || undefined,
  });
  const out = useMemo(() => {
    if (!response) return null;
    const firsts = new Map(sessions.map((s) => [s.info.key, s.first]));
    return bundle({
      summary,
      heads: selectedInfos.map((s) => ({ key: s.key, project: shortLabel(projectLabel(s.project)), first: firsts.get(s.key) ?? null })),
      sessions: response.sessions,
      limits,
      fileLimit: file * mb,
    });
  }, [response, summary, file]);
  const text = out?.text ?? summary;
  const cmpDays = storedDays() ?? defaultDays(data);
  const cmpIntervals = read<string>("cmpMode", "dia") === "periodos"
    ? ordered(storedIntervals() ?? preset("7d", referenceDay(data.lastDay)))
    : { a1: cmpDays.a, a2: cmpDays.a, b1: cmpDays.b, b2: cmpDays.b };
  const suggested = new Set(comparing && period === "compared" ? costContributions(data, cmpIntervals, filters, prices, 3).sessions.filter((s) => s.key !== "Demais" && s.delta !== 0).map((s) => s.key) : []);
  const estimatedBytes = out?.size ?? bytes(text);
  const dateLabel = session ? `Sessão inteira (${session.requests.map((r) => r.day).filter(Boolean).sort()[0] ?? "sem data"} a ${session.requests.map((r) => r.day).filter(Boolean).sort().at(-1) ?? "sem data"})` : only?.label ?? (range.from ? `${range.from} a ${range.to}` : `Todas as datas (${data.requests.map((r) => r.day).filter(Boolean).sort()[0] ?? "sem data"} a ${data.lastDay ?? "sem data"})`);
  useEffect(() => setStatus(""), [text, out]);
  const blocked = invalidRange || loading || (!!out && confirmed !== out);
  useEffect(() => { setAttachment(null); }, [text, out]);
  useEffect(() => () => { if (attachment) URL.revokeObjectURL(attachment.url); }, [attachment]);

  function makeFile() {
    const isZip = !!out?.files;
    const blob = isZip ? new Blob([zip(out!.files!, now)], { type: "application/zip" }) : new Blob([text], { type: "text/markdown;charset=utf-8" });
    return { blob, name: `agentops-export-${dayKey(now)}.${isZip ? "zip" : "md"}` };
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setStatus("Copiado.");
    } catch {
      getSelection()?.selectAllChildren(preview.current!);
      setStatus("Não foi possível copiar sozinho: a prévia está selecionada, use Ctrl+C.");
    }
  }

  function download() {
    const { blob, name } = makeFile();
    const url = URL.createObjectURL(blob);
    const link = Object.assign(document.createElement("a"), { href: url, download: name });
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  async function openAssistant(target: "claude" | "chatgpt") {
    const attachment = !!out?.files || bytes(text) > 100 * 1024;
    const instruction = question + (attachment
      ? " O relatório está no arquivo anexado."
      : " Vou colar o relatório abaixo.");
    const url = new URL(target === "claude" ? "https://claude.ai/new" : "https://chatgpt.com/");
    url.searchParams.set("q", instruction);
    window.open(url.toString(), "_blank", "noopener,noreferrer");
    if (attachment) {
      const file = makeFile();
      setAttachment({ ...file, url: URL.createObjectURL(file.blob) });
      setStatus("Arraste este cartão para o chat.");
      return;
    }
    try {
      await navigator.clipboard.writeText(text);
      setAttachment(null);
      setStatus("Cole com Ctrl+V no chat.");
    } catch {
      preview.current?.closest("details")?.setAttribute("open", "");
      getSelection()?.selectAllChildren(preview.current!);
      setStatus("Não foi possível copiar: a prévia está selecionada. Use Ctrl+C e, na nova aba, cole com Ctrl+V. O conteúdo sai do navegador só quando você colar ou anexar.");
    }
  }

  return (
    <div className="overlay" onClick={(e) => e.target === e.currentTarget && close()}>
      <div className="dialog" role="dialog" aria-modal="true" aria-label="Analisar com IA">
        <div className="head">
          <div>
            <h2>Analisar com IA</h2>
            <div className="muted small">O relatório só é compartilhado quando você colar ou anexar no chat.</div>
          </div>
          <button ref={button} onClick={close}>Fechar</button>
        </div>
        <p data-testid="export-scope">{dateLabel} · Projeto: {filters.project ? shortLabel(projectLabel(filters.project)) : "Todos"} · Modelo: {filters.model || "Todos"} · Conta: {filters.source || "Todas"} · {n(infos.length)} {infos.length === 1 ? "sessão" : "sessões"} · Métricas{out ? ` / conversas de ${n(out.sessions)} sessões` : ""} · {n(estimatedBytes)} bytes · ~{n(Math.ceil(estimatedBytes / 4))} tokens</p>
        <div className="ai-actions">
          <button className="primary" disabled={blocked} onClick={() => void openAssistant("claude")}>Claude</button>
          <button className="primary" disabled={blocked} onClick={() => void openAssistant("chatgpt")}>ChatGPT</button>
        </div>
        <div><button className="question-link" onClick={() => setEditing(!editing)}>editar pergunta</button></div>
        {editing && <label>Pergunta<textarea value={question} onChange={(e) => { setQuestion(e.target.value); write("analysisQuestion", e.target.value); }} placeholder="Ex.: analise minha orquestração de agentes" /></label>}
        {status && <p role="status">{status}</p>}
        {attachment && <div className="file-card" draggable onDragStart={(e) => {
          try { e.dataTransfer.items.add(new File([attachment.blob], attachment.name, { type: attachment.blob.type })); } catch { /* Browser may reject synthetic files. */ }
          e.dataTransfer.setData("DownloadURL", `${attachment.blob.type}:${attachment.name}:${attachment.url}`);
          e.dataTransfer.setData("text/plain", attachment.name);
        }}><strong>{attachment.name}</strong><p>Arraste este cartão para o chat</p><a href={attachment.url} download={attachment.name}>baixar</a></div>}
        {loading && <p role="status">Lendo as conversas de {n(refs.length)} sessões…</p>}
        {problem && <p role="alert" className="error">Conversas não incluídas: {problem} O export leva só as métricas.</p>}
        {!!partial && <p role="alert" className="error">Algumas sessões não puderam ser lidas por inteiro. {reselect}</p>}
        {out && <p className="muted small">O relatório inclui texto das conversas; revise em Mais opções antes de compartilhar.</p>}
        {out && <label className="root"><input type="checkbox" checked={confirmed === out} onChange={(e) => setConfirmed(e.target.checked ? out : null)} /> Confirmo: quero levar o texto das conversas</label>}
        <details><summary>Mais opções</summary>
        {session ? (
          <p className="muted small">Só a sessão {session.id}, inteira.</p>
        ) : (
          <>
            <div className="filters">
              <label>
                Período do export
                <select value={period} onChange={(e) => setPeriod(e.target.value as Period | "compared" | "today" | "custom")}>
                  {comparing && <option value="compared">{read<string>("cmpMode", "dia") === "periodos" ? "Períodos A e B" : "Dias comparados"}</option>}
                  <option value="today">Hoje</option>
                  {periods.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                  <option value="custom">Personalizado</option>
                </select>
              </label>
              {period === "custom" && <>
                <label>De<input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></label>
                <label>Até<input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></label>
              </>}
            </div>
            {invalidRange && <p role="alert" className="error">Informe datas válidas: De deve ser anterior ou igual a Até.</p>}
            <p className="muted small">Os filtros de projeto, modelo e conta da página também valem.</p>
          </>
        )}
        <label className="root">
          <input type="checkbox" checked={include} onChange={(e) => setInclude(e.target.checked)} /> Incluir as conversas
        </label>
        {include && (
          <>
            <div className="notice">
              <p>
                <strong>Atenção: o texto das suas conversas sai no arquivo</strong> (prompts, respostas e nomes das ferramentas). Segredos de formato
                conhecido e caminhos de credenciais são ocultados, mas isso <strong>não garante anonimização</strong>: senhas em frase corrida, nomes,
                e-mails, código e dados de clientes podem passar, inclusive o que o agente citou de um arquivo. Revise antes de enviar a qualquer
                serviço.
              </p>
            </div>
            <fieldset><legend>Selecione as sessões</legend>
              <label className="root"><input ref={allRef} type="checkbox" checked={infos.length > 0 && selectedCount === infos.length} disabled={!infos.length} onChange={(e) => setSelected((previous) => e.target.checked ? [...new Set([...previous, ...infos.map((s) => s.key)])] : previous.filter((key) => !infos.some((s) => s.key === key)))} /> Selecionar todas</label>
              {infos.map((s) => <label className="root" key={s.key}><input type="checkbox" checked={selected.includes(s.key)} onChange={(e) => setSelected((previous) => e.target.checked ? [...previous, s.key] : previous.filter((key) => key !== s.key))} /> {s.key}{suggested.has(s.key) ? " · sugerida pela variação de custo estimado" : ""}</label>)}
              {!infos.length && <p>Não há sessões no período e filtros.</p>}
            </fieldset>
            <div className="filters">
              <Choice label="Por mensagem" value={chars} options={perMessage} format={(v) => `${n(v)} caracteres`} onChange={setChars} />
              <Choice label="Total" value={total} options={totalMb} format={(v) => `${v} MB`} onChange={setTotal} />
              <Choice label="Por arquivo" value={file} options={fileMb} format={(v) => `${v.toLocaleString("pt-BR")} MB`} onChange={setFile} />
            </div>
          </>
        )}
        {out && (
          <>
            <p data-testid="estimate">
              {n(out.sessions)} {out.sessions === 1 ? "sessão" : "sessões"} com conversa, de {n(refs.length)} · tamanho estimado {size(out.size)} ·{" "}
              {out.files ? `.zip com ${n(out.files.length)} arquivos (a prévia e “Copiar” trazem só o resumo)` : "um arquivo .md"}
              {!!out.truncated && ` · ${n(out.truncated)} mensagens truncadas`}
              {!!out.omitted && ` · ${n(out.omitted)} mensagens omitidas pelo limite total`}
            </p>
          </>
        )}
        <p>
          <button className="primary" disabled={blocked} onClick={() => void copy()}>{out?.files ? "Copiar resumo" : "Copiar"}</button>{" "}
          <button disabled={blocked} onClick={download}>{out?.files ? "Baixar .zip" : "Baixar .md"}</button>{" "}

        </p>
        <pre className="preview" aria-label="Prévia do Markdown" tabIndex={0} ref={preview}>{text}</pre>
        </details>
      </div>
    </div>
  );
}
