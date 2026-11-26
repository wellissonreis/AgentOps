import type { Filters, Overview, TaskDetail as Detail } from "./api";
import { url, useApi } from "./api";
import { Card, Status, Table, Tile, compact, duration, num, when } from "./ui";

const noTasks =
  "Nenhuma ficha instrumentada neste recorte. Lead time, aceite e retrabalho ficam indisponíveis (não são zero); " +
  "fichas só aparecem quando emitidas com agentops event emit.";

export function Tasks({ filters, reload }: { filters: Filters; reload: number }) {
  const state = useApi<Overview>(url("/api/overview", filters), reload);
  return (
    <Card title="Fichas">
      <Status state={state}>
        {(d) =>
          !d.tasks.available ? (
            <p className="notice">{noTasks}</p>
          ) : (
            <Table
              head={["ficha", "estado", "complexidade", "aceite", "lead", "cycle", "tentativas", "entrada", "saída"]}
              empty={noTasks}
              rows={d.tasks.list.map((t) => [
                <a href={`#/tasks/${encodeURIComponent(t.task_id)}`}>{t.task_id}</a>,
                t.state,
                t.complexity,
                t.accepted_at ? when(t.accepted_at, d.query.timezone) : "-",
                duration(t.lead_ms),
                duration(t.cycle_ms),
                num(t.attempts),
                compact(t.tokens.input_total),
                compact(t.tokens.output_total),
              ])}
            />
          )
        }
      </Status>
    </Card>
  );
}

export function TaskDetail({ id, filters, reload }: { id: string; filters: Filters; reload: number }) {
  const state = useApi<Detail>(url(`/api/tasks/${encodeURIComponent(id)}`, filters), reload);
  return (
    <>
      <p><a href="#/tasks">← fichas</a></p>
      <Status state={state}>{(d) => <TaskView d={d} />}</Status>
    </>
  );
}

export function TaskView({ d }: { d: Detail }) {
  const t = d.task;
  const zone = d.query.timezone;
  return (
    <>
      <Card title={`Ficha ${t.task_id} · ${t.state}`}>
        <div className="tiles">
          <Tile label="lead time" value={duration(t.lead_ms)} />
          <Tile label="cycle time" value={duration(t.cycle_ms)} />
          <Tile label="reaberturas" value={num(t.reopens)} note={t.rework_cause ? `causa declarada: ${t.rework_cause}` : undefined} />
          <Tile label="intervenções humanas" value={num(t.human_interventions)} />
          <Tile label="tokens de entrada" value={compact(t.tokens.input_total)} />
          <Tile label="tokens de saída" value={compact(t.tokens.output_total)} />
        </div>
        <p className="muted">A linha do tempo, as fases e os tokens consideram todo o histórico da ficha.</p>
      </Card>
      <Card title="Linha do tempo">
        <Table
          head={["quando", "evento", "situação", "tentativa", "agente", "qualidade"]}
          empty="Sem eventos explícitos."
          rows={t.timeline.map((s) => [
            when(s.ts, zone),
            s.outside_selection ? <span className="muted">{s.kind} (fora do recorte)</span> : s.kind,
            s.status || "-",
            s.attempt_id || "-",
            s.agent || "-",
            s.quality,
          ])}
        />
      </Card>
      <Card title="Fases">
        <Table
          head={["fase", "relógio", "soma", "intervalos", "incompletos"]}
          empty="Nenhuma fase observada."
          rows={Object.entries(t.phases).map(([name, p]) => [
            name,
            duration(p.wall_ms),
            duration(p.sum_ms),
            num(p.intervals),
            num(p.incomplete),
          ])}
        />
      </Card>
      <Card title="Tentativas">
        <Table
          head={["tentativa", "agente", "modelo", "início", "fim", "resultado"]}
          empty="Nenhuma tentativa observada."
          rows={t.attempts.map((a) => [
            a.attempt_id || "-",
            a.agent || "-",
            a.model || "-",
            when(a.first_ts, zone),
            when(a.last_ts, zone),
            a.outcome || "sem resultado",
          ])}
        />
      </Card>
    </>
  );
}
