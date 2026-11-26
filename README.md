# AgentOps — pacote Spec Driven

Monitor local para diagnóstico diário de produtividade de agentes de desenvolvimento. Este ZIP contém **especificações, não a aplicação implementada**.

## Início
1. Extraia o conteúdo em um repositório novo e independente do TaskbarWarAZ.
2. No WSL, dentro desse repositório e de uma sessão tmux, execute `claude2 --model opus` (valide se o alias está disponível na versão instalada).
3. Envie apenas: **Leia AGENTS.md e specs/INDEX.md. Inicie AO-00 e siga as dependências, priorizando M1. Não utilize claude; use claude2 obrigatoriamente e Codex apenas quando justificado.**
4. Ao concluir M1, exporte um diagnóstico real sanitizado do jogo e inspecione a prévia antes de enviar ao ChatGPT. Depois evolua M2 e M3.

## Decisões iniciais
Go + SQLite + React/TypeScript/Vite; binário local de coleta/CLI/API, sem microsserviços ou serviços externos. Discovery valida ferramentas instaladas e escolhe dependências mínimas. Dashboard somente após exportação útil. O backlog prioriza uma entrega vertical utilizável, não uma infraestrutura genérica.

- M1: importação real Claude2/Codex, inputs/outputs disponíveis, tokens, ferramentas e ZIP diário.
- M2: captura incremental, instrumentação de fichas, tmux, Git, validações, AI-Memory, diagnóstico correlacionado.
- M3: dashboard local para uso diário, comparações e alertas com evidência.

A coleta é limitada ao que as ferramentas realmente expõem. Não há garantia de obter contexto exato enviado ao modelo, raciocínio interno, limites de assinatura ou tempo ativo. Dados ausentes devem permanecer desconhecidos.
