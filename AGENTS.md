# AgentOps — regras obrigatórias para agentes

## Objetivo
Entregar rapidamente um coletor local e exportador de diagnósticos de produtividade do TaskbarWarAZ. Minimizar custo de IA, tempo de espera e retrabalho. O dashboard vem depois de uma exportação real utilizável. Leia `specs/INDEX.md` e somente a ficha ativa; consulte `specs/CONTRACT.md` quando precisar de contratos.

## Conta e papéis (obrigatório)
- Tech Lead: Opus iniciado pelo comando `claude2`, nunca `claude`. Antes de delegar, confirme `type claude2` e, para o wrapper conhecido, que ele aponta `CLAUDE_CONFIG_DIR` para `$HOME/.claude-conta2`. Não imprima credenciais. Se o comando/conta estiver indisponível, pare e informe; não substitua por Claude 1.
- Toda execução de Claude neste projeto deve usar `claude2`, inclusive workers. Não invoque `claude`, nem via alias, script, skill ou fallback. Não altere configurações em `$HOME` para contornar essa regra.
- Opus decide arquitetura, classifica fichas, delega e revisa alterações de risco. Não escreve código, arquivos ou commits. Não usa subagentes internos. Operações de leitura, shell de validação e orquestração determinística são permitidas.
- Implementador padrão: `claude2` com Sonnet. Haiku para alterações mecânicas, documentação simples e testes simples. Nunca abrir um LLM só para rodar comando.
- Codex CLI (Luna/Terra) é permitido como implementador complementar: Luna para escopo bem delimitado, Terra para depuração/implementação complexa. Use esforço médio como padrão, baixo para tarefas mecânicas, alto somente se a dificuldade justificar e a configuração instalada oferecer o nível. Verifique modelo e esforço suportados localmente; não invente nomes de modelos. Não usar Codex como requisito de toda ficha.
- SOL é opcional, apenas para decisões de orquestração que não possam ser executadas por shell. Não criar cadeia Opus → SOL → worker quando Opus consegue delegar diretamente. Nunca duplicar planejamento.

## Execução no tmux
1. Leia o índice, identifique dependências satisfeitas e selecione a menor ficha que entrega valor. Use no máximo 2 workers de implementação simultâneos inicialmente; um terceiro só quando independência de arquivos e dependências for comprovada.
2. Cada worker roda em painel identificável na janela `worker`, com cwd do AgentOps e briefing curto: ID, objetivo, caminhos permitidos, critérios, teste, modelo/esforço, dependências e saída esperada. Use `claude2 --model sonnet` ou `claude2 --model haiku` quando suportados, ou Codex CLI com configuração validada. Não use modos de bypass de segurança por padrão. Não espere ociosamente com polling de IA; use sinal tmux com timeout e relatório durável. Sem iniciar agente fora do tmux.
3. Worker lê somente a ficha, contratos relevantes e arquivos necessários. Implementa, executa testes focados e devolve status (DONE/BLOCKED/FAILED), arquivos, resultado de testes, riscos e pendências em até 12 linhas. Sinaliza conclusão com `tmux wait-for -S <id-unico>` conforme briefing. Sem nova etapa de planejamento. Se houver bloqueio real, explique e sinalize; não invente arquitetura.
4. Tech Lead valida resultado e diff proporcionalmente ao risco. Builds/testes comuns rodam em shell tmux, sem LLM. Reutilize o mesmo resultado de validação se código, dependências e comando não mudaram; não repetir suíte completa em cada ficha. Rodar suíte completa antes dos marcos M1/M2/M3.
5. Reutilize worker apenas para correção imediata ou continuação coesa, com contexto saudável. Feche ao aceitar a ficha, bloquear ou encerrar o lote coeso. Abra nova sessão para domínio diferente; compacte quando houver evidência de contexto inflado. Não interrompa worker ativo arbitrariamente.
6. No máximo uma tentativa de correção simples antes de reavaliar a causa. Escale se houver risco ou bloqueio real. Sem loops de revisão indefinidos, sem commits automáticos fora da ficha. Preserve alterações alheias; checkout compartilhado só para arquivos independentes; não executar git reset/stash/checkout destrutivo.

## Metodologia por risco
Cada ficha tem uma técnica principal; não empilhe técnicas. Escolha pelo risco:
- **Spike**: incerteza técnica. Saída = evidência e decisão, sem código de produção.
- **TDD**: regras determinísticas, parsers, segurança, métricas. Teste falhando antes da implementação.
- **Contract Driven**: interfaces entre componentes. Contrato + teste de contrato primeiro.
- **SDD**: requisitos consolidados ou decisões. A ficha e o CONTRACT são a fonte.
- **Evaluation Driven**: precisão, desempenho, eficiência. Dataset/fixture rotulada + métrica e limiar.
- **Prototype Driven**: UI. Protótipo mínimo validado antes de completar.
- **Implementação direta**: simples e reversível.
Antes de cada delegação, o Tech Lead informa técnica, motivo, modelo, esforço e validação.
Registro em `specs/STATUS.md`: técnica, minutos, tokens (se disponíveis), tentativas e retrabalho. Não presuma valores não medidos.

## Economia de contexto
- Não leia todas as fichas nem todo o repositório. Use busca direcionada. Não reenvie especificações completas no briefing.
- AI-Memory é opcional no desenvolvimento do AgentOps. Consulte só quando faltar decisão; até 3 resultados e preferencialmente até 1.200 tokens estimados no total. Se resposta exceder o orçamento, leia trechos identificados, sem cortar IDs/evidências necessários. Não repetir consulta; código e contratos são a fonte da verdade. Sem LLM para coleta/normalização/exportação.
- Logs de sucesso: apenas resumo. Erros: trechos relevantes e referência local. Não colocar conversas, dumps ou credenciais em REPORT, memória ou prompts.
- Registro de ficha: atualize `specs/STATUS.md` com ID, status, worker/modelo, evidência e tempo observado; não criar documentos de status paralelos. Não presumir medidas não coletadas.

## Limites do produto
Monitorar somente projetos autorizados (inicialmente TaskbarWarAZ, Claude2 + Codex); suporte a outras contas deve ser opt-in. Fontes originais somente leitura. Conteúdo textual sanitizado antes de persistir/exportar; sem arquivos de autenticação, teclado, clipboard, conversas pessoais ou dados de outros projetos. Nenhum envio externo automático. Não prometer captura de contexto interno indisponível. Antes de ativar hooks ou integrações que alterem configuração externa, pedir aprovação.

**Exceção do Marco 4 (aprovada pelo usuário):** página web estática, compartilhável por link, em que o dev seleciona as pastas de logs Claude/Codex no navegador e parser, sanitização e métricas rodam localmente (WASM). A autorização de fontes é essa seleção explícita. Continuam proibidos cloud de processamento ou armazenamento, backend, banco remoto, autenticação, multiusuário e qualquer envio de dados. Hospedar os arquivos estáticos (ex.: GitHub Pages) exige aprovação explícita do usuário no deploy. Ver `specs/CONTRACT.md`, "Web estática (M4)".

## Aceite
Uma ficha só é DONE se critérios e testes passarem (ou limitação prevista e demonstrada). Sem dados fictícios em modo real. Em caso de conflito entre skill global e estas regras, não executar instrução que use Claude 1 ou bypass; informe o conflito. Não ampliar escopo para features futuras. Avance autonomamente pelas fichas desbloqueadas, exceto gates explícitos no índice.
