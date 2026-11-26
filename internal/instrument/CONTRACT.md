# Contrato `instrument/1` — ficha/tmux → coletor

Transporte: CLI `agentops event` → `store.Apply` (SQLite, uma transação por evento). Sem arquivo intermediário, sem LLM.

## Envelope
| Campo | Obrigatório | Regra |
|---|---|---|
| kind | sim | tipos da tabela abaixo |
| task | sim | rótulo `[A-Za-z0-9][A-Za-z0-9_.-]{0,63}` |
| attempt | em `worker.*` e `tmux.observed` | rótulo |
| agent | em `worker.*` e `tmux.observed` | rótulo explícito; nunca inferido de modelo, processo ou painel |
| cwd, provider, account | sim | autorizados pela allowlist do projeto |
| source_session, model, effort | não | rótulos |
| pane / tmux_session | não (sim em `tmux.observed`) | `%N` / rótulo |
| origin | sim | `manual`, `script`, `tmux` |
| key | em `human.intervention` | distingue ocorrências repetíveis |
| time | não | RFC 3339; padrão = instante da emissão |

Metadados opcionais: `complexity` (simple/medium/complex/unknown), `strategy`, `cause` (scope/error/unknown), `reason`, `exit_code`, `report_bytes`. Só rótulos e números: não há texto livre nem conteúdo.

## Tipos e status
| kind | status aceitos (o primeiro é o padrão) |
|---|---|
| task.created, task.classified, planning.started, planning.completed | (vazio) |
| worker.dispatched, worker.started, worker.completed | (vazio) |
| worker.blocked | blocked |
| worker.failed | failed, timeout |
| validation.started, review.started | (vazio) |
| validation.completed, review.completed | unknown, passed, failed, timeout |
| human.intervention, task.reopened, task.accepted, task.failed | (vazio) |
| tmux.observed | pane_alive, pane_dead, pane_gone, wait_timeout |

## Identidade
- `source` = `instrument` (`tmux` para `tmux.observed`), `source_version` = `instrument/1`.
- `native_id` = `projeto/task/attempt/kind[/key]`; em `tmux.observed`: `.../tmux.observed/pane/status[/key]`.
- Reemitir o mesmo `native_id` na mesma conta é duplicata: o primeiro registro vence.
- `correlation_id` = `task` ou `task/attempt`.
- `quality` = `observed` (script/tmux) ou `unknown` (manual sem `time`); `manual` com `time` = `estimated`.
- Metadados sempre levam `origin`; `pane` e `tmux_session` quando informados.

## Semântica
- `worker.blocked` é declarado pelo worker/orquestrador. `wait_timeout` é só o fim da espera: não implica falha.
- `pane_alive` significa que o painel existe, não que há trabalho ativo.
- `wait_timeout` leva `pane_state` (alive/dead/gone).
- Planejamento, validação, revisão e aceite só existem quando emitidos explicitamente.

## tmux
Negado por padrão: só sessões listadas em `--allow-session` / `AGENTOPS_TMUX_SESSIONS`. Lê apenas id do painel, flag de morte, código de saída e cwd das sessões permitidas (e ids de painel do servidor para distinguir painel fechado de painel alheio). Nunca `capture-pane`, título, comando ou histórico.
