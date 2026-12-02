import { useState } from "react";
import { Bar, Line } from "./charts";
import { Conversation } from "./Conversation";
import type { Reader, Selection } from "./conversation";
import { agg, costOf, input, kinds, T, type SessionInfo } from "./data";
import { c, n, pct, time, Value } from "./format";
import { useModal } from "./modal";
import { costText, Flags, SessionName, Stars, Strip, type ViewProps } from "./views";

const tags = ["Resolveu de primeira", "Precisou de retrabalho", "Perdeu o rumo", "Exploração"];

const duration = (ms: number) => (ms < 36e5 ? `${Math.round(ms / 6e4)} min` : `${(ms / 36e5).toLocaleString("pt-BR", { maximumFractionDigits: 1 })} h`);

/** The whole session, whatever the period and filters. */
const views = [["resumo", "Resumo"], ["conversa", "Conversa"]] as const;

type Props = ViewProps & { session: SessionInfo; selection: Selection; reader: Reader; exportSession(): void; close(): void };

export function SessionDialog({ data, session, prices, ratings, rate, close, projectLabel, selection, reader, exportSession }: Props) {
  const button = useModal(close);
  const [view, setView] = useState<(typeof views)[number][0]>("resumo");
  const index = data.sessions.indexOf(session);
  const whole = agg({ ...data, requests: session.requests, events: data.events.filter((e) => e.session === index) }, null, null, undefined, prices);
  const s = whole.sessions[0];
  const total = s ? input(s.sum) : 0;
  const tools = new Map<string, number>();
  for (const e of session.events) if (e.kind === kinds.toolCall && e.tool) tools.set(e.tool, (tools.get(e.tool) ?? 0) + 1);
  const list = [...tools].sort((a, b) => b[1] - a[1]);
  const rating = ratings[session.key] ?? {};
  return (
    <div className="overlay" onClick={(e) => e.target === e.currentTarget && close()}>
      <div className="dialog" role="dialog" aria-modal="true" aria-label={`Sessão ${session.id}`}>
        <div className="head">
          <div>
            <h2><SessionName s={session} projectLabel={projectLabel} ts={s?.first ?? null} /></h2>
            <div className="muted mono">{session.id} · {session.project}</div>
          </div>
          <button ref={button} onClick={close}>Fechar</button>
        </div>
        <div><button className="primary" onClick={exportSession}>Analisar com IA</button></div>
        <div className="seg" role="group" aria-label="Seção da sessão">
          {views.map(([id, label]) => <button key={id} aria-pressed={view === id} onClick={() => setView(id)}>{label}</button>)}
        </div>
        {view === "conversa" ? (
          <Conversation session={{ provider: session.provider, account: session.account, id: session.id }} selection={selection} reader={reader} />
        ) : (
          <>
            {s && (
              <div className="strips">
                <Strip k="Nota" v={`${session.score.value}/100`} />
                <Strip k="Input total" v={<Value sum={s.sum} column={T.total} compact />} s={`${pct(session.score.cacheShare)} do cache`} />
                <Strip k="Output" v={<Value sum={s.sum} column={T.output} compact />} s={s.sum.v[T.reasoning] !== null && `${c(s.sum.v[T.reasoning])} de raciocínio`} />
                <Strip k="Prompts" v={n(whole.prompts)} s={`${c(session.score.perPrompt)} por prompt`} />
                <Strip k="Compactações" v={n(whole.compactions)} />
                {s.first !== null && <Strip k="Duração" v={duration(s.last! - s.first)} s={`${time(s.first)} a ${time(s.last!)}`} />}
                <Strip k="Custo estimado" v={costText(s.cost)} />
              </div>
            )}
            <div className="panel"><h3>Composição do custo estimado</h3>
              {[...session.models].map(m => <p key={m}>{m}: {costText(costOf(session.requests.filter(r => r.model === m), prices))}</p>)}
              <p>Sem marca de subagente (aproximado como principal): {costText(costOf(session.requests.filter(r => !r.side), prices))}</p>
              {session.requests.some(r => r.side) ? <p>Subagente/sidechain: {costText(costOf(session.requests.filter(r => r.side), prices))}</p> : <p>Não há atribuição a subagentes/sidechain registrada nos dados.</p>}
            </div>
            <h3>Alertas</h3>
            <Flags s={session} />
            <div className="panel">
              <h3>Contexto por requisição</h3>
              <p className="muted small">Input total de cada chamada do agente principal. Quedas bruscas costumam ser compactações.</p>
              <Line
                points={session.requests
                  .filter((r) => !r.side && r.v[T.total] !== null)
                  .map((r, i) => ({
                    v: r.v[T.total]!,
                    tip: (
                      <>
                        <b>Requisição {i + 1}</b>
                        {r.ts !== null && <div>{time(r.ts)}</div>}
                        <div>Contexto: {n(r.v[T.total])}</div>
                        <div>Output: {n(r.v[T.output])}</div>
                        <div>{r.model}</div>
                      </>
                    ),
                  }))}
              />
            </div>
            <div className="grid two">
              <div className="panel">
                <h3>Ferramentas ({n(whole.toolCalls)} chamadas, {n(whole.toolErrors)} erros)</h3>
                {list.length ? (
                  <table>
                    <tbody>
                      {list.slice(0, 12).map(([name, count]) => (
                        <tr key={name}><td className="small">{name}</td><td className="plot"><Bar share={count / list[0][1]} /></td><td className="num">{n(count)}</td></tr>
                      ))}
                    </tbody>
                  </table>
                ) : (
                  <p className="muted">Nenhuma registrada.</p>
                )}
              </div>
              <div className="panel">
                <h3>Sua avaliação</h3>
                <Stars session={session.key} rating={rating} rate={rate} />
                <label className="field">
                  Etiqueta
                  <select value={rating.tag ?? ""} onChange={(e) => rate(session.key, { tag: e.target.value })}>
                    <option value="">—</option>
                    {tags.map((t) => <option key={t}>{t}</option>)}
                  </select>
                </label>
                <label className="field">Resultado da tarefa
                  <select value={rating.result ?? ""} onChange={e => rate(session.key, { result: e.target.value })}><option value="">Não informado</option><option value="concluida">Concluída</option><option value="parcial">Parcial</option><option value="falhou">Falhou</option></select>
                </label>
                <label className="field">Retrabalho
                  <select value={rating.rework ?? ""} onChange={e => rate(session.key, { rework: e.target.value })}><option value="">Não informado</option><option value="sim">Sim</option><option value="nao">Não</option></select>
                </label>
                <label className="field">
                  Nota pessoal
                  <input type="text" maxLength={300} value={rating.note ?? ""} placeholder="o que deu certo ou errado" onChange={(e) => rate(session.key, { note: e.target.value })} />
                </label>
                <p className="small muted">
                  Modelos: {s ? [...s.models].map(([m, v]) => `${m} ${pct(total ? v / total : null)}`).join(", ") : "—"}
                  {session.branch && ` · branch ${session.branch}`}
                  {session.version && ` · v${session.version}`}
                  {session.quota && ` · cota ${n(session.quota.used_percent)}% da janela de ${n(session.quota.window_minutes / 60)} h`}
                </p>
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
