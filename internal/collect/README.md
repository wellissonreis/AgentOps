# Coleta contínua (AO-06)

Execução manual, em primeiro plano; nenhum daemon ou hook é instalado.

    go build -o agentops ./cmd/agentops
    ./agentops collect --config .agentops/config.json            # Ctrl-C / SIGTERM encerra
    ./agentops collect --config .agentops/config.json --once     # um ciclo
    ./agentops collect --config .agentops/config.json --status   # saúde (JSON)

Opções: `--interval` (5s), `--max-backoff` (5m), `--db`, `--health`, `--claude-dir`, `--codex-home`.

## Funcionamento
- A cada intervalo faz apenas `stat` dos transcripts (Claude: diretórios das raízes
  permitidas; Codex: `rollout-*.jsonl`). O importador da fonte só roda se algo mudou.
- Cursor (gravado atomicamente com os eventos), linha parcial, truncamento, rotação e
  deduplicação são dos adaptadores/store. Falha: backoff dobrando por fonte.
- `--status`: estado, atraso, erros, contadores desde o início e cobertura. Sai com 1 se
  há fonte em erro ou heartbeat parado. O arquivo só é atualizado ao fim de cada ciclo.

## Limitação
Um arquivo **alterado** é relido (parseado) por inteiro pelos adaptadores para reconstruir
o estado do parser; só linhas novas são gravadas. Arquivos inalterados não são reparseados.

## Medição (2026-11-26)
WSL2, i7-12700T, config real, fontes reais somente leitura, banco temporário (removido);
286 transcripts Claude (353 MB) + 173 rollouts Codex (278 MB).

| Cenário | Tempo | CPU (user+sys) | RSS máx | Disco |
|---|---|---|---|---|
| Carga inicial (`--once`, 68,8 mil eventos) | 161 s | 175 s | 30 MB | banco 140 MB |
| Loop 60 s, 5s, banco já carregado, sessão Claude ativa | 60 s | 1,7 s (~3%) | 23 MB | health ~1,4 KB |

`BenchmarkIdleScan` (só o `stat`, 1000 arquivos): 4,6 ms e 0,7 MB alocados por ciclo.
Bytes lidos/escritos em disco não foram medidos (`time` reportou 0 por cache de página).
