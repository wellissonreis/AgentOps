# Instrumentação de fichas no tmux (opt-in)

Nada roda sozinho: não há hooks nem alteração de skills ou `$HOME`. Contrato: `internal/instrument/CONTRACT.md`.

```sh
go build -o .agentops/bin/agentops ./cmd/agentops
export AGENTOPS_BIN=$PWD/.agentops/bin/agentops AGENTOPS_CONFIG=$PWD/.agentops/config.json
export AGENTOPS_TMUX_SESSIONS=minha-sessao        # sem isto, tudo é rejeitado
```

O cwd precisa estar nas raízes do projeto autorizado. Estado em `.agentops/run/` (`AGENTOPS_STATE_DIR`); banco do config (`AGENTOPS_DB` sobrepõe).

## Exemplo de integração (orquestrador)

```sh
id="--cwd /caminho/do/projeto --provider claude --account claude2"
$AGENTOPS_BIN event emit --kind task.created --task T-1 $id
$AGENTOPS_BIN event emit --kind task.classified --task T-1 --complexity simple $id

scripts/agentops-launch.sh --task T-1 --attempt 1 --agent impl-1 --runner claude --model sonnet \
  --tmux-session minha-sessao --cwd /caminho/do/projeto -- "briefing curto"
scripts/agentops-wait.sh --task T-1 --attempt 1 --timeout 3600   # 0 ok, 10 blocked, 11 failed, 12 timeout, 13 painel fechado

$AGENTOPS_BIN event emit --kind validation.completed --task T-1 --attempt 1 --status passed $id
$AGENTOPS_BIN event emit --kind human.intervention --task T-1 --key 1 --reason redirect $id
$AGENTOPS_BIN event emit --kind task.accepted --task T-1 $id
$AGENTOPS_BIN event timeline --task T-1 --project TaskbarWarAZ
```

No briefing do worker (o painel já recebe `AGENTOPS_TASK`, `AGENTOPS_ATTEMPT` e o caminho do estado):

```sh
/caminho/AgentOps/scripts/agentops-start.sh     # primeira ação: worker.started
/caminho/AgentOps/scripts/agentops-finish.sh --status completed --report REPORT.md   # ou blocked / failed
```

`finish` também sinaliza `tmux wait-for -S agentops-<task>-<attempt>`. `worker.started` não é inferido do painel: só existe se o worker rodar `start`. Dentro do painel do worker, `start` e `finish` passam `--source-session` a partir de `CLAUDE_CODE_SESSION_ID` (Claude) ou `CODEX_THREAD_ID` (Codex); `--source-session ID` tem precedência. Sem id, o campo é omitido e os tokens ficam não atribuídos. `claude` é sempre executado como `claude2`.

## Painel de progresso

`scripts/progresso.sh` (somente leitura) mostra fichas, workers, execuções, limites, apps e sistema a cada 5 s; Ctrl-C sai, `--once` imprime uma vez.
