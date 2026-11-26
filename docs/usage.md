# Uso: importar e exportar (M1)

Tudo é local. O AgentOps só lê as fontes e não envia nada.

```sh
export PATH=$HOME/.local/go/bin:$PATH
go build -o agentops ./cmd/agentops
```

## Configuração
Sem `--config`, vale `$AGENTOPS_CONFIG` ou `~/.config/agentops/config.json`. Neste repositório: `.agentops/config.json`.

```json
{
  "database": "/caminho/absoluto/agentops.db",
  "projects": [{
    "slug": "TaskbarWarAZ",
    "roots": ["~/repos/taskBarWarAZ"],
    "sources": [{"provider": "claude", "account": "claude2"}, {"provider": "codex", "account": "codex"}],
    "content_policy": "metadata"
  }]
}
```

- `roots`: incluir também cada worktree (`git worktree list`).
- `content_policy`: `metadata` (padrão) não grava texto. `content` grava texto sanitizado e é exigido pelo export forense. O opt-in não preenche eventos já importados.
- `privacy`: `max_content_bytes`, `max_stored_content_bytes`, `content_retention_days`, `metadata_retention_days`, `patterns` (redações extras, RE2). A retenção não roda sozinha: use `purge --retain` (abaixo).

## Importar
```sh
./agentops import --config .agentops/config.json
```
Lê `~/.claude-conta2` (conta `claude2`) e `$CODEX_HOME` ou `~/.codex`, conforme `sources`. Repetir importa só o que é novo. `--claude-dir` e `--codex-home` trocam os diretórios. Outras contas Claude não são suportadas. `import ARQUIVO.jsonl` continua aceitando eventos normalizados.

## Exportar (compacto, sem conteúdo)
```sh
./agentops export --config .agentops/config.json --out .agentops/exports              # hoje
./agentops export --config .agentops/config.json --out .agentops/exports --period 7d
```

| Opção | Efeito |
|---|---|
| `--period today\|yesterday\|7d\|30d\|all` | dias civis; 7d/30d incluem hoje |
| `--from AAAA-MM-DD --to AAAA-MM-DD` | intervalo, `--to` inclusivo |
| `--timezone` | padrão `America/Sao_Paulo`; horários no pacote são UTC |
| `--project`, `--provider`, `--account`, `--session` | filtros |
| `--split day\|session` | um ZIP por dia ou sessão |
| `--max-events`, `--max-bytes` | limite por arquivo JSONL (500000; 256 MiB sem compressão) |
| `--max-content-bytes` | limite por conteúdo (64 KiB) |

O que passar do limite é cortado no fim da cronologia e contado em `manifest.json` (`omitted_records`) e `limitations.md`. As agregações cobrem sempre o recorte inteiro. Um ZIP existente não é sobrescrito.

## Exportar forense (com conteúdo)
Duas etapas. A primeira só mostra a prévia (código de saída 3) e um token:
```sh
./agentops export --config .agentops/config.json --out .agentops/exports --period today --forensic
./agentops export --config .agentops/config.json --out .agentops/exports --period today --forensic --confirm TOKEN
```
O token vale para aquele recorte; se os dados mudarem, é preciso conferir a nova prévia. `interactions.jsonl` traz prompts, respostas e ferramentas sanitizados, ligados a `events.jsonl` por `event_id`.

**Antes de compartilhar, abra o ZIP e revise.** A sanitização é de melhor esforço: não remove dados pessoais nem garante anonimização (ver `internal/privacy/doc.go`).

## Leitura do pacote
Comece por `summary.md` e `limitations.md`. `daily-metrics.json`, `sessions.json` e `agents.json` têm as agregações; `data-quality.json`, as lacunas. `null` significa indisponível, não zero. `cache_read` já está dentro de `input_total`, e `reasoning_output` dentro de `output_total`. Os pacotes ficam com permissão 0600; apague-os quando não precisar mais (o purge do banco não os remove).

## Fichas, validações e Git (instrumentação explícita)

Nada é inferido: o que não for emitido aparece como indisponível.

```sh
./agentops event emit --config .agentops/config.json --kind task.created --task T1 --cwd DIR --provider claude --account claude2
./agentops event emit ... --kind worker.started   --task T1 --attempt 1 --agent w1
./agentops event emit ... --kind worker.completed --task T1 --attempt 1 --agent w1 --source-session ID_DA_SESSÃO
./agentops validation run --config .agentops/config.json --task T1 --attempt 1 --cwd DIR --provider P --account A -- go test ./...
./agentops validation git --config .agentops/config.json --cwd DIR --provider P --account A   # trailer "Ficha: ID" associa o commit
./agentops event emit ... --kind task.reopened --task T1 --attempt 1 --cause scope|error|unknown
./agentops event emit ... --kind task.accepted --task T1 --attempt 1
```

- Sem `--source-session` em `worker.*`, os tokens da sessão ficam **não atribuídos**. A sessão é o id do harness (`session_id` na saída JSON do claude; id do rollout no Codex).
- Só vale o que ocorreu dentro do intervalo da tentativa. Sessão com duas fichas sobrepostas é ambígua.
- Reaceite ou nova reabertura na mesma tentativa precisa de `--key` distinto (a repetição é descartada como duplicata).
- `dispatched` não conta como início: sem `worker.started`, o cycle time fica indisponível.

### No export

`tasks.json` (todos os modos): linha do tempo por ficha/tentativa, lead/cycle, fases, espera, retrabalho com causa declarada, aceite na primeira tentativa, paralelismo, P50/P95 (nearest rank), tokens por entrega aceita, não atribuídos, dias, repetição potencial e definições. `events.jsonl` traz `attributed_task` (derivado).

Só no forense: `context-analysis.json`, `memory-events.jsonl` e `instructions/` (estado **atual** de `AGENTS.md`/`CLAUDE.md` no topo das raízes, sanitizado).

| Opção | Efeito |
|---|---|
| `--ai-memory-db ~/.local/share/ai-memory/db/memory.sqlite` | corrobora chamadas de memória (somente leitura; pode atualizar o `-shm`) |
| `--claude-dir ~/.claude-conta2` | mede injeções de AI-Memory nos transcripts das raízes (só tamanho e hash) |

Comparar dias: `daily-metrics.json` (tokens, eventos, ferramentas) e `tasks.json` → `days` (aceites, reaberturas, validações, intervenções, tokens atribuídos e não atribuídos).

## Dashboard (serve)
```sh
(cd web && npm install && npm run build)
./agentops serve --config .agentops/config.json                 # http://127.0.0.1:8787/ — Ctrl+C encerra
./agentops serve --config .agentops/config.json --alerts FILE   # limites de alerta
```
Somente leitura e somente loopback (`--addr` não aceita outro endereço), sem autenticação. `--web` troca o diretório do frontend. Telas de comparações e alertas: [operations.md](operations.md).

## Retenção e exclusão (purge)
```sh
./agentops purge --config .agentops/config.json --retain          # prévia; nada muda (código 3)
./agentops purge --config .agentops/config.json --retain --yes    # aplica a retenção configurada
./agentops purge --config .agentops/config.json --session ID --yes
./agentops purge --config .agentops/config.json --project SLUG --yes
```
Irreversível. Não remove ZIPs, backups nem logs originais. Rotina, backup e cuidados: [operations.md](operations.md).
