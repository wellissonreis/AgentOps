import { dayKey, type Agg } from "./data";
import { n } from "./format";
import type { Result } from "./types";

export const counters: Record<string, string> = {
  Unauthorized: "fora das raízes marcadas",
  Corrupt: "linhas ilegíveis",
  Oversized: "linhas grandes demais",
  Rejected: "eventos inutilizáveis",
  SkippedFiles: "arquivos ignorados",
  Failed: "arquivos com erro",
  Unknown: "registros desconhecidos",
  OutOfScope: "registros fora das raízes",
  Resets: "contadores que voltaram",
  Gaps: "uso não atribuível",
};

export function Errors({ errors }: { errors: string[] }) {
  if (!errors.length) return null;
  return (
    <div role="alert" className="notice error">
      <strong>Algumas fontes falharam; os totais estão incompletos.</strong>
      <ul>{errors.map((e) => <li key={e}>{e}</li>)}</ul>
      <p>Se um log estava sendo escrito durante a leitura, adicione a pasta novamente.</p>
    </div>
  );
}

export function Coverage({ result, selection }: { result: Result; selection?: Agg }) {
  const { report, detail } = result;
  const day = (ts?: string) => (ts ? dayKey(Date.parse(ts)) : "—");
  const quota = (provider: string, account: string) =>
    detail?.sessions.filter((s) => s.provider === provider && s.account === account && s.quota).at(-1)?.quota;
  return (
    <section className="panel">
      <h2>Cobertura e lacunas</h2><p>Cobertura registrada: todos os dados incluídos na análise, sem aplicar período ou filtros da página.</p>
      {selection && <p>Cobertura do recorte atual: {n(selection.sessions.length)} sessões, {n(selection.total.n)} amostras de uso e {n(selection.total.v[0])} tokens de input. Arquivos e exclusões são contados por leitura, não por recorte.</p>}
      <ul aria-label="Cobertura">
        {report.coverage.map((c) => {
          const q = quota(c.provider, c.account);
          return (
            <li key={`${c.provider}/${c.account}`}>
              <strong>{c.provider}/{c.account}</strong>:{" "}
              {c.available
                ? `${n(c.events)} eventos, ${n(c.sessions)} sessões, ${n(c.usage_samples)} amostras de uso, ${day(c.first_ts)} a ${day(c.last_ts)}`
                : "sem dados nas raízes marcadas"}
              {q && `; cota ${q.plan ?? ""}: ${n(q.used_percent)}% da janela de ${n(q.window_minutes / 60)} h`}
            </li>
          );
        })}
      </ul>
      <ul aria-label="Lacunas">
        {result.runs.map((r, i) => {
          const gaps = Object.entries(counters).filter(([k]) => r.summary[k] > 0);
          return (
            <li key={i}>
              {r.provider}/{r.account}: {r.summary.Files ?? 0} arquivos
              {r.summary.Unchanged > 0 && `, ${r.summary.Unchanged} sem mudança desde a última análise`}
              {gaps.map(([k, text]) => `; ${r.summary[k]} ${text}`)}
            </li>
          );
        })}
        <li>
          Eventos sem data: {report.quality.undated_included}; amostras cumulativas não somadas: {report.quality.cumulative_samples_not_summed};
          uso sem amostra: {report.quality.usage_events_without_sample}; resets: {report.quality.counter_resets}; tokens não atribuídos:{" "}
          {n(report.quality.unattributed_total_tokens)}
        </li>
      </ul>
      <p className="muted small">
        Claude: uso deduplicado por <code>message.id</code>, sem o modelo <code>&lt;synthetic&gt;</code>. Codex: <code>token_usage_record</code> quando
        existe, senão o delta de <code>token_count</code>; o input do Codex inclui o cache e é separado aqui.
      </p>
      <p className="muted small">Quando há dados lembrados, os totais os incluem, mas as lacunas por fonte contam só o que foi lido desta vez.</p>
      <p className="muted small">Contagens do que foi observado nos logs; não representam cobrança do provedor.</p>
    </section>
  );
}
