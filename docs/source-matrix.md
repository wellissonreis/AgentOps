# Matriz de fontes (AO-00, medido em 2026-11-26)

Disp.: **S** observado, **P** parcial ou derivado, **N** não encontrado. "CL" = transcript claude2; "CX" = rollout Codex. Contagens são do recorte TaskbarWarAZ e crescem enquanto há sessões ativas.

## claude2 — `~/.claude-conta2/projects/-home-wellissonreis-repos-taskBarWarAZ/{<session>.jsonl, <session>/subagents/agent-*.jsonl}`

| Campo | Disp. | Origem / semântica | Evidência | Limitação |
|---|---|---|---|---|
| Sessão | S | `sessionId`; igual ao nome do arquivo principal | 0 divergências | Subagente fica em arquivo próprio |
| ID de evento | P | `uuid`, `parentUuid` | 0 duplicados em ~52 mil | Vários tipos auxiliares não têm `uuid` nem `timestamp`; usar arquivo+offset |
| Timestamp | P | `timestamp` UTC ISO-8601 | 2026-11-10 a 11-26 | ~metade das linhas é auxiliar sem `cwd` |
| Input do usuário | S | `type=user`, `message.content` string ou bloco `text`/`image`; `promptId` | presente | `user` também carrega `tool_result`, `isMeta`, `isCompactSummary`: filtrar. Fila em `queue-operation`/`attachment.queued_command` |
| Output do agente | S | `assistant.message.content[].type=text` | presente | Uma linha por bloco |
| Raciocínio | N | blocos `thinking` existem | — | Não coletar |
| Modelo / esforço | S | `message.model`, `requestedModel`, `effort`, `perTurnEffort` | sonnet, opus, haiku; low/medium | `<synthetic>` = erro local, excluir do uso |
| Tokens | S | `message.usage`: `input_tokens` (sem cache) + `cache_creation_input_tokens` + `cache_read_input_tokens`, aditivos; `output_tokens`, `output_tokens_details.thinking_tokens` (subconjunto) | 19.352 linhas → 10.605 `message.id` | **Deduplicar por `message.id`**: somar linhas inflou output de 9,26M para 20,60M. Delta por resposta |
| Total da sessão | P | `cost-state.modelUsage` (cumulativo; usar o último), `totalCostUSD` | 269 sessões | Inclui chamadas ausentes do transcript. Não somar ao `usage` |
| Ferramentas | S | `tool_use{id,name,input}` ↔ `tool_result{tool_use_id,is_error,content}`; `toolUseResult` | 10.535 / 10.531, 0 órfãos | 4 sem resultado; duração só derivada. Saídas grandes em `tool-results/` (`<persisted-output>`) |
| Leituras de arquivo | P | `Read.input`; leituras via Bash | Bash 9.450 vs Read 384 | Caminho via shell não é confiável; sem hash de versão |
| Compactação | S | `system/compact_boundary.compactMetadata{trigger,preTokens,postTokens,cumulativeDroppedTokens}`; `isCompactSummary` | 2 casos | Amostra pequena |
| Limites/erros | P | `isApiErrorMessage`, `error`, `apiErrorStatus`, `quotaLimits{status,resetsAt,rateLimitType}` | 50 erros 429 | Só quando há erro; sem % de uso |
| Duração de turno | S | `system/turn_duration.durationMs` | 1.023 | Não é tempo ativo |
| Briefings/instruções | P | `attachment/{instructions,prompt_snapshot,environment}`; prompts de worker são mensagens `user` | presentes | Não é o contexto exato enviado |
| Hooks | S | `attachment/hook_success{hookEvent,durationMs,exitCode}` | hooks do ai-memory já ativos | Duplica conteúdo; não ingerir stdout |
| AI-Memory | P | `tool_use.name=mcp__ai-memory__*` | 13 chamadas | Injeção por hook não equivale a chamada |
| Subagente | P | `isSidechain`, `agentId`, subpasta `subagents/` | 10 respostas | Nome do papel não garantido |
| Conta | S | diretório `.claude-conta2`; `session-owner.accountUuid` | 1 valor distinto | Persistir só rótulo `claude2`, nunca o UUID |
| Projeto | S | diretório + `cwd` sob a raiz | nenhum `cwd` fora da raiz | Não confiar só no nome codificado do diretório |
| Corrupção | S | linhas só com bytes NUL | 2 | Pular, contar, avançar cursor só após `\n` |

## Codex — `~/.codex/sessions/AAAA/MM/DD/rollout-<ts>-<id>.jsonl`

| Campo | Disp. | Origem / semântica | Evidência | Limitação |
|---|---|---|---|---|
| Sessão | S | `session_meta.id` (= `session_id`, = sufixo do arquivo) | 116 arquivos do jogo, 0 divergências | 4 arquivos vazios no total (projeto indeterminável) |
| ID de evento | S | `ordinal` por arquivo; `payload.id`, `call_id`, `turn_id`, `response_id` | 0 `ordinal` duplicados | Chave = sessão+ordinal |
| Timestamp | S | `timestamp` UTC | presente | Pasta por data não é filtro confiável |
| Input do usuário | S | `event_msg/item_completed` com `item.type=UserMessage` | 171 | `response_item/message role=user` (292) mistura injeções do harness: não usar |
| Output do agente | S | `item.type=AgentMessage`, `phase` commentary/final_answer | 1.424 | Também em `response_item/message`: ingerir só uma fonte |
| Raciocínio | N | `reasoning.encrypted_content` | — | Não coletar |
| Modelo / esforço | S | `turn_context.model`, `.effort` | gpt-6.1-terra/sol, gpt-6-luna | Muda por turno |
| Tokens | S | `token_usage_record.usage` = delta por `response_id`; `input_tokens` **inclui** `cached_input_tokens`; `output_tokens` inclui `reasoning_output_tokens`; `total=in+out` | 7.556, 0 violações; soma = `thread_token_usage` final em 115/115 | `cache_write` sempre 0. Fonte canônica |
| Tokens (alternativa) | S | `token_count.info.{last,total}_token_usage` | 17 repetições; sem repetições, soma = total | Não somar com a canônica. Fallback para versão sem `token_usage_record`: delta do cumulativo |
| Ferramentas | S | `custom_tool_call(exec)`/`_output`, `function_call`/`_output`; detalhe em `item.type` CommandExecution (`exit_code`, `duration`, `status`), FileChange, Extension | 7.261 pares; 453 comandos `failed` | `exec` e CommandExecution são níveis diferentes: não contar em dobro |
| Leituras de arquivo | P | `item.parsed_cmd[].type=read`, `path` | 1.348 | Heurística do CLI; sem hash |
| Compactação | N | nenhum registro na amostra | 0 | Formato não verificado |
| Limites | S | `token_count.rate_limits.primary/secondary{used_percent,window_minutes,resets_at}`, `plan_type` | 300 e 10080 min | Percentual da assinatura, não tokens |
| Duração de turno | S | `task_complete.duration_ms`, `time_to_first_token_ms`; `turn_aborted` | 136 / 6 | — |
| Instruções | S | `session_meta.base_instructions`, mensagens `developer`, `world_state` | presentes | Não exportar por padrão |
| AI-Memory | N/P | nenhum item MCP próprio; hooks em `~/.codex/hooks.json` | 0 chamadas identificadas | Chamadas dentro de `exec` não verificadas |
| Subagente | N | `thread_source=user` em todos | 116 | Formato não verificado |
| Conta | P | `session_meta.creator_account_id`; `model_provider` | 1 valor distinto | Persistir só rótulo local; nunca ler `auth.json`; campo ausente em parte das versões |
| Projeto | S | `session_meta.cwd` (e `turn_context.cwd`), `git.branch/commit_hash` | filtro por raiz | Primeiro registro decide o escopo |
| Corrupção | S | linhas só com NUL | 4 | Mesmo tratamento |

## Outras fontes

| Fonte | Disp. | Uso | Limitação |
|---|---|---|---|
| AI-Memory 3.4.7 | P | servidor loopback 127.0.0.1:49374; dados em `~/.local/share/ai-memory` | API exige bearer; contrato de leitura é pendência do AO-09. Não ler `auth-*` |
| tmux 3.6 | P | `list-windows`/`list-panes` | Só estado atual; sem histórico sem instrumentação |
| Git | S | repo do jogo e worktrees | Sem vínculo nativo com sessão além de branch/commit/tempo |
| ccusage | P | não instalado; `codex-usage.json` na raiz do jogo (não versionado) tem o formato dele | Referência pontual, não dependência. `claude-usage.json` está vazio |
