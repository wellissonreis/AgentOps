# Índice de fichas — execução por dependências

Leia AGENTS.md e a ficha ativa. O contrato compartilhado está em CONTRACT.md. Atualize STATUS.md. Não leia todas as fichas de uma vez. P0 = indispensável; P1 = necessário à análise operacional; P2 = interface/conveniência. Modelos abaixo são recomendações, não uma obrigação de consumir Codex.

| ID | Entrega | Depende de | Worker padrão | Prioridade | Técnica |
|---|---|---|---|---|---|
| AO-00 | Discovery real e fontes | — | claude2 Sonnet | P0 | SDD/Spike (concluída; discovery) |
| AO-01 | Núcleo local, esquema e ingestão | AO-00 | claude2 Sonnet | P0 | TDD (concluída; esquema e ingestão determinísticos) |
| AO-02 | Sanitização, escopo e retenção | AO-01 | claude2 Sonnet | P0 | TDD (concluída; segurança) |
| AO-03 | Adaptador Claude2 | AO-01,02 | claude2 Sonnet | P0 | TDD (parser de transcripts com fixtures) |
| AO-04 | Adaptador Codex | AO-01,02 | Luna ou claude2 Sonnet | P0 | TDD (parser de rollouts e cumulativos) |
| AO-05 | Métricas e diagnóstico ZIP inicial | AO-03,04 | claude2 Sonnet | P0 | TDD (métricas e reconciliação determinísticas; ZIP verificado por teste) |
| AO-06 | Coletor contínuo e recuperação | AO-03,04 | claude2 Sonnet | P1 | TDD (recuperação/cursor determinísticos, testes de falha) |
| AO-07 | Instrumentação fichas/tmux | AO-01,02 | claude2 Sonnet | P1 | Contract Driven (protocolo de eventos fichas/tmux→coletor) |
| AO-08 | Git, builds e testes | AO-07 | claude2 Sonnet | P1 | Implementação direta (coleta git/build/teste simples e reversível) |
| AO-09 | AI-Memory e contexto | AO-03,04,07 | Luna ou claude2 Sonnet | P1 | Spike (API do AI-Memory não investigada no AO-00) |
| AO-10 | Correlação e métricas de produtividade | AO-05,07,08,09 | claude2 Sonnet | P1 | Evaluation Driven (precisão da correlação medida em fixture rotulada) |
| AO-11 | API local e dashboard | AO-05,06,10 | claude2 Sonnet | P2 | Prototype Driven (dashboard; API segue CONTRACT) |
| AO-12 | Comparações, alertas e operação diária | AO-10,11 | claude2 Sonnet | P2 | Evaluation Driven (alertas: falsos positivos/negativos medidos) |
| AO-13 | Escopo e contrato da web estática | — | claude2 Sonnet | — | SDD (decisão aprovada pelo usuário; só documentação) |
| AO-14 | Núcleo portável nativo/WASM | AO-13 | claude2 Sonnet | — | TDD (paridade nativo/WASM determinística) |
| AO-15 | Desempenho e incremental | AO-14 | claude2 Sonnet | — | Evaluation Driven (tempo e memória com limiares) |
| AO-16 | Página: seletor, dashboard de tokens, build estático | AO-14; AO-15 para aceite final | claude2 Sonnet | — | Prototype Driven (UI) |

## Caminho crítico
AO-00 → AO-01 → AO-02 → AO-03 + AO-04 (paralelo) → AO-05 → M1. Após M1, AO-06 e AO-07 podem rodar em paralelo; AO-08 e AO-09 também se não houver colisão de arquivos. Em seguida AO-10 → M2; AO-11 → AO-12 → M3. Marco 4: AO-13 → AO-14 → AO-15 e AO-16 (em paralelo se não houver colisão de arquivos); aceite de AO-16 após AO-15 → M4.

## Gates de aceite
- AO-00: discovery confirma escopo, formato real, riscos e limitações; avançar sem aprovação adicional se nenhuma integração externa/configuração/credencial for alterada e escopo/stack mantidos. Bloqueios materiais requerem decisão do usuário. Não abrir outro ciclo de planejamento.
- M1: AO-00..05 DONE; importar amostra real autorizada de cada CLI, reimportar sem duplicar, reconciliar tokens, rodar suíte, gerar ZIP sanitizado e prévia. Mostrar resultado ao usuário. Pode continuar M2 sem espera, mas não transmitir ZIP nem ativar hooks externos sem aprovação.
- M2: AO-06..10 DONE; demonstrar uma ficha real instrumentada (ou fixture rotulada se usuário ainda não autorizou hooks), suíte verde, correlação e relatório de cobertura. Declarar explicitamente lacunas.
- M3: AO-11..12 DONE; validação ponta a ponta, instruções de operação, exportação diária e limites de recursos documentados.
- M4: AO-13..16 DONE; totais idênticos nativo/WASM, metas de desempenho medidas, página validada nos navegadores da AO-16, nenhuma requisição além dos assets estáticos. Deploy somente com aprovação explícita do usuário.

## Política de escopo
Não adicionar autenticação remota, multiusuário, cloud, fila, LLM analista integrado, cobrança, IDE plugin, captura global de terminal ou implementação do jogo. Não usar dados de CPlusHub sem opt-in independente. Se uma ficha não for divisível entre workers, execute serialmente. Se ficar grande demais, divida apenas a ficha atual em subfichas pequenas preservando os critérios de aceite.

**Exceção do Marco 4 (aprovada pelo usuário):** é permitida uma página web estática local-only (arquivos selecionados pelo usuário e processados no próprio navegador). As proibições de cloud, autenticação, multiusuário e envio de dados permanecem: sem backend, login ou banco remoto. Hospedagem estática somente com aprovação explícita no deploy.
