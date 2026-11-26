# Operação diária (M3)

Tudo é local e manual. O AgentOps não instala cron, hooks ou daemon, não altera nada em `$HOME` além do banco que você configurar e **não envia dados**. Comandos na raiz do repositório.

## Build
```sh
export PATH=$HOME/.local/go/bin:$HOME/.local/bin:$PATH
(cd web && npm install && npm run build)
go build -o agentops ./cmd/agentops
```

## Rotina do dia
```sh
C=.agentops/config.json
./agentops import --config $C                                                    # 1. importa o que é novo
./agentops export --config $C --period yesterday --out .agentops/exports         # 2. export diário (compacto)
./agentops serve  --config $C                                                    # 3. http://127.0.0.1:8787/
```
- Use `yesterday` (ou `--from D --to D`): o dia está fechado. Repetir o export com os mesmos dados e opções gera arquivos de conteúdo idêntico; só `manifest.json` muda (horário de geração) e o ZIP ganha outro nome.
- Reproduzir um dia antigo depende de ele não ter sido purgado e de não ter havido import posterior com eventos daquele dia.

## Start e stop

| Processo | Start | Stop |
|---|---|---|
| dashboard | `./agentops serve --config $C [--alerts FILE]` | Ctrl+C (ou SIGTERM) |
| coleta contínua (opcional) | `./agentops collect --config $C` | Ctrl+C; saúde em `collect --status` |

Ambos rodam em primeiro plano (por exemplo num painel tmux) e param com o processo. `serve` só lê o banco e só escuta em loopback; não há autenticação, então qualquer usuário ou processo desta máquina lê a API.

## Backup e restauração
O banco usa WAL: **pare** `serve`, `collect` e `import` antes de copiar.
```sh
mkdir -p -m 700 ~/agentops-backup
cp -p .agentops/agentops.db* ~/agentops-backup/        # banco e, se existirem, -wal e -shm juntos
```
Restaurar: pare os processos, remova os três arquivos `agentops.db*` atuais e copie de volta os do backup. O backup contém o mesmo conteúdo sanitizado do banco: proteja-o e apague-o quando não precisar.

## Retenção e purge
Nada expira sozinho. Sem `--yes`, o comando só lê, mostra o que seria afetado e sai com código 3.
```sh
./agentops purge --config $C --retain                 # prévia da retenção configurada (todos os projetos)
./agentops purge --config $C --retain --yes
./agentops purge --config $C --session ID --yes       # id interno ou id da sessão no harness
./agentops purge --config $C --project SLUG --yes
```
- Retenção: `privacy.content_retention_days` (30) e `privacy.metadata_retention_days` (180), pela data do evento (ou de ingestão, sem data).
- Pare `serve` e `collect` antes. Se o banco estiver em uso, as linhas são apagadas mas a compactação falha (aviso e saída 1): repita o comando.
- **Não** apaga ZIPs exportados, backups nem os logs originais do Claude/Codex. Apague os ZIPs em `.agentops/exports` à mão.
- Cursores são mantidos, então o import não traz o purgado de volta; um arquivo de origem reescrito ou substituído é relido e pode reintroduzir dados.
- Para ensaiar, use uma cópia: `purge --db /caminho/da/copia.db ...`.

## Alertas
Calculados quando a tela "alertas" (`GET /api/alerts`) é aberta, sobre o recorte dos filtros. Não são gravados, notificados nem incluídos no export. Limites num arquivo JSON opcional, lido na partida (`serve --alerts FILE`); campos ausentes ou 0 usam o padrão:

```json
{
  "consumption_factor": 3,
  "consumption_min_tokens": 200000,
  "consumption_baseline_sessions": 5,
  "tool_repeats": 5,
  "reads": 4,
  "wait_minutes": 30,
  "blocks": 1,
  "accounts": ["claude/claude2", "codex/codex"],
  "disabled": []
}
```

| Regra | Dispara quando | Denominador | Precisa de |
|---|---|---|---|
| `atypical_consumption` | entrada+saída da sessão > fator × mediana das outras sessões do mesmo provider e modelos, e > mínimo | outras sessões da coorte | uso de entrada e saída |
| `tool_repetition` | N chamadas com entrada idêntica na sessão | chamadas comparáveis da sessão | `content_policy=content` |
| `repeated_reads` | N leituras do mesmo caminho/faixa, sem mudança de conteúdo nem compactação no meio | leituras com caminho | caminho da leitura |
| `waiting` | espera completa da ficha > limite | fichas com espera medida | `worker.dispatched`/`blocked` e `started` |
| `blocked` | N `worker.blocked`/`failed` | tentativas da ficha | eventos de worker |
| `account` | eventos armazenados de conta fora da lista (padrão: allowlist do projeto) | eventos do projeto no período | — |

Estados: `alerta`, `sem alerta`, `dados insuficientes` (a regra não pôde avaliar nada; **não** é sinal de que está tudo bem) e `desativada`. "Avaliados / sem dados" mostra a cobertura mesmo quando há resultado. São mostrados até 50 alertas por regra, com o total.

- `account` ignora os filtros de provider/conta/modelo/agente e só enxerga o que foi gravado: o import não lê outras contas, então uso indevido nunca importado não aparece.
- `waiting` e `blocked` consideram todo o histórico das fichas presentes no recorte.
- A base de consumo é o próprio recorte: período curto costuma dar "dados insuficientes". Os padrões não foram calibrados com dados rotulados reais; ajuste-os se houver ruído.

## Comparações e experimentos
A tela "comparações" (`GET /api/compare?by=strategy|model|complexity&min_n=5`) mostra coortes **sempre separadas por complexidade**, com n, cobertura, tokens por aceite, tempo e retrabalho, e o período anterior de mesma duração. Leia os avisos antes dos números:

- só compare linhas da mesma complexidade, com pelo menos `min_n` aceitas em cada; `unknown` não é comparável;
- fichas com mudança de escopo declarada saem da comparação (e são contadas);
- proporções vêm com intervalo de 95% (Wilson); tempos e tokens, com mediana ou média, faixa e n. Intervalos largos ou sobrepostos significam que não há conclusão;
- "indisponível" é falta de dado, não zero; tokens só contam quando atribuídos à ficha;
- correlação não é causa.

Roteiro de um experimento:
1. Antes de começar, escreva a hipótese, a métrica, o `min_n` e o critério de decisão.
2. Classifique a ficha **antes** de executá-la e declare a estratégia (`agentops event emit --kind task.created ... --complexity simple --strategy tdd`; ver `event -h`).
3. Instrumente `worker.started`/`completed` com `--source-session`, validações e aceite ([usage.md](usage.md)). Sem isso não há cycle time nem tokens por ficha.
4. Alterne as estratégias entre fichas de mesma complexidade; mudou o escopo, declare `cause=scope`.
5. Leia a comparação com os avisos e guarde o export do período como evidência.

Compartilhar um diagnóstico é uma decisão manual: gere o ZIP, abra, revise e só então envie, se quiser.

## Recursos medidos (2026-11-26)
WSL2, config real, fontes reais somente leitura, banco temporário (removido), 69 mil eventos.

| Passo | Tempo | RSS máx | Disco |
|---|---|---|---|
| import inicial | 70 s | 30 MB | banco 147 MB |
| import sem novidades | < 0,1 s | 20 MB | — |
| export diário compacto (6,8 mil eventos) | 5,4 s | 284 MB | ZIP 0,6 MB |
| serve, 1ª visão geral de "tudo" | 4,8 s | pico 639 MB (VmHWM), 569 MB residente | — |
| alertas de "tudo" / de hoje | 5,5 s / 0,13 s | (no mesmo pico) | — |
| purge de uma sessão (com VACUUM) | 0,7 s | 292 MB | banco 144 MB |

Os alertas não ficam em cache: cada abertura de "tudo" repete a leitura. Prefira períodos curtos.

## Atalhos com run.sh
```sh
./run.sh                 # build se preciso, import e dashboard em http://127.0.0.1:8787/ (primeiro plano)
./run.sh build           # recompila web/ e o binário ./agentops
./run.sh import | collect | doctor
./run.sh export [periodo] # padrão yesterday; grava em .agentops/exports
```
Se a porta 8787 já responder, `./run.sh` só avisa e sai com código 0. Use `./run.sh help` para a lista de comandos.
