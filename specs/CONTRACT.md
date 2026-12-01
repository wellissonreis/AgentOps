# Contratos mínimos — AgentOps

## Arquitetura e limites
Um binário Go com subcomandos `doctor`, `import`, `collect`, `event`, `export`, `serve`, `purge` (implementar quando a ficha pedir). SQLite local; frontend React/TS/Vite servido localmente em M3. Go HTTP padrão, driver SQLite único, migrações versionadas. Sem Docker obrigatório, filas, serviços remotos ou LLM. Descoberta decide caminhos e versões. Binding loopback por padrão; proteção de endpoints sensíveis e contra acesso de origens externas em M3. Configuração explícita por projeto, caminho canônico e conta. Inicialmente somente TaskbarWarAZ, Claude2 e Codex; não varrer todos os projetos em `~/.claude`. Excluir diretórios de autenticação, links que escapem de raiz e arquivos não autorizados. O coletor deve funcionar sem permissão elevada.

## Modelo lógico (implementar apenas campos usados por cada marco)
- projects: id, slug, roots autorizadas, provider/account allowlist, política de conteúdo.
- sessions: id interno, source_session_id, project_id, provider, account, model, agent (nullable), reasoning_effort (nullable), start/end observados, proveniência. Não inferir nome a partir de modelo.
- events: event_id estável, source, source_version, native_id/offset, project_id, session_id?, task_id?, attempt_id?, correlation_id?, parent_id?, agent?, model?, kind, timestamp UTC?, ingested_at, status?, payload_metadata, content_id?, quality (observed/derived/estimated/unknown). Chaves e índices para projeto/tempo/sessão. Timestamp ausente não é timestamp observado.
- contents: id, texto sanitizado, tamanho original/sanitizado, hash de texto sanitizado, truncado?, flags de redação, política aplicada. Separar payload de metadados. Nenhum segredo bruto persistido no banco, FTS, arquivo temporário, log ou export.
- usage: event_id, input_total?, input_uncached?, cache_read?, cache_write?, output_total?, reasoning_output?, raw_semantics, sample_kind (delta/cumulative), quality. Nulos representam indisponível; zero só quando observado ou corretamente derivado. Manter unidade original e proveniência.
- cursors: source_id, file_identity, offset/checkpoint, fingerprint e versão do parser; gravar atomicamente com eventos.
- tasks/attempts: ID, projeto, complexidade declarada (simple/medium/complex/unknown), estratégia, estado, timestamps e evidência de aceite/reabertura.

## Tipos de eventos
`message.user`, `message.agent`, `message.briefing`, `message.handoff`, `tool.started`, `tool.completed`, `usage.reported`, `session.started`, `session.compacted`, `session.closed`, `task.created`, `task.classified`, `planning.started`, `planning.completed`, `worker.dispatched`, `worker.started`, `worker.completed`, `worker.blocked`, `worker.failed`, `validation.started`, `validation.completed`, `review.started`, `review.completed`, `human.intervention`, `task.reopened`, `task.accepted`, `task.failed`, `memory.retrieved`, `memory.changed`, `git.commit`, `git.change`, `tmux.observed`. Extensões versionadas. Registro manual ou inferido deve indicar origem. Não criar eventos de planejamento/aceite automaticamente sem evidência.

## Semântica de tokens
Claude: componentes de entrada sem cache, criação e leitura de cache são separados quando o formato confirma isso; entrada processada = soma dos componentes não sobrepostos. Codex: input total normalmente já inclui cached input; output inclui reasoning quando o formato confirma; derivar entrada sem cache somente se ambos forem conhecidos. Não somar subcomponentes duas vezes. Adaptadores precisam validar semântica no discovery. Eventos cumulativos viram deltas por série; tratar reinício/compactação/reset sem assumir delta negativo; eventos de replay deduplicados. Se não for possível reconciliar, marcar lacuna, não fabricar total. Separar tokens processados de custo estimado API e cota da assinatura. Preço/cota indisponível é nulo; não converter tokens brutos em cota.

## Conteúdo e cobertura
Capturar inputs do usuário, briefings, outputs do agente, instruções acessíveis, resultados de ferramenta, leituras de arquivo, chamadas/retornos AI-Memory e intervenções que estejam efetivamente disponíveis e autorizados. Não tentar obter prompts internos ocultos, raciocínio privado, credenciais ou todo o contexto efetivamente enviado ao modelo. Texto bruto de raciocínio não é necessário. Preservar sequência, origem, comprimento, referências, tamanhos, lacunas e truncamento. Limite configurável por evento/export; se truncar, registrar quantidade omitida. Retenção padrão sugerida 30 dias para conteúdo e 180 dias metadados, configurável; documentar limite em disco e exclusão, inclusive resíduos/arquivos gerados pelo próprio AgentOps. Export de conteúdo somente por escolha explícita após prévia e confirmação; sanitização não garante anonimização.

## Métricas
- Lead time = aceite − criação quando ambos observados; cycle time = aceite − início de execução. Tempo por fase = pares de eventos correlacionados; intervalos incompletos não viram zero. Paralelismo = sobreposição de intervalos instrumentados; tempo ativo/ocioso apenas se evidência suficiente; duração de processo não é tempo de trabalho. Não somar tempos paralelos para obter tempo de relógio.
- Tokens por entrega aceita = consumo atribuído às fichas aceitas no recorte (inclui tentativas associadas), dividido pelo número aceito; apresentar consumo não atribuído e cobertura. Não usar total do período sem explicitar o denominador/coorte. Sem entregas aceitas = indisponível.
- Retrabalho = fichas reabertas ou tentativas adicionais por coorte, mostrar denominadores, distinguir mudança de escopo/erro/causa desconhecida. Aceite na primeira tentativa somente para fichas instrumentadas. P50/P95 com n e método documentado.
- Duplicação exata por hash, releitura por caminho normalizado e versão/hash observável. Sem evidência de versão, apenas repetição potencial. Repetição não prova desperdício. Comparações por complexidade, estratégia, modelo e período; não confundir correlação com causalidade.
- Toda métrica inclui período, timezone, filtros, origem, definição, cobertura, qualidade e amostra quando pertinente. Horários persistidos em UTC; default de apresentação America/Sao_Paulo.

## Export ZIP versionado
`manifest.json` (schema, versão, filtros, período/timezone, cobertura, origem, tamanho/contagem/checksum por arquivo; checksum não inclui manifesto), `README.md`, `summary.md`, `daily-metrics.json`, `sessions.json`, `agents.json`, `tasks.json`, `events.jsonl`, `data-quality.json`, `limitations.md`. Em modo forense com opt-in: `interactions.jsonl` (inputs/outputs e ferramentas sanitizados, links por ID), `memory-events.jsonl`, `tmux-events.jsonl`, `git-events.jsonl`, `validation-events.jsonl`, `human-interventions.jsonl`, `context-analysis.json`, snapshots sanitizados dos arquivos de instrução autorizados. M1 inclui os arquivos suportados e explicita os demais como indisponíveis no manifesto; M2 completa fontes viáveis. Evitar duplicar payload integral em várias saídas. JSONL streamado, ordenação estável por tempo/event_id, truncamento e amostragem explicitados. Modo compacto só metadados e agregações por padrão. ZIP nunca inclui DB bruto, credenciais ou logs originais. Limites configuráveis e divisão por sessão/ficha/período; não enviar automaticamente.

## Organização sugerida
`cmd/agentops`, `internal/store`, `internal/privacy`, `internal/ingest/claude`, `internal/ingest/codex`, `internal/collect`, `internal/instrument`, `internal/metrics`, `internal/export`, `internal/http`, `web`, `testdata` (fixtures sintéticas/sanitizadas). Não criar abstrações sem uso. Preferir testes de tabela, fixtures pequenas, testes de integração SQLite temporário. Cada marco: `go test ./...`; frontend build/test após sua criação. Evidência real nunca deve entrar no Git.

## Web estática (M4)
Exceção a "Arquitetura e limites" apenas para a página estática; o binário local não muda.
- Entrada: somente arquivos selecionados pelo usuário no navegador, somente leitura. Processar apenas os logs esperados; arquivos de autenticação e demais nunca são lidos.
- Processamento: parser, sanitização e métricas do núcleo Go em WebAssembly, sem fork das regras.
- Persistência: nada fora do navegador. IndexedDB é opcional e apagável pela própria página; nenhum segredo bruto é persistido.
- Rede: nenhuma requisição além dos assets estáticos; CSP com `connect-src 'self'`, sem terceiros nem analytics. Nenhum dado dos logs vai em requisições.
- Paridade: mesma entrada e política produzem totais de tokens e eventos idênticos no nativo e no WASM.
