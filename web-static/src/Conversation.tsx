// The text of one session, read again from the selected files when asked. It is
// held only while this component is mounted.
import { useEffect, useState } from "react";
import { reselect, type Reader, type Selection } from "./conversation";
import { dayKey } from "./data";
import { dayLabel, n, time } from "./format";
import type { Limits, ReadResponse, SessionRef } from "./types";

const limits: Limits = { message_bytes: 4000, total_bytes: 2 << 20, tools: true, main_only: false };
const roles = { user: "Prompt", assistant: "Resposta", tool: "Ferramenta" } as const;

export function Conversation({ session, selection, reader }: { session: SessionRef; selection: Selection; reader: Reader }) {
  const [loaded, setLoaded] = useState<{ response?: ReadResponse; error?: string } | null>(null);
  const live = selection.sources.length > 0;
  useEffect(() => {
    if (!live) return;
    const controller = new AbortController();
    reader(selection, [session], limits, controller.signal).then(
      (response) => !controller.signal.aborted && setLoaded({ response }),
      (e) => !controller.signal.aborted && setLoaded({ error: e instanceof Error ? e.message : String(e) }),
    );
    return () => controller.abort();
  }, [session.provider, session.account, session.id, selection.sources]);

  const again = (why: string) => (
    <div className="panel">
      <p role="alert">
        {why} {reselect.replace(/ em Fontes\.$/, " em ")}<a href="#fontes">Fontes</a>.
      </p>
      <p className="muted small">O navegador não guarda o acesso às pastas, e o texto das conversas nunca é gravado.</p>
    </div>
  );
  if (!live) return again("Nenhuma pasta está acessível nesta visita.");
  if (!loaded) return <p role="status">Lendo a conversa…</p>;
  if (loaded.error) return again(`Falha ao ler: ${loaded.error}.`);
  const t = loaded.response!.sessions[0];
  if (!t?.found) return again("Os arquivos desta sessão não puderam ser lidos na seleção atual.");
  return (
    <div className="panel">
      <p className="muted small">
        Lido agora dos seus arquivos, sanitizado (sem garantia de anonimização) e só em memória: some ao fechar. Sem saídas de ferramentas.
      </p>
      {!!loaded.response!.errors?.length && <p role="alert" className="error">Leitura incompleta. {reselect}</p>}
      {!t.messages.length && <p className="muted">Sem mensagens de texto.</p>}
      <ol className="messages" aria-label="Mensagens">
        {t.messages.map((m, i) => (
          <li key={i} className={m.role}>
            <div className="muted small">
              <b>{roles[m.role]}</b>
              {m.tool && ` · ${m.tool}`}
              {m.side && " · subagente"}
              {m.ts && ` · ${dayLabel(dayKey(Date.parse(m.ts)))} ${time(Date.parse(m.ts))}`}
            </div>
            <pre>{m.text}</pre>
            {!!m.cut && <div className="muted small">truncado: {n(m.cut)} bytes omitidos</div>}
          </li>
        ))}
      </ol>
      {!!t.omitted && <p className="notice">{n(t.omitted)} mensagens omitidas pelo limite total.</p>}
    </div>
  );
}
