// The shell: header, tabs by hash, global filters. Without analyzed data only
// "Fontes" exists; the other tabs and the filters are not rendered.
import { useEffect, useMemo, useRef, useState } from "react";
import type { Analyze } from "./analyze";
import { Compare } from "./Compare";
import type { Reader } from "./conversation";
import { Coverage, Errors } from "./Coverage";
import { ExportDialog } from "./ExportDialog";
import { agg, baseName, buildData, noFilters, periodRange, periods, type Period, type Prices } from "./data";
import { n } from "./format";
import { clearAll, read, write, type Ratings } from "./local";
import { SessionDialog } from "./SessionDialog";
import type { Source } from "./select";
import { Sources } from "./Sources";
import { load, wipe } from "./storage";
import type { Result } from "./types";
import { Overview, Projects, Rated, Sessions, Settings, Usage, type ViewProps } from "./views";

const tabs = [
  ["visao", "Visão geral"],
  ["comparar", "Comparar A × B"],
  ["consumo", "Consumo"],
  ["sessoes", "Sessões"],
  ["avaliacoes", "Avaliações"],
  ["projetos", "Projetos"],
  ["fontes", "Fontes"],
  ["ajustes", "Ajustes"],
] as const;
type Route = (typeof tabs)[number][0];

const noData = "Nenhum registro de uso nas pastas e projetos escolhidos: não há o que mostrar. Confira as pastas, os projetos marcados e a cobertura abaixo.";
const emptyFilters = { period: "30" as Period, ...noFilters };

interface Shown {
  result: Result;
  /** Set while this exact result is what the browser holds. */
  savedAt: string | null;
  /** Read from the browser, not analyzed in this visit. */
  restored: boolean;
}

const noReader: Reader = () => Promise.reject(new Error("leitura indisponível"));

export function App({ analyze, reader = noReader }: { analyze: Analyze; reader?: Reader }) {
  const [shown, setShown] = useState<Shown | null>(null);
  const [remembered, setRemembered] = useState(false);
  const [hash, setHash] = useState(() => location.hash);
  const [filters, setFilters] = useState(emptyFilters);
  const [ratings, setRatings] = useState<Ratings>(() => read("ratings", {}));
  const [prices, setPrices] = useState<Prices>(() => read("prices", {}));
  const [open, setOpen] = useState<string | null>(null);
  /** The export dialog, maybe of one session only. */
  const [exporting, setExporting] = useState<{ session?: string } | null>(null);
  /** The selected files, in memory only: gone on reload. */
  const [sources, setSources] = useState<Source[]>([]);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  /** Remounts the sources, which drops the selection and aborts an analysis. */
  const [generation, setGeneration] = useState(0);
  const analyzed = useRef(false); // an analysis of this visit beats the stored one
  const hadData = useRef(false);

  const data = useMemo(() => (shown ? buildData(shown.result) : null), [shown?.result]);
  const available = !!data?.requests.length;
  const asked = hash.slice(1);
  const route: Route = !available ? "fontes" : (tabs.find(([id]) => id === asked)?.[0] ?? "visao");

  function go(next: Route) {
    history.replaceState(null, "", `#${next}`);
    setHash(`#${next}`);
  }

  useEffect(() => {
    const changed = () => {
      setHash(location.hash);
      setOpen(null);
      setExporting(null);
      document.documentElement.scrollTop = 0;
    };
    addEventListener("hashchange", changed);
    return () => removeEventListener("hashchange", changed);
  }, []);
  // Without data every other address leads to the sources.
  useEffect(() => {
    if (!available && location.hash !== "#fontes") go("fontes");
  }, [available, hash]);

  /** Shows a result; the first one with data opens the comparison. */
  function show(next: Shown) {
    const has = next.result.detail.requests.length > 0;
    if (has && !hadData.current) go("comparar");
    hadData.current = has;
    setShown(next);
    setFilters((f) => (has ? f : emptyFilters));
    setOpen(null);
    setExporting(null);
  }

  useEffect(() => {
    if (typeof indexedDB === "undefined") return;
    load().then(
      (saved) => {
        if (!saved) return;
        setRemembered(true);
        if (analyzed.current) return;
        if (saved.result.detail) show({ result: saved.result, savedAt: saved.savedAt, restored: true });
        else setNotice("Os dados lembrados são de uma versão anterior da página: selecione as pastas e analise de novo.");
      },
      () => {},
    );
  }, []);

  function onResult(result: Result) {
    analyzed.current = true;
    setNotice(result.detail.requests.length ? "" : noData);
    show({ result, savedAt: null, restored: false });
  }

  function onSaved(savedAt: string | null, failure?: string) {
    if (!savedAt) return setError(`Não foi possível salvar: ${failure}`);
    setRemembered(true);
    setShown((s) => s && { ...s, savedAt });
    setNotice((text) => [text === noData ? noData : "", "Lembrado neste navegador: a próxima análise lê só o que mudou."].filter(Boolean).join(" "));
  }

  async function erase() {
    analyzed.current = true;
    hadData.current = false;
    setGeneration((g) => g + 1);
    setShown(null);
    setRemembered(false);
    setFilters(emptyFilters);
    setRatings({});
    setPrices({});
    setOpen(null);
    setExporting(null);
    setSources([]);
    setError("");
    setNotice("");
    clearAll();
    go("fontes");
    try {
      await wipe();
      setNotice("Dados locais apagados.");
    } catch (e) {
      setError(`Não foi possível apagar: ${e instanceof Error ? e.message : String(e)}`);
    }
  }

  const all = !!data && available;
  const range = periodRange(filters.period);
  const selection = useMemo(
    () => (data ? agg(data, range.from, range.to, filters, prices) : null),
    [data, range.from, range.to, filters.project, filters.model, filters.source, prices],
  );

  const options = (values: string[], label: (v: string) => string, everything: string) => [
    <option key="" value="">{everything}</option>,
    ...values.map((v) => <option key={v} value={v}>{label(v)}</option>),
  ];
  const repeated = new Set(data?.projects.map(baseName).filter((b, i, list) => list.indexOf(b) !== i));
  const projectLabel = (p: string) => (repeated.has(baseName(p)) ? p : baseName(p));
  const keep = (v: string, list: string[]) => (list.includes(v) ? v : "");
  // A new analysis may not have what a filter points at.
  useEffect(() => {
    if (!data) return;
    setFilters((f) => ({ ...f, project: keep(f.project, data.projects), model: keep(f.model, data.models), source: keep(f.source, data.sources) }));
  }, [data]);

  const view: ViewProps | null = all
    ? {
        data: data!,
        agg: selection!,
        filters,
        prices,
        ratings,
        open: setOpen,
        rate: (key, change) =>
          setRatings((r) => {
            const next = { ...r, [key]: { ...r[key], ...change } };
            write("ratings", next);
            return next;
          }),
        setPrices: (next) => {
          setPrices(next);
          write("prices", next);
        },
        filterProject: (project) => {
          setFilters((f) => ({ ...f, project }));
          location.hash = "sessoes";
        },
        erase: () => void erase(),
        projectLabel,
      }
    : null;
  const session = open && data ? data.sessions.find((s) => s.key === open) : undefined;
  const live = { sources, roots: shown?.result.roots ?? [] };
  const exportButton = <button className="primary" onClick={() => setExporting({})}>Analisar com IA</button>;

  return (
    <div className="viz-root">
      <header>
        <div className="wrap">
          <div className="top">
            <a className="brand" href={available ? "#visao" : "#fontes"}>
              <span className="mark" aria-hidden="true" />
              AgentOps
            </a>
            <span className="tagline">tokens dos seus agentes de código</span>
            {all && <span className="pill">{n(data!.requests.length)} requisições · {n(data!.sessions.filter((s) => s.requests.length).length)} sessões</span>}
            {available && route !== "fontes" && exportButton}
          </div>
          <nav className="tabs" aria-label="Abas">
            {tabs.filter(([id]) => available || id === "fontes").map(([id, label]) => (
              <a key={id} href={`#${id}`} aria-current={route === id ? "page" : undefined}>{label}</a>
            ))}
          </nav>
        </div>
      </header>
      <main>
        {all && route !== "fontes" && route !== "ajustes" && (
          <div className="filters" role="group" aria-label="Filtros">
            {route !== "comparar" && (
              <label>
                Período
                <select value={filters.period} onChange={(e) => setFilters({ ...filters, period: e.target.value as Period })}>
                  {periods.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                </select>
              </label>
            )}
            <label>
              Projeto
              <select value={filters.project} onChange={(e) => setFilters({ ...filters, project: e.target.value })}>
                {options(data!.projects, projectLabel, "Todos")}
              </select>
            </label>
            <label>
              Modelo
              <select value={filters.model} onChange={(e) => setFilters({ ...filters, model: e.target.value })}>
                {options(data!.models, (m) => m, "Todos")}
              </select>
            </label>
            <label>
              Conta
              <select value={filters.source} onChange={(e) => setFilters({ ...filters, source: e.target.value })}>
                {options(data!.sources, (s) => s, "Todas")}
              </select>
            </label>
          </div>
        )}
        {error && <p role="alert" className="notice error">{error}</p>}
        {notice && <p role="status" className="notice">{notice}</p>}
        {shown?.restored && (
          <p className="note">Resultado salvo neste navegador em {new Date(shown.savedAt!).toLocaleString("pt-BR")}. Não é atualizado sozinho.</p>
        )}
        {shown && route !== "ajustes" && <Errors errors={shown.result.errors} />}

        {view && (route === "visao" || route === "comparar") && <div className="actions">{exportButton}</div>}
        {view && route === "visao" && <Overview {...view} />}
        {view && route === "comparar" && <Compare {...view} />}
        {view && route === "consumo" && <Usage {...view} />}
        {view && route === "sessoes" && <Sessions {...view} />}
        {view && route === "avaliacoes" && <Rated {...view} />}
        {view && route === "projetos" && <Projects {...view} />}
        {view && route === "ajustes" && <Settings {...view} />}

        <div hidden={route !== "fontes"}>
          <Sources
            key={generation}
            analyze={analyze}
            onSelection={setSources}
            remembered={remembered}
            onStart={() => {
              analyzed.current = true;
              setError("");
              setNotice("");
            }}
            onResult={onResult}
            onSaved={onSaved}
          />
          {shown && <Coverage result={shown.result} selection={view?.agg} />}
          {remembered && !available && (
            <p><button onClick={() => void erase()}>Apagar dados lembrados</button></p>
          )}
        </div>
      </main>
      {view && session && !exporting && (
        <SessionDialog {...view} session={session} selection={live} reader={reader} exportSession={() => setExporting({ session: session.key })} close={() => setOpen(null)} />
      )}
      {view && exporting && (
        <ExportDialog
          {...view} result={shown!.result} period={filters.period} selection={live} reader={reader} close={() => setExporting(null)}
          comparing={route === "comparar"} session={data!.sessions.find((s) => s.key === exporting.session)}
        />
      )}
    </div>
  );
}
