# Fixtures

100% sintéticas (nenhum texto, ID, caminho ou número copiado dos logs reais). Apenas a forma dos registros imita o observado em claude2 2.1.332 e codex-cli 0.172.0. Os valores esperados estão em `expected-usage.json`.

- `claude/session.jsonl`: `message.id` repetido em duas linhas, ferramenta, compactação, erro 429, `cost-state` (maior que o transcript, de propósito) e cauda com bytes NUL.
- `codex/rollout-synthetic.jsonl`: `token_usage_record`, `token_count` repetido, ferramenta e linha com bytes NUL.

Não cobertos por falta de amostra real: compactação do Codex, subagente Codex, reset de contador cumulativo.
