# SPIKE-SAAS-01 — SaaS com processamento no navegador

Data: 2026-11-26. Técnica: Spike. Nada foi publicado e `internal/`, `cmd/`, `web/` e `specs/` não foram alterados.

## Decisão

**Viável com condições.** O núcleo compila para WASM com poucas mudanças e, no Chromium headless, produz os mesmos eventos e tokens do binário nativo. A importação inicial é lenta. O seletor de pastas real não foi testado.

Condições antes ou durante o Marco 4:

1. **Mudança de escopo aprovada pelo usuário.** `specs/INDEX.md` ("Política de escopo") proíbe autenticação remota, multiusuário e cloud. `AGENTS.md` proíbe envio externo automático. O SaaS contradiz essas regras até que sejam alteradas.
2. Validar o seletor de pastas em navegadores reais (pastas ocultas, aviso do navegador, WSL).
3. Reduzir o tempo da importação inicial e o tamanho do estado local.
4. Aceitar e comunicar o limite de confiança: o código que lê os logs brutos é servido pelo próprio SaaS.

## 1. Compilação

| Pacote (sem alteração) | js/wasm e wasip1 |
|---|---|
| `internal/privacy`, `internal/config` | compilam |
| `internal/store` | falha: `modernc.org/sqlite` → `modernc.org/libc` |
| `internal/ingest/{claude,codex}`, `internal/metrics` | falham só por importarem `store` |

Adaptações feitas na cópia descartável:

- `internal/store` trocado por um store em memória com a mesma API usada pelos parsers (`Cursor`, `Apply`, `Persistable`, tipos). `validate` e `sanitize` foram copiados literalmente.
- `syscall.O_NOFOLLOW` e `O_NONBLOCK` não existem em js: removidos em `ingest/claude`.
- Filesystem: nenhuma mudança nos parsers. Um `globalThis.fs` somente leitura em um Web Worker (`web/worker.js`) mapeia os `File` selecionados. `syscall.Stat_t` existe em js; o inode é derivado do caminho.
- A configuração foi montada em memória, sem `config.Load`.

Fora do núcleo testado: `metrics/context` depende de `collect/memory`, que usa SQLite. Precisa ser separado se for para o navegador. `metrics/alerts` não foi avaliado.

| Artefato | Bruto | gzip -9 | brotli |
|---|---|---|---|
| `spike.wasm` (js, `-s -w`) | 6,12 MB | 1,65 MB | 1,21 MB |
| wasip1 (`-s -w`) | 6,09 MB | 1,64 MB | 1,21 MB |

wasip1 só foi compilado, não executado. TinyGo não está instalado e não foi avaliado.

## 2. Protótipo e medições

Dados: cópia temporária em tmpfs (0700), 251 MB em 210 arquivos. São 106 transcripts Claude2 do TaskbarWarAZ (147 MB) e 104 rollouts Codex (105 MB; 8 fora do escopo). Apagada ao final. `~/.claude` não foi lido. Política `metadata`: nenhum texto de conteúdo é guardado.

Chromium headless 158, WSL2, 20 CPUs, 48 GB. Uma execução por cenário (sem repetição estatística). Pastas injetadas por `setInputFiles` do Playwright.

| Importação completa | Tempo | Memória |
|---|---|---|
| Navegador (1 worker) | 71,8 s (~3,5 MB/s) | RSS somado do navegador: 521 MB ocioso → pico 1,03 GB; memória WASM 247 MB |
| Mesmo WASM no Node, fs real | 86,6 s | maxRSS 527 MB |
| Mesmo código nativo, store em memória | 9,3 s | maxRSS 186 MB |
| `agentops import` real, SQLite, `metadata` | 18,6 s | maxRSS 30 MB; banco 38 MB |

O RSS somado conta páginas compartilhadas mais de uma vez; é um teto.

A carga completa no navegador foi medida antes de um ajuste no filesystem virtual (leitura antecipada fixa de 4 MB, depois adaptativa). Os números incrementais abaixo são da versão ajustada. A carga completa não foi repetida com ela.

Resultado igual nos três caminhos conferidos (navegador, nativo em memória, SQLite): 45.925 eventos, 201 sessões, input 1.398.907.164 (uncached 7.298.685; cache read 1.378.625.586; cache write 12.982.893), output 4.813.123 (reasoning 1.159.407).

Incremental no navegador (estado em IndexedDB, página recarregada a cada passo). A carga parcial reteve 3 arquivos por provedor e a metade final de outros 2:

| Passo | Tempo total no worker | Lido | Eventos novos |
|---|---|---|---|
| Parcial | 57,9 s | — | 36.116 |
| Sem mudança | 2,4 s (restaurar 0,8 s; parse 0,6 s) | 14 MB | 0 |
| Novos + acrescidos | 17,4 s | 85 MB | 9.809 |

O estado final é igual ao da carga completa (45.925 eventos e mesmos tokens). Para comparação, a reimportação sem mudança leva 0,03 s no binário real.

Gargalo: no perfil nativo, cerca de 50% das amostras de CPU estão em `regexp` (`HasSecret`/`Sanitize` sobre identificadores e metadados). O WASM no Node não foi mais rápido que no navegador, então o limite é CPU e não o filesystem virtual.

Estado local: 24,7 MB para 46 mil linhas (~540 B por evento), reescrito por inteiro a cada importação. Cresce com o histórico. Os cursores guardam caminhos de arquivo e nomes de ferramentas, que ficam no IndexedDB do usuário.

Extrapolação linear, não medida: 1 GB ≈ 5 min na primeira importação.

Não testado: seletor de pastas real, Firefox, Safari, Edge, vários workers em paralelo, históricos acima de 251 MB, `showDirectoryPicker` com handle persistido.

Pontos de UX a verificar (conhecimento prévio, **não verificado**): pastas com ponto ficam ocultas no seletor; o Chrome pede confirmação de "upload" de N arquivos mesmo sem enviar nada, o que pode assustar; no WSL os logs ficam em `\\wsl.localhost\...`. Selecionar `~/.claude` em vez de `~/.claude/projects` expõe arquivos de autenticação à página: a UI deve recusar e ler só os caminhos esperados.

Reproduzir (ajustar o caminho do Playwright e do Chromium):

```sh
cd .agentops/spike-saas && ./build.sh
mkdir -m 700 /tmp/spike-data && python3 -I prep.py "$HOME" /tmp/spike-data
LD_LIBRARY_PATH=$HOME/.local/lib/pw-deps node run.mjs <playwright-core> <chrome-headless-shell> /tmp/spike-data out/browser.json
rm -rf /tmp/spike-data
```

## 3. Payload

Agregado por dia × provedor × projeto × modelo × sessão. Medido: 417 linhas (201 sessões, 8 dias), **141 KB em JSON, 14,4 KB com gzip**.

```json
{"schema":"agentops.metrics/0-spike","parser":"claude-1,codex-1","buckets":[{
  "day":"2026-11-17","provider":"claude","project":"aa154d24b17c2d84","model":"claude-sonnet-5-5",
  "session":"aaa649c117010082","events":21,"messages":1,"tool_calls":11,"observed_bytes":57009,
  "tokens":{"samples":9,"input_total":820962,"input_uncached":18,"cache_read":709743,"cache_write":111201,
            "output_total":36343,"reasoning_output":7872},
  "tools":{"Bash":9,"Read":1,"Write":1}}]}
```

O payload nunca leva texto, caminhos, nomes de arquivo, `cwd`, branch, commit, nome de agente ou ID nativo de sessão.

Com "omitir nomes": o projeto vira hash e `mcp__*` vira `mcp` (o nome do servidor MCP pode identificar uma empresa). A omissão não reduz o tamanho (142,6 KB contra 141,2 KB).

Ajustes necessários na v1:

- HMAC com segredo aleatório por usuário (o protótipo usa um sal fixo). Hashes de nomes de projeto sem segredo podem ser adivinhados.
- Nomes de ferramenta e de modelo são texto livre nos logs: usar lista permitida e enviar o resto como `other`.
- Dia em UTC no protótipo; definir o fuso (o CONTRACT apresenta em America/Sao_Paulo).
- Incluir cobertura e qualidade (campos ausentes, resets, lacunas), exigidas pelo CONTRACT.
- Métricas por ficha dependem de eventos de instrumentação, que não estão nessas pastas. Ficam fora da v1.
- Mostrar a prévia do JSON e exigir clique explícito para enviar.

## 4. Servidor mínimo (proposta)

Um binário Go (`net/http`) que serve a página, o `.wasm` e a API, com Postgres.

- **Auth:** OAuth GitHub e Google, authorization code com `state` e PKCE. Escopos mínimos de identidade. Não guardar tokens do provedor. Sessão em cookie `HttpOnly; Secure; SameSite=Lax`, com proteção CSRF.
- **Tabelas:** `users`, `identities(provider, subject)`, `sessions`, `metric_buckets(user_id, session_hash, day, provider, project, model, …)`, `audit_log`.
- **Ingestão:** idempotente por chave do agregado (substitui, não soma). Schema estrito, campos desconhecidos rejeitados, limite de tamanho e de taxa. Risco a resolver: uma importação parcial (outra máquina ou IndexedDB limpo) não pode sobrescrever um agregado mais completo.
- **Isolamento:** `user_id` vem só da sessão. Row-Level Security com `FORCE`, papel sem posse das tabelas e `SET LOCAL` por transação. Teste automatizado de acesso cruzado.
- **Retenção e exclusão:** 180 dias de métricas por padrão (igual ao CONTRACT), configurável. Excluir conta apaga em cascata. Exportação JSON dos próprios dados. Backups expiram em prazo documentado.
- **Navegador:** CSP sem terceiros nem analytics. O worker que lê os logs deve ter `connect-src 'none'` (a página compila o `.wasm` e o entrega ao worker). Isso limita vazamento acidental, mas não protege contra um servidor comprometido que altere o código.

**LGPD** (levantamento técnico, não verificado em fonte e sem parecer jurídico): métricas ligadas a uma conta continuam sendo dados pessoais. Definir controlador, base legal, aviso de privacidade, canal do titular (acesso, correção, exportação, exclusão), registro de operações, plano de comunicação de incidente à ANPD, contrato com operadores e mecanismo de transferência internacional se hospedar fora do Brasil. Confirmar as regras vigentes antes de abrir para terceiros.

**Custo mensal — ESTIMATIVA** de conhecimento prévio, sem consulta de preços (a busca web não foi autorizada nesta sessão):

| Opção | Composição | US$/mês |
|---|---|---|
| A. VPS única | 2 vCPU / 4 GB com Go e Postgres, backup, domínio | 7–20 |
| B. Gerenciada | app PaaS + Postgres gerenciado, domínio | 20–60 |

Recomendação: B para ter backup e restauração gerenciados se houver usuários externos; A para piloto fechado. Região no Brasil tende a custar mais. Armazenamento estimado a partir do payload medido: alguns MB por usuário intensivo em 180 dias, ou seja, 5–10 GB para 1.000 usuários.

## 5. Fichas propostas para o Marco 4 (não criadas)

| ID | Entrega | Depende | Técnica | Critérios de aceite |
|---|---|---|---|---|
| AO-13 | Escopo e contrato SaaS, modelo de ameaça | aprovação do usuário | SDD | AGENTS/INDEX/CONTRACT atualizados com aprovação; envio só com ação explícita |
| AO-14 | Seletor de pastas em navegadores reais | AO-13 | Spike | Chrome, Edge, Firefox e Safari; Linux, macOS, Windows+WSL; decisão registrada sobre suporte |
| AO-15 | Núcleo portável (tipos e interface de store sem SQLite, build tags, build wasm) | AO-13 | TDD | testes nativos verdes; mesmas métricas nativo/WASM em fixtures; sem fork de parser |
| AO-16 | Payload v1 e validação | AO-13 | Contract Driven | teste de contrato dos dois lados; fixture com segredos e caminhos não aparece no payload |
| AO-17 | Desempenho e estado incremental | AO-15 | Evaluation Driven | proposta: 250 MB em ≤30 s; reimportação ≤2 s; estado ≤5 MB por 250 MB; pico ≤1 GB; resultados idênticos |
| AO-18 | Servidor: OAuth, isolamento, ingestão, retenção, exclusão | AO-16 | TDD | acesso cruzado negado; reenvio não duplica; exclusão remove tudo |
| AO-19 | UI web: seleção, opt-in por projeto (nenhum marcado), prévia, envio | AO-14,16,17 | Prototype Driven | fluxo completo com fixture; nada sai antes da confirmação |
| AO-20 | Hospedagem, LGPD e operação | AO-18,19 + aprovação | SDD | preços confirmados; backup restaurado em teste; aviso de privacidade; deploy aprovado |

Para o AO-17, testar primeiro: vários workers particionando arquivos; filtro barato antes dos `regexp` sem mudar resultados; persistir agregados e IDs compactos em vez de linhas. Nenhum desses ganhos foi medido.
