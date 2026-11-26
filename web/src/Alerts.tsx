import type { AlertRule, AlertsReport, Filters } from "./api";
import { url, useApi } from "./api";
import { Card, Status, Table, compact, num } from "./ui";

const names: Record<string, string> = {
  atypical_consumption: "consumo atípico",
  tool_repetition: "repetição de ferramenta",
  repeated_reads: "releituras",
  waiting: "espera",
  blocked: "bloqueios",
  account: "conta indevida",
};

const statuses: Record<string, string> = {
  alert: "alerta",
  ok: "sem alerta",
  insufficient_data: "dados insuficientes (não é zero)",
  disabled: "desativada",
};

export function Alerts({ filters, reload }: { filters: Filters; reload: number }) {
  const state = useApi<AlertsReport>(url("/api/alerts", filters), reload);
  return <Status state={state}>{(d) => <AlertsView d={d} />}</Status>;
}

function Rule({ r }: { r: AlertRule }) {
  return (
    <Card title={`${names[r.rule] ?? r.rule} · ${statuses[r.status] ?? r.status}`}>
      <p className="muted">
        {r.definition}. Avaliados: {num(r.evaluated)}; sem dados: {num(r.missing)}.
        {r.total_alerts > r.alerts.length && ` Mostrando ${r.alerts.length} de ${num(r.total_alerts)}.`}
      </p>
      {r.alerts.length > 0 && (
        <Table
          head={["onde", "valor", "limite", "denominador", "evidência"]}
          empty=""
          rows={r.alerts.map((a) => [
            a.session_id ? (
              <a href={`#/sessions/${encodeURIComponent(a.session_id)}`}>{a.subject}</a>
            ) : a.task_id ? (
              <a href={`#/tasks/${encodeURIComponent(a.task_id)}`}>{a.subject}</a>
            ) : (
              a.subject
            ),
            compact(a.value),
            a.limit ? compact(a.limit) : "nenhum permitido",
            num(a.denominator),
            a.evidence,
          ])}
        />
      )}
    </Card>
  );
}

export function AlertsView({ d }: { d: AlertsReport }) {
  return (
    <>
      <p className="notice">{d.alerts.note}. Nada é enviado.</p>
      {d.events === 0 && <p className="notice">Nenhum evento neste recorte: ausência de dados, não de problemas.</p>}
      {d.alerts.rules.map((r) => <Rule key={r.rule} r={r} />)}
    </>
  );
}
