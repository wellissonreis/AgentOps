# Status de execução

Atualize uma linha por ficha. Estados: TODO / DOING / BLOCKED / DONE / FAILED. Evidência = referência ao teste, relatório local ou resultado verificável. Tempo observado em minutos ou `—`; não estimar como medido. Tokens em `—` quando não disponíveis. Tentativas / retrabalho = número de tentativas / número de retrabalhos.

| ID | Estado | Técnica | Agente / modelo | Evidência / pendência | Minutos | Tokens | Tentativas / retrabalho |
|---|---|---|---|---|---|---|---|
| AO-00 | DONE | SDD/Spike | claude2 Sonnet (tmux worker) | docs/discovery.md, docs/source-matrix.md, testdata/; .agentops/reports/AO-00.md; bloqueio AO-01: Go ausente | 4.5 | — | 1 / 0 |
| AO-01 | DONE | TDD | claude2 Sonnet (tmux worker) | go vet + go test ./... verdes; .agentops/reports/AO-01.md | 7 | — | 1 / 0 |
| AO-02 | DONE | TDD | claude2 Sonnet (tmux worker) | go test -count=1 ./... verde; .agentops/reports/AO-02.md; purge CLI pendente | 3.5 | — | 1 / 0 |
| AO-03 | DONE | TDD | claude2 Sonnet (tmux worker) | go test ./... verde; real: 36.598 eventos, reimport 0; .agentops/reports/AO-03.md; ligação CLI pendente | 6.7 | — | 2 / 0 (1º envio tmux falhou) |
| AO-04 | DONE | TDD | claude2 Sonnet (tmux worker) | go test ./... verde; real: 116 sessões, tokens = leitura independente, reimport 0; .agentops/reports/AO-04.md; ligação CLI pendente | 6.7 | — | 1 / 0 |
| AO-05 | DONE | TDD | claude2 Sonnet medium (tmux worker) | go test ./... verde; ZIPs reais em .agentops/exports (manifest/CRC ok, 0 segredos); reimport 0 duplicatas; .agentops/reports/AO-05.md | 12.7 | out 53k, cache read 1,1M, write 136k (US$1,19) | 1 / 0 |
| AO-06 | DONE | TDD | claude2 Sonnet medium (tmux worker) + AO-06b | coletor + leitura incremental (append 320–410 ms → 36–42 ms); reimport 0 duplicatas, tokens iguais; pendência: cursor_state fora de migrations; .agentops/reports/AO-06{,b}.md | 6.4 + ~12 | out 23k + 14k (US$0,61 + 1,62) | 3 / 1 (critério falhou; AO-06b retomada após limite) |
| AO-07 | DONE | Contract Driven | claude2 Sonnet medium (tmux worker) | contrato instrument/1 + teste de contrato (vermelho→verde); go test verde; scripts testados em tmux privado; ficha real não instrumentada (sem autorização); .agentops/reports/AO-07.md | 5.1 | out 34k, cache read 534k (US$0,74) | 1 / 0 |
| AO-08 | DONE | Implementação direta | claude2 Sonnet low (tmux worker) | go test ./internal/instrument/... verde; smoke em repo temporário; ligação CLI pendente; .agentops/reports/AO-08.md | ~8 (+ pausa por limite) | out 22k (US$1,16) | 2 / 0 (retomada após limite de uso) |
| AO-09 | DONE | Spike | claude2 Sonnet medium (tmux worker) | docs/memory.md (evidência+decisão); go test pacotes verdes; só leitura; ligação CLI/export pendente; .agentops/reports/AO-09.md | 3.1 | out 28k (US$0,72) | 1 / 0 |
| AO-10 | DONE | Evaluation Driven | claude2 Sonnet high (tmux worker) | fixture rotulada: precisão 1,00/recall 1,00 (limiares 0,99/0,95); suíte completa verde; ZIP forense v2 real; real: 0/100 sessões atribuídas (sem ficha instrumentada); .agentops/reports/AO-10.md + FIX-M2 (migração 0002 cursor_state, scripts start/--source-session; .agentops/reports/FIX-M2.md, US$0,32) | 7.8 | out 63k (US$1,58) | 1 / 0 |
| AO-11 | DONE | Prototype Driven | claude2 Sonnet high (tmux worker) | suíte go verde; npm test 6/6 + build; serve 127.0.0.1:8787, Origin externo 403 (verificado pelo TL); telas de ficha só com fixture; .agentops/reports/AO-11.md | 14.4 | out 82k (US$2,09) | 1 / 0 |
| AO-12 | DONE | Evaluation Driven | claude2 Sonnet medium (tmux worker) | 14+5 casos rotulados ok; suíte go + npm + build verdes (TL); purge + docs/operations.md; smoke E2E medido; alertas não calibrados em real; .agentops/reports/AO-12.md | 7.3 | out 52k (US$1,34) | 1 / 0 |
