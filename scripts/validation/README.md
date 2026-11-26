# Builds, testes e Git (opt-in)

```sh
go build -o .agentops/bin/validation ./scripts/validation
id="--config $PWD/.agentops/config.json --cwd /caminho/do/projeto --provider claude --account claude2"
.agentops/bin/validation run --task T-1 --attempt 1 --name unit --timeout 10m $id -- go test ./...
.agentops/bin/validation git $id                              # histórico: só trailers associam
.agentops/bin/validation git --task T-1 --range abc..def $id  # associação explícita
```

(No zsh, use `${=id}`.)

- O comando roda uma única vez, sem shell implícito; a saída (stdout+stderr unidos) é repassada.
- `validation.started`/`completed` compartilham `run`; status `passed`, `failed`, `timeout` ou `unknown` (interrompido/não iniciado).
- A linha de comando não é gravada, só `--name` (padrão: nome do programa).
- O resumo de falha (≤40 linhas / 4 KiB, sanitizado) só é persistido com `content_policy: content`.
- Evidência de associação de commit: trailer `AgentOps-Task: ID` ou `Ficha: ID`. Ausente ou ambíguo = não atribuído.
- Mudanças não commitadas só são atribuídas com `--task`. O primeiro registro de um commit vence.
- Git é somente leitura (`--no-optional-locks`, sem hooks/fsmonitor).
