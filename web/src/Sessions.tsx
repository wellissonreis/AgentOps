import { useState } from "react";
import type { Filters, SessionList } from "./api";
import { url, useApi } from "./api";
import { Card, Pager, Status, Table, compact, num, when } from "./ui";

export function Sessions({ filters, reload }: { filters: Filters; reload: number }) {
  // A filter change returns to the first page.
  const key = url("", filters);
  const [at, setAt] = useState({ key, page: 1 });
  const page = at.key === key ? at.page : 1;
  const state = useApi<SessionList>(url("/api/sessions", filters, { page }), reload);
  return (
    <Card title="Sessões">
      <Status state={state}>
        {(d) => (
          <>
            <Table
              head={["sessão", "fonte", "modelos", "último evento", "mensagens", "ferramentas", "entrada", "saída"]}
              empty="Nenhuma sessão neste recorte."
              rows={d.sessions.map((s) => [
                <a href={`#/sessions/${encodeURIComponent(s.session_id)}`}>{(s.source_session_id || s.session_id).slice(0, 12)}</a>,
                `${s.provider}/${s.account}`,
                s.models.join(", ") || "não informado",
                when(s.last_ts, d.query.timezone),
                num(s.messages),
                num(s.tool_calls),
                compact(s.tokens.input_total),
                compact(s.tokens.output_total),
              ])}
            />
            <Pager page={d.pagination.page} size={d.pagination.page_size} total={d.pagination.total} onPage={(p) => setAt({ key, page: p })} />
          </>
        )}
      </Status>
    </Card>
  );
}
