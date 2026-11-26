import type { Filters, Group, Overview } from "./api";
import { url, useApi } from "./api";
import { Card, Status, Table, Tile, num } from "./ui";

export function Consumption({ filters, reload }: { filters: Filters; reload: number }) {
  const state = useApi<Overview>(url("/api/overview", filters), reload);
  return <Status state={state}>{(d) => <ConsumptionView d={d} />}</Status>;
}

function TokenTable({ title, groups }: { title: string; groups: Group[] }) {
  return (
    <Card title={title}>
      <Table
        head={["chave", "amostras", "entrada total", "sem cache", "cache lido", "cache escrito", "saída", "raciocínio", "campos ausentes"]}
        empty="Sem dados no recorte."
        rows={groups.map((g) => {
          const t = g.tokens;
          return [
            g.key,
            num(t.samples),
            num(t.input_total),
            num(t.input_uncached),
            num(t.cache_read),
            num(t.cache_write),
            num(t.output_total),
            num(t.reasoning_output),
            Object.entries(t.missing ?? {}).map(([k, v]) => `${k}: ${v}`).join(", ") || "-",
          ];
        })}
      />
    </Card>
  );
}

export function ConsumptionView({ d }: { d: Overview }) {
  const s = d.tasks.summary;
  const c = d.tasks.correlation;
  const per = s?.tokens_per_accept;
  return (
    <>
      <p className="muted">
        Tokens vêm dos logs locais; não são custo nem cota. Cache lido está dentro da entrada total e raciocínio dentro da saída.
        Soma com campos ausentes é parcial.
      </p>
      <div className="tiles">
        <Tile label="entrada por entrega aceita" value={num(per?.input_total)} note={per ? `${per.accepted_with_usage} de ${per.accepted} aceitas com uso` : "sem fichas instrumentadas"} />
        <Tile label="saída por entrega aceita" value={num(per?.output_total)} />
        <Tile
          label="entrada não atribuída"
          value={num(s?.unattributed_tokens.input_total)}
          note={s ? `${num(s.unattributed_tokens.samples)} amostras não atribuídas` : undefined}
        />
        <Tile label="amostras atribuídas a fichas" value={`${num(c.usage_samples_attributed)} de ${num(c.usage_samples)}`} />
      </div>
      <TokenTable title="Por conta" groups={d.by_account} />
      <TokenTable title="Por modelo" groups={d.by_model} />
      <TokenTable title="Por agente" groups={d.by_agent} />
      <TokenTable title="Por dia" groups={d.by_day} />
      <Card title="Ferramentas">
        <Table
          head={["provedor", "ferramenta", "nível", "iniciadas", "concluídas", "erros"]}
          empty="Nenhuma ferramenta no recorte."
          rows={d.tools.map((t) => [t.provider, t.tool, t.level, num(t.started), num(t.completed), num(t.errors)])}
        />
      </Card>
    </>
  );
}
