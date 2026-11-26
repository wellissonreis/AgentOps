# AI-Memory e contexto (AO-09)

## Evidência do spike (2026-11-26, só leitura, recorte TaskbarWarAZ)

- `ai-memory 3.4.7` (`~/.local/bin`). Dados em `~/.local/share/ai-memory`: `db/memory.sqlite` (WAL, esquema 101 linhas em `refinery_schema_history`), `wiki/`, `raw/`, `logs/`, `hook-spool/`. Não lidos: `auth-*`, `config.toml`, wiki, raw, logs.
- CLI: `status`, `search`, `recent`, `read-page`, `doctor` existem. Não há comando para listar chamadas ou injeções por sessão.
- Projeto `wellissonreis-taskbarwaraz` (`projects.repo_path` = raiz do jogo): 226 sessões (claude-code e codex), cerca de 25 mil observações, 33 mil+ linhas globais em `token_calls`.
- `sessions.id` é o UUID da sessão do harness (confere com nomes de transcripts claude e rollouts Codex).
- `token_call_tools.tool_id` é o `tool_use_id`: 23 chamadas `mcp__ai-memory__*` do jogo, só claude-code. Os transcripts mostram 26; a diferença não foi investigada.
- `handoffs.accepted_by_session`: 123 aceites. `observations.kind=pre-compact`: 2. `audit_log`: operações por projeto, sem sessão.
- Injeção por hook: `attachment.type=hook_additional_context` no transcript claude, todas em `SessionStart`: 123 registros em 118 sessões, 519.334 bytes (arquivos principais; 2 linhas ilegíveis).

## Decisão

1. Não chamar a API HTTP (exige bearer) nem MCP/CLI de consulta: consultas podem registrar acesso na base.
2. Chamadas de memória: a fonte canônica são os eventos `tool.started`/`tool.completed` já ingeridos. O SQLite apenas corrobora pelo `tool_id` (nunca soma).
3. SQLite aberto com `mode=ro` e `query_only`; só ids, tipos e contagens. Nenhum título, corpo ou consulta. Não é cópia nem dump. Ler um banco WAL ativo pode atualizar marcas de leitura no `-shm`, sem alterar dados.
4. Injeções: leitura do transcript guardando só bytes, SHA-256, sessão, horário e evento do hook.
5. O esquema é interno do ai-memory, sem contrato: qualquer erro vira `unavailable` e não interrompe o coletor.

## O que foi implementado

- `internal/collect/memory`: `ReadStore(db, repo)` e `ScanInjections(transcript, raiz)`.
- `internal/metrics/context` (pacote `ctxdiag`): `Load` + `Analyze`.

| Item | Definição | Qualidade / cobertura |
|---|---|---|
| Chamada de memória | ids, ferramenta, status, ids retornados (`id`/`page_id` do JSON) | claude; Codex não identificado |
| Latência | `completed.ts - started.ts` | derivada; ausente = nulo |
| Tamanho de resposta | bytes observados do resultado | não são tokens; `response_tokens` é sempre nulo |
| Alteração | ferramenta que escreve (`change`); sucesso conforme `status` | `audit_log` cobre todo o histórico, sem sessão |
| Consulta repetida | mesma sessão, ferramenta e hash do input; resposta `same`/`different`/`unknown` | exige conteúdo íntegro |
| Releitura | mesma sessão, caminho e intervalo; `same_content`, `different_content` ou `potential`; marca se houve compactação no meio | evidência = ids dos eventos |
| Duplicação exata | mesmo SHA-256 em resultados de ferramenta ou briefings | só conteúdo sem corte nem redação |
| Compactação | `session.compacted` com `pre/post_tokens` quando informados | amostra pequena; formato Codex não verificado |

`different_content` significa que o retorno mudou, não prova que o arquivo mudou (o harness pode devolver um aviso no lugar do conteúdo). Repetição não prova desperdício.

## Limitações demonstradas

- Contexto interno e contexto efetivamente enviado ao modelo não são expostos: `internal_context=unavailable`, sem estimativa.
- Injeção em Codex e nos demais hooks: não há registro observável verificado.
- Consultas ao AI-Memory feitas por `exec` no Codex ou pela CLI não são identificadas.
- Latência e tamanho no servidor AI-Memory não são registrados por chamada na base.
- Leituras via shell em claude não são atribuídas a arquivos; Codex só traz o primeiro `read_path`, sem hash (`potential`).
- Sem a política `content`, não há input nem hash: caminhos de `Read`, repetições e duplicações ficam sem cobertura (`reads_without_path`).

## Pendências

- Ligar à CLI/export (`context-analysis.json`, `memory-events.jsonl`), incluindo descobrir transcripts (e `subagents/`) e configurar o caminho do banco como fonte autorizada. Quem chama `ScanInjections` deve passar só arquivos das fontes permitidas.
- Aplicar o filtro de período às injeções e às alterações do `audit_log` (hoje as injeções são filtradas só por sessão selecionada).
- Persistência de injeções como eventos `memory.retrieved`, se desejada, pertence à ingestão.
