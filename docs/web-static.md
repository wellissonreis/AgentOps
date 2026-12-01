# Página estática (AO-16, abas e comparação da AO-17)

Projeto em `web-static/`, separado de `web/`. Tudo roda no navegador: os arquivos escolhidos são lidos por um Web Worker com o núcleo Go em WASM (`cmd/agentops-wasm`). Nada foi publicado.

## Build e uso local
```sh
cd web-static
npm install
npm run build   # dist/: página + assets/agentops-<hash>.wasm (Go em ~/.local/go/bin ou $GO)
npm run serve   # http://127.0.0.1:8080
```
Não há service worker. JS, CSS e WASM têm o hash do conteúdo no nome; só `index.html` precisa ser revalidado: `npm run serve` o envia com `no-store`, e um host estático não deve guardá-lo por muito tempo. Quem usou `python3 -m http.server` com um build anterior (sem `Cache-Control`, WASM sem hash) deve recarregar sem cache uma vez (`Ctrl+Shift+R`) e reiniciar o servidor com `npm run serve`.

Não abrir `dist/index.html` por `file://`. Não há modo `dev`: o CSP bloqueia o recarregamento do Vite.

## Fluxo
Sem dados analisados só existe a aba **Fontes**: as outras abas e os filtros não são exibidos, e qualquer outro `#hash` volta para `#fontes`. Não há dados de exemplo.

1. "Adicionar pasta", uma por vez. Cada pasta vira uma fonte, com conta editável.
2. Em "Projetos a incluir", as sugestões são os diretórios de trabalho gravados nos logs. **Todos começam marcados**, inclusive projetos que o usuário talvez não queira incluir; a página só informa que entram os tokens das conversas feitas dentro dos marcados. Outros caminhos entram por "+ Adicionar projeto manualmente". Desmarcar uma subpasta não a exclui se a pasta acima continuar marcada.
3. Opcional, antes de analisar: "Lembrar neste navegador".
4. "Analisar" (desabilitado, com o motivo, enquanto faltar algo; leitura e análise têm barra de progresso). A primeira análise com dados (ou a carga de um resultado lembrado) mostra todas as abas e abre `#comparar`. Sem nenhum registro de uso, a página fica em Fontes e explica o motivo. "Cobertura e lacunas" fica em Fontes.

## Abas
| Aba | Conteúdo |
|---|---|
| `#visao` | Input total, composição do cache, KPIs, gráfico por dia, sessões que mais gastaram, projetos |
| `#comparar` | Dia × Dia (padrão), com tabela dia a dia; “Comparar períodos”: intervalo A × intervalo B |
| `#consumo` | Série diária com métrica, tabelas por dia, modelo e conta, mapa dia da semana × hora |
| `#sessoes` | Busca, ordenação e detalhe (contexto por requisição, ferramentas e erros, alertas, avaliação) |
| `#avaliacoes` | Nota automática 0–100, estrelas, etiqueta e nota pessoal, input por prompt bem × mal avaliadas |
| `#projetos` | Clique filtra todas as abas pelo projeto |
| `#fontes` | Pastas, contas, projetos, análise e cobertura |
| `#ajustes` | Preço por modelo (custo estimado), dados locais, "Apagar dados lembrados" |

Os filtros de período, projeto, modelo e conta (`provedor/conta`) valem em todas menos Fontes e Ajustes; em Comparar o período não aparece. Não são lembrados entre visitas.

## Regras de cálculo
- Parser, deduplicação, privacidade e leitura dos contadores são do núcleo Go. O núcleo devolve `detail` (`cmd/agentops-wasm/detail.go`): uma linha por amostra de uso e uma por prompt, chamada de ferramenta, erro e compactação, mais metadados por sessão (diretório, branch, versão, cota). Sem texto. A página só seleciona e soma essas linhas (`src/data.ts`, `src/compare.ts`).
- Dias e horas são os **locais** do navegador. `agg(início, fim)` inclui os dois extremos; amostras sem data entram só em "Tudo".
- Projeto de uma sessão: a raiz marcada mais profunda que contém o diretório dela (o mais curto observado); sem raiz, o próprio diretório.
- Sob o filtro de modelo, prompts, ferramentas e compactações (que não têm modelo) são os das sessões que usaram o modelo.
- Nota automática: sobre a sessão inteira, qualquer que seja o filtro. 100 menos: maior contexto >180 mil (25) ou >140 mil (12); compactações (8 cada, até 24); cache <80% com mais de 50 mil de input (15); mais de 10% de erros em 10+ chamadas (15); mais de 2,5 milhões de input por prompt (12); subagentes acima de 30% do input (5).
- Comparar, Dia × Dia: padrão ontem × hoje ou, se hoje não tiver dados, os dois últimos dias com dados. A frase mede o primeiro dia contra o segundo (% sobre o segundo); a coluna de variação dos indicadores mede o segundo contra o primeiro. "Dia a dia" lista os dias de calendário (7, 30 por padrão, 90 ou tudo) até hoje ou o último dia com dados, cada um contra o dia anterior; clicar numa linha compara o anterior com ele.
- Comparar períodos: média diária = input total ÷ dias de calendário do intervalo. Atalhos contam a partir de hoje ou, se não houver dados até hoje, do último dia com dados; semana começa na segunda; "mês" compara até o mesmo dia do mês anterior. Variação em % (p.p. na fatia do cache); "novo" quando A = 0. Vermelho piorou, azul melhorou; contagens e cache lido são neutros.
- Custo: preços informados em Ajustes (US$ por milhão). "*": há requisição sem preço ou sem o campo (input sem cache do Codex quando há cache gravado, por exemplo).
- "—" é não informado, nunca zero; "*" em tokens é soma parcial.

## Progresso e seleções grandes
A barra mostra %, "arquivo N de M", MB processados/total e, após 2 s, o tempo restante estimado pela taxa média. Na leitura (passo 1) só o início de cada log é lido: os MB são o tamanho dos arquivos já vistos. Na análise vem de `agentopsRun(request, done, progress)`, o terceiro argumento opcional (JSON com `source`, `files_done/total`, `bytes_done/total`, a cada ~200 ms e no início e fim de cada fonte); sem ele nada muda. Dentro de um arquivo o avanço segue os lotes gravados (500 eventos no Claude, 500 linhas no Codex), então pode ficar parado alguns segundos. Logs de projetos desmarcados contam como feitos no início da fonte, e os inalterados quase de imediato, o que deixa a estimativa otimista. Fica em 99% durante "Calculando métricas" e vai a 100% ao concluir.

O total de arquivos é calculado em `cmd/agentops-wasm/progress.go`, que repete a regra de seleção dos importadores (sem alterar `internal/`): se ela mudar, `TestProgress` e a cópia precisam acompanhar.

Acima de 1 GB selecionado a página avisa antes de analisar. Medido em 2026-12-01 (Chromium 158 headless, WSL2, 47 GB de RAM, carga ~14, cópia de `~/.claude/projects`: 1.522 logs, 2,25 GB, 175.300 eventos, maior arquivo 36 MB):

| | Primeira análise, com "Lembrar" | Após recarregar |
|---|---|---|
| Selecionar a pasta | 4,6 s | 4,5 s |
| Analisar | 134 s | 8,5 s |
| Pico de PSS (navegador inteiro / maior processo) | 1,26 / 1,04 GB | 0,89 / 0,71 GB |
| Maior travada da thread da página | 1,0 s | 0,9 s |
| Maior tempo com a % parada | 4,5 s | 1,5 s |

Esta medição é anterior à AO-17 (sem o `detail`, que aumenta memória e estado) e **não foi repetida**. Terminou sem erro e com totais iguais ao nativo. Não se chegou ao limite de memória; ele não é conhecido, nem o comportamento em máquinas com pouca RAM, em outros navegadores ou acima de 2,25 GB (o WASM tem teto de 4 GB). Memória amostrada a cada 0,5 s. Para repetir, com a cópia apagada ao final:
```sh
umask 077; work=$(mktemp -d /var/tmp/agentops.XXXXXX); mkdir -p "$work/data/.claude-conta2/projects"
(cd ~/.claude/projects && find . -name '*.jsonl' -type f -exec cp --parents -t "$work/data/.claude-conta2/projects" {} +)
(cd web-static && node e2e/large.mjs "$work/data"); rm -rf "$work"   # a cópia tem texto bruto
```

## Política de conteúdo
Sempre `metadata`, enviada explicitamente ao núcleo. A página não oferece a política `content`: o texto de conversas, comandos e saídas passa pela memória durante a leitura, mas não é guardado nem exibido. (Referência da AO-15 para `content`, caso um dia seja oferecida: bem mais lenta e pesada, 1,12 GB de PSS e estado de 51 MB.)

## Lembrar e reimportar
Desligado por padrão e nada dos logs é gravado sem marcar (a abertura da página cria um banco IndexedDB vazio, só para consultar). Marcado, a página grava no IndexedDB `agentops`, numa única transação, o resultado agregado e o estado do núcleo (`agentopsSaveState`; `null` mantém o já gravado). Na análise seguinte o estado volta por `agentopsLoadState` e só o que mudou é lido. A caixa continua marcada enquanto houver dados salvos; desmarcá-la não os apaga. "Apagar dados lembrados" (Ajustes) remove o banco inteiro e as chaves `agentops.*` do localStorage, e volta a só Fontes.

No localStorage, mesmo sem "Lembrar", fica o que o usuário digita: dias e intervalos comparados e o modo (`agentops.cmpDays`, `agentops.cmp`, `agentops.cmpMode`), preços (`agentops.prices`) e avaliações (`agentops.ratings`, por `provedor/conta/ID da sessão`).

Resultado ou estado lembrados por uma versão anterior da página não são usados: ela pede nova análise e lê tudo de novo (registros de logs que não existem mais se perdem).

O navegador não guarda o acesso às pastas: é preciso selecioná-las de novo a cada visita.

### O que o estado guarda
Não é criptografado pela página; quem tiver acesso ao perfil do navegador, ou código servido pela mesma origem, pode lê-lo.

- **Registros sanitizados**, um por evento: projeto, provedor, conta, origem e versão da ferramenta, tipo, datas, status, qualidade, tokens, modelo, esforço, agente, IDs de sessão, evento, correlação e pai, e metadados (nomes de ferramentas, contagens e tamanhos, branch e commit git, cotas e plano, códigos de erro; em alguns casos o caminho de um arquivo lido por comando).
- **Cursores de leitura**: caminho montado de cada log (`/agentops-src/<provedor>-<conta>/…`, que inclui o nome da pasta do projeto Claude, derivado do caminho dele, e o ID da sessão), identidade, posição, impressão do trecho lido e contexto do parser (diretório de trabalho, git, nomes e arquivos de chamadas ainda sem resposta). Esse contexto não é sanitizado; o núcleo o descarta se algum valor parecer segredo.
- **Allowlist**: raízes (caminhos completos), contas e política.
- **Diretório de trabalho de cada sessão** (descartado dos registros; omitido se parecer segredo).
- **Último relatório agregado e `detail`** do núcleo, com IDs de sessão, modelos e agentes. A página guarda ainda a sua cópia do resultado (com o `detail`, as raízes marcadas, contadores e erros por fonte).

Não guarda os arquivos de log nem o conteúdo (política `metadata`).

### Quando o estado vale
- Só com as mesmas contas e raízes. Se um log novo trouxer uma pasta fora das raízes anteriores, ou se o usuário mudar a seleção, o núcleo ignora o estado, lê tudo de novo e o substitui. Subpastas de uma raiz marcada não mudam a allowlist, e a ordem de adicionar as pastas não importa.
- Desmarcações e nomes de conta editados **não são lembrados**: as raízes voltam todas marcadas e é preciso repetir a escolha antes de analisar.
- Os registros acumulam: o que veio de um log que depois saiu da seleção (ou foi apagado do disco), com as mesmas contas e raízes, continua nos totais. Para recomeçar, apagar os dados locais.
- Em reimport, as lacunas por fonte (linhas ilegíveis etc.) contam só o que foi lido naquela vez; "sem mudança" só é informado para Claude (o núcleo não conta isso no Codex).

## Pastas
| Sistema | Claude Code | Codex CLI |
|---|---|---|
| Linux / macOS | `~/.claude/projects`, `~/.claude-conta2/projects` | `~/.codex/sessions` |
| WSL pelo Windows | `\\wsl$\<distro>\home\<usuário>\.claude\projects` (ou `\\wsl.localhost\…`) | `\\wsl$\<distro>\home\<usuário>\.codex\sessions` |

Pastas ocultas: `Ctrl+H` (Linux), `Cmd+Shift+.` (macOS).

## Garantias e limites de confiança
- Filtro de caminhos (`src/paths.ts`): só `projects/<projeto>/<sessão>.jsonl`, `…/<sessão>/subagents/agent-*.jsonl` e `sessions/**/rollout-*.jsonl` são abertos. Com `<input webkitdirectory>` o navegador entrega a lista de todos os arquivos, mas os demais não são lidos. Com `showDirectoryPicker`, dentro de uma pasta que tem `projects/` ou `sessions/` o resto nem é percorrido.
- Para sugerir raízes, o JavaScript lê o início de cada log e usa apenas `cwd`. Parser, privacidade e leitura dos contadores são os do núcleo Go; a página soma as linhas do `detail`.
- CSP em `<meta>`: `default-src 'none'`, `connect-src 'self'`. O worker é criado por URL `blob:` para herdar essa política (um worker carregado por URL comum dependeria de cabeçalhos HTTP).
- `connect-src 'self'` não protege contra um servidor que altere o código servido. `frame-ancestors` não funciona em `<meta>`.

## Testes
```sh
npm test                    # filtro de caminhos, seleção, raízes, montagens, fs, IndexedDB, progresso, agg, comparação, abas
npm run build && npm run e2e   # Chromium headless; CHROMIUM=<exe> e E2E_SHOT=<png> opcionais
```
O e2e usa fixtures **sintéticas** de `testdata/` (mais uma cópia da sessão Claude deslocada um dia), compara com `agentops import` + `export` nativos (totais, dia, modelo, sessão; Dia × Dia padrão, setas, clique na tabela dia a dia; dias e A × B = soma manual dos dias), verifica o estado só com Fontes, as abas, 390 px sem rolagem horizontal, que a barra só avança e chega a 100%, que nada dos logs é gravado sem opt-in, reimporta do estado salvo depois de recarregar (em outra ordem de seleção), apaga, exige zero requisições fora do servidor local e confirma o bloqueio do CSP na página e em worker `blob:` (com controle sem CSP). Precisa de `unzip` e do headless shell em `~/.cache/ms-playwright`.

Com logs reais, sobre uma cópia temporária (da raiz do repositório; só imprime contagens e tempos):
```sh
work=$(mktemp -d); python3 -I testdata/perf/prep.py "$HOME" .agentops/config.json <projeto> "$work/data" metadata
(cd web-static && node e2e/real.mjs "$work/data"); rm -rf "$work"   # a cópia tem texto bruto
```
Medido em 2026-11-27, antes da AO-17 e não repetido (Chromium 158 headless, WSL2, 20 CPUs, carga 3–4; 201 logs, 255 MB, 46.988 eventos): primeira análise 19,0 s; após recarregar, 1,34–1,36 s do clique ao resultado salvo (3×), mais 0,4–0,6 s para selecionar as pastas; estado de 13,2 MB; totais iguais ao nativo. Com máquina carregada a AO-15 mediu tempos maiores. Memória não foi remedida na página.

### Roteiro manual por navegador (pendente)
Para Chrome, Edge, Firefox e Safari, no Linux, macOS e Windows+WSL: (1) escolher cada pasta da tabela, inclusive oculta e `\\wsl$`; (2) anotar o aviso de confirmação do navegador; (3) escolher `~/.claude` inteiro e conferir que só os logs são contados; (4) onde existir, repetir com "lê só os logs"; (5) analisar e comparar com o nativo nas mesmas raízes; (6) com DevTools, conferir só requisições dos assets; (7) salvar, recarregar, apagar.

| Navegador | Resultado |
|---|---|
| Chromium 158 headless (WSL2), seleção injetada pelo Playwright | passou no e2e |
| Chrome, Edge, Firefox, Safari com seletor real | **não testado** |
| `showDirectoryPicker` real | **não testado** (só handle simulado) |

## Pendências do núcleo/API (não alterados nesta ficha)
- Caminhos Windows (`C:\…`) não são aceitos como raiz.
- `by_day` do relatório sai em UTC; a página usa o `detail` e o fuso local.
- O núcleo guarda o primeiro uso visto de cada `message.id` do Claude; o protótipo de referência usava o maior output entre as linhas repetidas. Não verificado em logs reais se diferem.
- O branch das sessões Claude exigiu a única mudança em `internal/` da AO-17: `gitBranch` vai como metadado do evento de uso (`internal/ingest/claude/parse.go`).
- Uma pasta Claude e uma Codex por chamada: a página chama uma vez por par, sobre o mesmo store.
- O estado não informa se foi aceito ou ignorado.
- Um log Claude que muda durante a leitura interrompe aquela fonte (o erro é exibido).
- Depois de um novo build que mude a agregação, o relatório salvo deixa de valer e só é regravado quando houver algo novo a ler; até lá o reimport recalcula.
