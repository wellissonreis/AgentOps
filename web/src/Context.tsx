import type { ContextReport, Filters } from "./api";
import { url, useApi } from "./api";
import { Card, Status, Table, Tile, num, when } from "./ui";

export function Context({ filters, reload }: { filters: Filters; reload: number }) {
  const state = useApi<ContextReport>(url("/api/context", filters), reload);
  return <Status state={state}>{(d) => <ContextView d={d} />}</Status>;
}

export function ContextView({ d }: { d: ContextReport }) {
  const c = d.counts;
  const short = (s: string) => s.slice(0, 12);
  return (
    <>
      <p className="muted">
        {d.note}. Contexto interno do modelo e tokens por resposta de ferramenta: indisponíveis. Listas mostram até {d.listed_limit} itens.
      </p>
      <div className="tiles">
        <Tile label="leituras de arquivo" value={num(c.file_reads)} note={`${num(c.reads_without_path)} sem caminho`} />
        <Tile label="releituras, mesmo conteúdo" value={num(c.rereads.same_content)} />
        <Tile label="releituras, conteúdo diferente" value={num(c.rereads.different_content)} />
        <Tile label="releituras potenciais" value={num(c.rereads.potential)} />
        <Tile label="grupos duplicados" value={num(c.exact_duplicate_groups)} />
        <Tile label="chamadas AI-Memory" value={num(c.memory_calls)} note={`${num(c.repeated_memory_queries)} consultas repetidas`} />
        <Tile label="compactações" value={num(c.compactions)} />
      </div>
      <Card title="Cobertura das fontes de contexto">
        <Table
          head={["fonte", "situação", "contagem", "nota"]}
          empty="Sem fontes."
          rows={d.sources.map((s) => [s.name, s.status, num(s.count), s.note])}
        />
      </Card>
      <Card title="Releituras">
        <Table
          head={["sessão", "caminho", "trecho", "classe", "após compactação"]}
          empty="Nenhuma releitura observada."
          rows={d.rereads.map((r) => [short(r.session_id), r.path, r.range || "-", r.class, r.after_compaction ? "sim" : "não"])}
        />
      </Card>
      <Card title="Chamadas AI-Memory">
        <Table
          head={["sessão", "ferramenta", "situação", "latência (ms)", "resposta (bytes)"]}
          empty="Nenhuma chamada observada."
          rows={d.memory_calls.map((m) => [short(m.session_id), m.tool, m.status || "-", num(m.latency_ms), num(m.response_bytes)])}
        />
      </Card>
      <Card title="Compactações">
        <Table
          head={["sessão", "quando", "tokens antes", "tokens depois"]}
          empty="Nenhuma compactação observada."
          rows={d.compactions.map((x) => [short(x.session_id), when(x.ts, d.query.timezone), num(x.pre_tokens), num(x.post_tokens)])}
        />
      </Card>
      <Card title="Conteúdos idênticos">
        <Table
          head={["hash", "ocorrências", "bytes cada"]}
          empty="Nenhuma duplicata exata."
          rows={d.duplicates.map((x) => [short(x.sha256), num(x.count), num(x.bytes_each)])}
        />
      </Card>
    </>
  );
}
