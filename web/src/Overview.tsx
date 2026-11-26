import type { Filters, Overview as Data } from "./api";
import { url, useApi } from "./api";
import { Card, Columns, Status, Table, Tile, compact, num, when } from "./ui";

export function Overview({ filters, reload }: { filters: Filters; reload: number }) {
  const state = useApi<Data>(url("/api/overview", filters), reload);
  return <Status state={state}>{(d) => <OverviewView d={d} />}</Status>;
}

export function OverviewView({ d }: { d: Data }) {
  const t = d.totals.tokens;
  const days = d.by_day.filter((g) => g.key !== "unknown");
  return (
    <>
      {d.totals.events === 0 && (
        <p className="notice">Nenhum evento neste recorte. Isso indica ausência de dados importados, não atividade zero.</p>
      )}
      <div className="tiles">
        <Tile label="sessões" value={num(d.totals.sessions)} />
        <Tile label="eventos" value={num(d.totals.events)} />
        <Tile label="mensagens" value={num(d.totals.messages)} />
        <Tile label="chamadas de ferramenta" value={num(d.totals.tool_calls)} />
        <Tile label="tokens de entrada" value={compact(t.input_total)} note={`cache lido ${compact(t.cache_read)}`} />
        <Tile label="tokens de saída" value={compact(t.output_total)} note={`raciocínio ${compact(t.reasoning_output)}`} />
      </div>
      <Card title="Cobertura das fontes">
        <Table
          head={["fonte", "situação", "eventos", "sessões", "amostras de uso", "último evento"]}
          empty="Nenhuma fonte selecionada."
          rows={d.coverage.map((c) => [
            `${c.provider}/${c.account}`,
            c.available ? "com dados" : <strong className="warn">lacuna: sem eventos</strong>,
            num(c.events),
            num(c.sessions),
            num(c.usage_samples),
            c.available ? when(c.last_ts, d.query.timezone) : "-",
          ])}
        />
        {(d.quality.undated_excluded > 0 || d.quality.undated_included > 0) && (
          <p className="muted">
            Eventos sem data: {num(d.quality.undated_excluded)} fora do período, {num(d.quality.undated_included)} incluídos.
          </p>
        )}
      </Card>
      <Card title="Por dia (somente dias com eventos)">
        <div className="pair">
          <Columns title="tokens de entrada" points={days.map((g) => ({ label: g.key!, value: g.tokens.input_total }))} />
          <Columns title="tokens de saída" points={days.map((g) => ({ label: g.key!, value: g.tokens.output_total }))} />
        </div>
      </Card>
    </>
  );
}
