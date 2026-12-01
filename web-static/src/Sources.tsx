import { useEffect, useRef, useState, type ChangeEvent } from "react";
import type { Analyze, Analysis } from "./analyze";
import { Instructions, Privacy, StoredData } from "./Instructions";
import { duration, largeSelection, megabytes, type Counts, type Progress } from "./progress";
import { ProgressBar } from "./ProgressBar";
import { accountPattern } from "./requests";
import { detectRoots } from "./roots";
import { addSources, fromHandle, fromInput, type Picked, type Source } from "./select";
import { loadState, save } from "./storage";
import type { Result } from "./types";

type Picker = () => Promise<Parameters<typeof fromHandle>[0]>;

const stageOf = (p: Progress | null, saving: boolean) => {
  if (saving) return "Salvando neste navegador";
  if (!p || p.phase === "core") return "Carregando o núcleo";
  if (p.phase === "report") return "Calculando métricas";
  return `Analisando os logs (${p.phase === "claude" ? "Claude" : "Codex"}, conta ${p.account})`;
};

/** Mounted only while analyzing, so the elapsed time starts at zero each run. */
function Analyzing({ progress, saving }: { progress: Progress | null; saving: boolean }) {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    const start = Date.now();
    const timer = setInterval(() => setSeconds(Math.floor((Date.now() - start) / 1000)), 1000);
    return () => clearInterval(timer);
  }, []);
  const stage = stageOf(progress, saving);
  return (
    <div className="loading">
      <span className="spinner" aria-hidden="true" />
      <span role="status">{stage}…</span>
      <span className="muted">{duration(seconds)}</span>
      {progress && <ProgressBar label="Progresso da análise" counts={progress} estimate={progress.phase === "claude" || progress.phase === "codex"} />}
      {seconds >= 5 && <p>Históricos grandes podem levar minutos na primeira vez; as próximas são rápidas se 'Lembrar' estiver marcado.</p>}
    </div>
  );
}

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

interface Props {
  analyze: Analyze;
  /** Something is stored in this browser. */
  remembered: boolean;
  onResult(result: Result): void;
  /** savedAt is null when the result could not be stored. */
  onSaved(savedAt: string | null, error?: string): void;
  onStart(): void;
  /** The files held in memory, for reading a session again. */
  onSelection(sources: Source[]): void;
}

/** Folders, projects and the analysis. Stays mounted while other tabs show. */
export function Sources({ analyze, remembered, onResult, onSaved, onStart, onSelection }: Props) {
  const [sources, setSources] = useState<Source[]>([]);
  const [roots, setRoots] = useState<string[]>([]);
  const [unsupported, setUnsupported] = useState<string[]>([]);
  const [unchecked, setUnchecked] = useState<ReadonlySet<string>>(new Set());
  const [extra, setExtra] = useState("");
  const [manual, setManual] = useState(false);
  const [reading, setReading] = useState(false);
  const [read, setRead] = useState<Counts | null>(null);
  const [finished, setFinished] = useState<{ counts: Progress; seconds: number } | null>(null);
  const [saving, setSaving] = useState(false);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [remember, setRemember] = useState(false); // opt-in; stays on while something is stored
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const abort = useRef<AbortController | null>(null);
  const sourcesRef = useRef(sources);
  const picker = (window as unknown as { showDirectoryPicker?: Picker }).showDirectoryPicker;

  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    if (remembered) setRemember(true);
  }, [remembered]);

  function update(next: Source[]) {
    sourcesRef.current = next;
    setSources(next);
    onSelection(next);
    setFinished(null);
  }

  async function add(pick: () => Promise<Picked[]>) {
    setError("");
    setNotice("");
    setReading(true);
    try {
      const picked = await pick();
      const r = addSources(sourcesRef.current, picked);
      if (!picked.length) {
        setError("Nenhum log encontrado nessa pasta. Escolha ~/.claude/projects ou ~/.codex/sessions (veja as instruções).");
      } else if (!r.added) {
        setNotice("Esses arquivos já estavam selecionados.");
      } else {
        if (r.repeated) setNotice(`${r.repeated} arquivos repetidos foram ignorados.`);
        update(r.sources);
        const found = await detectRoots(r.sources, setRead);
        setRoots(found.roots);
        setUnsupported(found.unsupported);
      }
    } catch (e) {
      if (!(e instanceof DOMException && e.name === "AbortError")) setError(`Não foi possível ler a pasta: ${message(e)}`);
    } finally {
      setReading(false);
      setRead(null);
    }
  }

  function onInput(e: ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files ?? []);
    e.target.value = "";
    void add(async () => fromInput(files));
  }

  const chosen = [
    ...new Set([...roots.filter((r) => !unchecked.has(r)), ...extra.split("\n").map((s) => s.trim()).filter(Boolean)]),
  ];
  const badAccount = sources.some((s) => !accountPattern.test(s.account));
  const selectedBytes = sources.reduce((n, s) => n + s.files.reduce((m, f) => m + f.file.size, 0), 0);
  const blocked = busy
    ? ""
    : reading
      ? "Aguarde a leitura dos arquivos."
      : !sources.length
        ? "Selecione a pasta de logs no passo 1."
        : badAccount
          ? "Corrija o nome da conta no passo 1."
          : !chosen.length
            ? "Marque ou adicione ao menos um projeto."
            : "";
  async function run() {
    setError("");
    setNotice("");
    setFinished(null);
    setProgress(null);
    onStart();
    setBusy(true);
    const started = Date.now();
    let last: Progress | null = null;
    const controller = new AbortController();
    abort.current = controller;
    const { signal } = controller;
    try {
      let state: Uint8Array<ArrayBuffer> | undefined;
      // Without a readable state everything is read again.
      if (remember) state = await loadState().catch(() => undefined);
      signal.throwIfAborted();
      const analysis = await analyze(sources, chosen, { remember, state }, (p) => setProgress((last = p)), signal);
      if (signal.aborted) return;
      const end = last as Progress | null; // assigned in the callback
      if (end) {
        const counts = { ...end, filesDone: end.filesTotal, bytesDone: end.bytesTotal };
        setFinished({ counts, seconds: Math.round((Date.now() - started) / 1000) });
      }
      onResult(analysis.result);
      if (remember) {
        setSaving(true);
        await keep(analysis, signal);
      }
    } catch (e) {
      if (!signal.aborted) setError(`Falha na análise: ${message(e)}`);
    } finally {
      setBusy(false);
      setProgress(null);
      setSaving(false);
    }
  }

  async function keep({ result, state }: Analysis, signal: AbortSignal) {
    try {
      const savedAt = await save(result, state);
      if (!signal.aborted) onSaved(savedAt);
    } catch (e) {
      if (!signal.aborted) onSaved(null, message(e));
    }
  }

  return (
    <>
      <h1>Fontes de dados</h1>
      <Privacy />
      <div className="grid two">
        <section className="panel">
        <h2>1. Pastas</h2>
        <p>
          <label className="button">
            Adicionar pasta
            {/* webkitdirectory is not in the React types */}
            <input type="file" multiple data-testid="folder" onChange={onInput} disabled={busy || reading} {...{ webkitdirectory: "" }} />
          </label>{" "}
          {picker && (
            <button disabled={busy || reading} onClick={() => void add(async () => fromHandle(await picker()))}>
              Adicionar pasta (lê só os logs)
            </button>
          )}
        </p>
        {!sources.length && !reading && <p className="muted">Nenhuma pasta selecionada.</p>}
        {reading && (
          <div className="loading">
            <span className="spinner" aria-hidden="true" />
            <span role="status">{read ? "Lendo arquivos…" : "Lendo a seleção…"}</span>
            {read && <ProgressBar label="Progresso da leitura" counts={read} estimate />}
          </div>
        )}
        <ul aria-label="Fontes">
          {sources.map((s, i) => (
            <li key={i}>
              <strong>{s.provider === "claude" ? "Claude" : "Codex"}</strong> · {s.label} · {s.files.length} logs · conta{" "}
              <input
                aria-label={`Conta da fonte ${i + 1}`}
                value={s.account}
                disabled={busy}
                onChange={(e) => update(sources.map((x, j) => (j === i ? { ...x, account: e.target.value } : x)))}
              />
            </li>
          ))}
        </ul>
        {badAccount && <p role="alert" className="error">Conta: use letras, números, ponto, hífen ou sublinhado.</p>}
      </section>

      <section className="panel">
        <h2>2. Projetos a incluir</h2>
        <p className="note">Só entram tokens de conversas feitas dentro dos projetos marcados.</p>
        {!roots.length && !reading && (
          <p className="muted">
            {sources.length ? "Nenhum projeto encontrado nos logs." : "Selecione a pasta de logs no passo 1 para ver os projetos encontrados."}
          </p>
        )}
        {roots.map((r) => (
          <label key={r} className="root">
            <input
              type="checkbox"
              checked={!unchecked.has(r)}
              disabled={busy}
              onChange={() => {
                const next = new Set(unchecked);
                if (!next.delete(r)) next.add(r);
                setUnchecked(next);
                setFinished(null);
              }}
            />{" "}
            <code>{r}</code>
          </label>
        ))}
        {manual ? (
          <label className="root">
            Projetos adicionais (um caminho por linha)
            <textarea rows={2} autoFocus value={extra} disabled={busy} onChange={(e) => setExtra(e.target.value)} />
          </label>
        ) : (
          <p>
            <button type="button" className="link" disabled={busy} onClick={() => setManual(true)}>
              + Adicionar projeto manualmente
            </button>
          </p>
        )}
        {unsupported.length > 0 && (
          <p role="alert" className="error">
            {unsupported.length} diretórios com caminho não suportado (por exemplo Windows nativo) ficarão de fora: {unsupported.slice(0, 3).join(", ")}
          </p>
        )}
        <label className="root">
          <input type="checkbox" checked={remember} disabled={busy} onChange={(e) => setRemember(e.target.checked)} /> Lembrar neste navegador
        </label>
        <p className="muted">
          Opcional. Guarda localmente o resultado e o estado de leitura, para a próxima análise ler
          só o que mudou. Isso exige as mesmas contas e projetos: se mudarem, tudo é lido de novo.
        </p>
        <details>
          <summary>O que é guardado</summary>
          <StoredData />
        </details>
        {selectedBytes > largeSelection && (
          <p className="note" data-testid="large">
            Seleção grande: {megabytes(selectedBytes)} MB. A primeira análise pode levar vários minutos e usar mais de 1 GB de memória; feche abas que
            não precisa e mantenha esta aberta. Se a aba travar ou fechar, escolha menos pastas (por exemplo, subpastas de <code>projects</code>).
          </p>
        )}
        <p>
          <button className="primary" disabled={busy || !!blocked} title={blocked || undefined} aria-describedby={blocked ? "motivo" : undefined} onClick={() => void run()}>
            {busy ? "Analisando…" : "Ler pastas"}
          </button>{" "}
          {busy && <button onClick={() => abort.current?.abort()}>Cancelar</button>}
        </p>
        {blocked && <p id="motivo" className="muted">{blocked}</p>}
        {busy && <Analyzing progress={progress} saving={saving} />}
        {finished && !busy && (
          <div className="loading">
            <span>Análise concluída em {duration(finished.seconds)}.</span>
            <ProgressBar label="Progresso da análise" counts={finished.counts} finished />
          </div>
        )}
      </section>
      </div>
      {error && <p role="alert" className="error">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      <section className="panel">
        <Instructions />
      </section>
    </>
  );
}
