import { useState } from "react";
import type { Filters, Preview } from "./api";
import { activeFilters, problem } from "./api";
import { Card, num } from "./ui";

function post(path: string, body: unknown): Promise<Response> {
  return fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-AgentOps": "1" },
    body: JSON.stringify(body),
  }).then(async (res) => {
    if (!res.ok) throw await problem(res);
    return res;
  });
}

function save(blob: Blob, name: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 60_000);
}

const counts = (m: Record<string, number>) => Object.entries(m).map(([k, v]) => `${k}: ${v}`).join(", ") || "nenhuma";

export function Export({ filters, forensicAllowed }: { filters: Filters; forensicAllowed: boolean }) {
  const [forensic, setForensic] = useState(false);
  const [reviewed, setReviewed] = useState(false);
  const [preview, setPreview] = useState<{ key: string; data: Preview }>();
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);

  const { model, agent, ...supported } = activeFilters(filters);
  const body = { ...supported, forensic: forensic && forensicAllowed };
  const key = JSON.stringify(body);
  // A preview is only valid for the selection it was made from.
  const shown = preview?.key === key ? preview.data : undefined;

  if (model || agent) {
    return (
      <Card title="Exportar">
        <p className="notice">O export não filtra por modelo ou agente. Limpe esses filtros para o pacote não sair maior que a tela.</p>
      </Card>
    );
  }

  const run = (action: () => Promise<void>) => {
    setBusy(true);
    setMessage("");
    action()
      .catch((e: Error) => {
        setMessage(e.message);
        setPreview(undefined);
      })
      .finally(() => setBusy(false));
  };

  return (
    <Card title="Exportar">
      <p className="muted">O ZIP é baixado por este navegador. Nada é enviado a outro serviço.</p>
      <label>
        modo
        <select
          value={body.forensic ? "forensic" : "compact"}
          onChange={(e) => {
            setForensic(e.target.value === "forensic");
            setReviewed(false);
          }}
        >
          <option value="compact">compacto: metadados e agregações</option>
          <option value="forensic" disabled={!forensicAllowed}>forense: com conteúdo sanitizado</option>
        </select>
      </label>
      <p>
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            run(async () => {
              const res = await post("/api/export/preview", body);
              setReviewed(false);
              setPreview({ key, data: (await res.json()) as Preview });
            })
          }
        >
          gerar prévia
        </button>
      </p>
      {shown && (
        <>
          <dl>
            <dt>arquivo</dt><dd>{shown.packages.join(", ")}</dd>
            <dt>eventos</dt><dd>{num(shown.events)}</dd>
            <dt>sessões</dt><dd>{num(shown.sessions)}</dd>
            <dt>intervalo</dt><dd>{shown.first_ts || "-"} a {shown.last_ts || "-"} (UTC)</dd>
            <dt>fichas instrumentadas</dt><dd>{num(shown.tasks)}</dd>
            {shown.forensic && (
              <>
                <dt>conteúdos</dt><dd>{num(shown.contents)} ({num(shown.content_bytes)} bytes sem compressão)</dd>
                <dt>redações</dt><dd>{counts(shown.redactions)}</dd>
                <dt>retidos</dt><dd>{counts(shown.withheld)}</dd>
                <dt>arquivos de instrução</dt><dd>{num(shown.instruction_snapshots)}</dd>
              </>
            )}
          </dl>
          {shown.forensic && (
            <>
              <p className="notice">
                Inclui prompts, respostas e saídas de ferramentas. A sanitização é de melhor esforço e não garante anonimização.
              </p>
              <label className="check">
                <input type="checkbox" checked={reviewed} onChange={(e) => setReviewed(e.target.checked)} />
                li a prévia e quero incluir o conteúdo
              </label>
            </>
          )}
          <p>
            <button
              type="button"
              disabled={busy || (shown.forensic && !reviewed)}
              onClick={() =>
                run(async () => {
                  const res = await post("/api/export", { ...body, confirm: shown.token });
                  save(await res.blob(), shown.packages[0]);
                  setMessage("pacote baixado; revise-o antes de compartilhar");
                })
              }
            >
              baixar ZIP
            </button>
          </p>
        </>
      )}
      {busy && <p className="muted" role="status">processando…</p>}
      {message && <p role="status">{message}</p>}
    </Card>
  );
}
