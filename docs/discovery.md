# AO-00 — Discovery (2026-11-26)

## Versões
| Ferramenta | Observado |
|---|---|
| claude2 | 2.1.332; wrapper `~/.local/bin/claude2` define `CLAUDE_CONFIG_DIR=$HOME/.claude-conta2` e executa o binário `claude`. Logs do jogo: 2.1.322–2.1.332 |
| Codex CLI | 0.172.0 no PATH (há 0.166.0 em npm global). Logs do jogo: 0.167.0–0.172.0 |
| ccusage | não instalado (nada foi instalado) |
| tmux | 3.6 |
| AI-Memory | 3.4.7 (cliente e servidor) |
| Node / npm | 24.22.1; npx, pnpm, bunx presentes |
| Go | **ausente** |
| sqlite3 CLI | ausente (dispensável com driver Go) |
| git, jq | presentes |

## Escopo confirmado
- Raiz: `~/repos/taskBarWarAZ` (remote `wellissonreis/taskBarWarAZ`).
- Worktrees: `git worktree list` mostra `~/repos/taskBarWarAZ-wt/WINFLAKY` e `/tmp/taskbarwaraz-bal2c-base`. Resolver por `git worktree list` + allowlist, não por prefixo solto. Nenhuma sessão com `cwd` em worktree foi encontrada; worktrees removidas deixam logs que só o `cwd` histórico identifica.
- `~/repos/sideWarAZ` é outro diretório e fica **fora** do escopo.
- `~/.claude` (conta 1) tem 10 transcripts do jogo, não lidos (só nomes listados): fora do escopo, opt-in. Totais do AgentOps não incluirão esse consumo.

## Correlação
1. Projeto: `cwd` canônico (symlinks resolvidos) dentro das raízes autorizadas. Conta: raiz de origem configurada.
2. Dedupe: Claude `uuid` (eventos) e `message.id` (uso); Codex sessão+`ordinal` (eventos) e `response_id` (uso).
3. Cursor: caminho + inode + offset da última linha completa + fingerprint.
4. Claude ↔ Codex ↔ ficha: **não há ID nativo comum**. Só inferência por branch, `cwd` e janela de tempo (qualidade `estimated`) até a instrumentação do AO-07.
5. Formato interno: eventos normalizados do CONTRACT; guardar `source_version`; tipo desconhecido é contado, não é erro.

## Hooks (investigados, nada ativado nem alterado)
- Já existem hooks do ai-memory: `~/repos/taskBarWarAZ/.claude/settings.local.json` (PreToolUse, PostToolUse, PostToolUseFailure, PreCompact, SessionStart, SessionEnd, Stop, SubagentStart, SubagentStop, UserPromptSubmit) e `~/.codex/hooks.json` (PreToolUse, PostToolUse, PreCompact, SessionStart, SessionEnd, UserPromptSubmit, Stop).
- `~/.claude-conta2/settings.json` não tem hooks.
- M1 não precisa de hooks: a leitura de arquivos basta. Qualquer hook do AgentOps exige aprovação e deve coexistir com os do ai-memory.

## Viabilidade (arquivos reais, só leitura, apenas agregados)
| Teste | Resultado |
|---|---|
| Claude: parse | 280 arquivos, ~111 mil linhas, 2 inválidas (NUL) |
| Claude: uso deduplicado | 10.605 `message.id`, incluindo ~64 `<synthetic>` com uso zero; input 22.993; cache write 32.770.083; cache read 1.517.134.382; output 9.255.443 |
| Claude: contra `cost-state` (269 sessões com ele) | transcript/cost-state: cache read 1.351,8M/1.407,1M (-3,9%); cache write 30,38M/30,39M; output 8,76M/8,87M (-1,2%); input 20 mil/866 mil |
| Codex: parse | 116 arquivos do jogo, ~52 mil linhas |
| Codex: uso | 7.556 respostas; input 640.231.742 (cached 631.339.520); output 1.421.770 (reasoning 259.188) |
| Codex: soma de deltas × cumulativo | igual em 115/115 sessões com uso |
| Codex: contra `codex-usage.json` | total, input, cache e output idênticos nos 6 dias conferidos (11-18, 19, 23, 24, 25, 26), fuso America/Sao_Paulo. `ccusage.inputTokens = input - cached` |

Interpretação: o transcript do Claude é um **limite inferior**. A causa provável da diferença são chamadas auxiliares do CLI não registradas como `assistant` (inferência, não verificada). Em algumas sessões o transcript fica acima do `cost-state`. AO-05 deve reportar as duas fontes e a cobertura, sem somá-las. O dia 11-26 estava em andamento; a igualdade vale para o instante medido.

## Comandos de referência para reconciliação
Claude, uso deduplicado (rodar na pasta do projeto; `-R fromjson?` ignora linhas NUL):
```sh
find . -name '*.jsonl' -exec cat {} + \
 | jq -R 'fromjson? | select(.type=="assistant" and .message.model!="<synthetic>") | .message | {id,u:.usage}' \
 | jq -s 'unique_by(.id) | {n:length, input:(map(.u.input_tokens)|add), cache_write:(map(.u.cache_creation_input_tokens)|add), cache_read:(map(.u.cache_read_input_tokens)|add), output:(map(.u.output_tokens)|add)}'
```
Codex, uso (passar somente arquivos cujo `session_meta.cwd` está no escopo):
```sh
cat "${FILES[@]}" | jq -R 'fromjson? | select(.type=="token_usage_record") | .payload | {id:.response_id,u:.usage}' \
 | jq -s 'unique_by(.id) | {n:length, input:(map(.u.input_tokens)|add), cached:(map(.u.cached_input_tokens)|add), output:(map(.u.output_tokens)|add)}'
```
O comando Claude foi executado depois da medição: 10.541 respostas não sintéticas, output 9.256.610 (a medição anterior era 9.255.443; os arquivos cresceram entre as duas). O comando Codex foi conferido na fixture (2500).

Opcional, se o usuário instalar ccusage: comparar por dia e fuso. Não é dependência.

## Dependências mínimas
- Obrigatória para AO-01: toolchain **Go** (não instalada). Driver SQLite: sugerido `modernc.org/sqlite` (sem CGO); versão a validar na instalação, que exige download de módulos.
- Frontend (M3): Node 24 já disponível.
- Sem outras dependências para M1.

## Riscos
- **Retenção**: `cleanupPeriodDays` não está definido em claude2; o padrão do CLI (30 dias, conhecimento geral, não verificado aqui) apagaria transcripts antigos. Os mais antigos observados são de 11-10. Priorizar a primeira importação; não alterar a config sem aprovação.
- Formatos internos sem contrato público; mudam entre versões.
- Logs contêm código do jogo, saídas de comandos e IDs de conta: sanitizar antes de persistir (AO-02).
- O login do claude2 expira entre 2026-12-02 e 12-05, segundo aviso em `.agentops/reports/AO-00.log`; renovar é ação do usuário.

## Decisão sobre bloqueios
| Ficha | Situação |
|---|---|
| AO-01 | **Bloqueada** até haver Go (instalação precisa de aprovação do usuário) |
| AO-02 | Sem bloqueio próprio |
| AO-03 | Formato verificado. Subagente e compactação com amostra pequena |
| AO-04 | Formato verificado. Compactação, subagente e reset de cumulativo não observados |
| AO-05 | Sem bloqueio; lacuna de cobertura do Claude descrita acima |
| AO-07/10 | Sem ID nativo entre CLIs: correlação depende de instrumentação |
| AO-09 | Leitura da API do ai-memory não investigada (exige credencial) |

## Não alteração de configurações
Nenhum comando desta ficha escreveu em `$HOME` fora do repositório AgentOps. Verificado por mtime: configs de claude2, Codex, ai-memory, hooks do jogo, wrapper e tmux são anteriores ao início da ficha (10:38:32). O hash de baseline falhou (glob sem correspondência), então não há comparação por conteúdo. Exceção ao escopo da checagem: estado interno que os próprios CLIs gravam durante a execução. `ai-memory status` foi executado (leitura).
