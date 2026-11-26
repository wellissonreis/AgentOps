import { useState } from "react";
import type { Filters, SessionDetail as Data, ShownEvent } from "./api";
import { url, useApi } from "./api";
import { Card, Pager, Status, Tile, compact, num, when } from "./ui";

const withheld: Record<string, string> = {
  policy: "conteúdo não exibido pela política do projeto",
  blocked: "conteúdo bloqueado pela sanitização",
  removed: "conteúdo removido",
};

export function SessionDetail({ id, filters, reload }: { id: string; filters: Filters; reload: number }) {
  const path = `/api/sessions/${encodeURIComponent(id)}`;
  // Another session or filter returns to the first page.
  const key = url(path, filters);
  const [at, setAt] = useState({ key, page: 1 });
  const page = at.key === key ? at.page : 1;
  const state = useApi<Data>(url(path, filters, { page }), reload);
  return (
    <>
      <p><a href="#/sessions">← sessões</a></p>
      <Status state={state}>
        {(d) => (
          <>
            <Card title={`Sessão ${d.session.source_session_id || d.session.session_id}`}>
              <p className="muted">
                {d.session.provider}/{d.session.account} · modelos: {d.session.models.join(", ") || "não informado"} · agentes:{" "}
                {d.session.agents.join(", ") || "não informado"} · números do recorte filtrado
              </p>
              <div className="tiles">
                <Tile label="eventos" value={num(d.session.events)} />
                <Tile label="mensagens" value={num(d.session.messages)} />
                <Tile label="ferramentas" value={num(d.session.tool_calls)} />
                <Tile label="tokens de entrada" value={compact(d.session.tokens.input_total)} />
                <Tile label="tokens de saída" value={compact(d.session.tokens.output_total)} />
              </div>
              {d.content_policy !== "content" && (
                <p className="notice">Projeto em modo somente metadados: entradas e saídas textuais não são exibidas.</p>
              )}
            </Card>
            <Card title="Entradas e saídas (sanitizadas)">
              {d.events.map((e) => <Event key={e.event_id} e={e} timeZone={d.query.timezone} />)}
              <Pager page={d.pagination.page} size={d.pagination.page_size} total={d.pagination.total} onPage={(p) => setAt({ key, page: p })} />
            </Card>
          </>
        )}
      </Status>
    </>
  );
}

export function Event({ e, timeZone }: { e: ShownEvent; timeZone: string }) {
  const u = e.usage;
  return (
    <article className="event">
      <header>
        <span className="muted">{when(e.ts, timeZone)}</span>
        <strong>{e.kind}</strong>
        {typeof e.tool === "string" && <span>{e.tool}</span>}
        {e.status && <span className="muted">{e.status}</span>}
        {(e.agent || e.model) && <span className="muted">{[e.agent, e.model].filter(Boolean).join(" · ")}</span>}
        {e.observed_bytes !== undefined && <span className="muted">{num(e.observed_bytes)} bytes</span>}
      </header>
      {u && (
        <p className="muted">
          entrada {num(u.input_total)} · cache lido {num(u.cache_read)} · saída {num(u.output_total)} ({u.sample_kind})
        </p>
      )}
      {e.content ? (
        <details open={e.kind.startsWith("message.")}>
          <summary>
            texto
            {e.content.redactions?.length ? ` · redigido: ${e.content.redactions.join(", ")}` : ""}
            {e.content.omitted_bytes ? ` · ${num(e.content.omitted_bytes)} bytes omitidos` : ""}
          </summary>
          {/* Rendered as text only: never interpreted as HTML. */}
          <pre>{e.content.text}</pre>
        </details>
      ) : (
        e.content_withheld && (
          <p className="muted">{withheld[e.content_withheld] ?? `conteúdo indisponível (${e.content_withheld})`}</p>
        )
      )}
    </article>
  );
}
