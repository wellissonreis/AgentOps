export function Instructions() {
  return (
    <details open>
      <summary>Quais pastas selecionar</summary>
      <table>
        <thead>
          <tr><th>Sistema</th><th>Claude Code</th><th>Codex CLI</th></tr>
        </thead>
        <tbody>
          <tr><td>Linux / macOS</td><td><code>~/.claude/projects</code><br /><code>~/.claude-conta2/projects</code> (segunda conta)</td><td><code>~/.codex/sessions</code></td></tr>
          <tr><td>Windows nativo</td><td><code>%USERPROFILE%\.claude\projects</code><br /><code>C:\Users\SEU_USUARIO\.claude\projects</code></td><td><code>%USERPROFILE%\.codex\sessions</code></td></tr>
          <tr><td>WSL, navegador no Windows</td><td><code>\\wsl.localhost\Ubuntu\home\SEU_USUARIO\.claude\projects</code><br /><code>\\wsl$\Ubuntu\home\SEU_USUARIO\.claude-conta2\projects</code></td><td><code>\\wsl.localhost\Ubuntu\home\SEU_USUARIO\.codex\sessions</code><br /><code>\\wsl$\Ubuntu\home\SEU_USUARIO\.codex\sessions</code></td></tr>
        </tbody>
      </table>
      <ul>
        <li>Troque <code>Ubuntu</code> pelo nome da sua distribuição (<code>wsl -l</code>) e cole o caminho na barra de endereço do seletor.</li>
        <li>Pastas ocultas: no Explorer, escolha “Exibir → Itens ocultos”; no Linux, <kbd>Ctrl</kbd>+<kbd>H</kbd>; no macOS, <kbd>Cmd</kbd>+<kbd>Shift</kbd>+<kbd>.</kbd>.</li>
        <li>Adicione uma pasta de cada vez. Prefira as subpastas acima, não a pasta pessoal.</li>
      </ul>
    </details>
  );
}

/** What "Lembrar neste navegador" stores. Keep in step with docs/web-static.md. */
export function StoredData() {
  return (
    <>
      <p>Nada dos logs é gravado sem marcar “Lembrar neste navegador”. Marcado, ficam no IndexedDB deste navegador, sem criptografia da página:</p>
      <ul>
        <li>
          <strong>registros sanitizados</strong>, um por evento: projeto, provedor, conta, versão da ferramenta, tipo, datas, status, contagens de
          tokens, modelos, esforço, agentes, IDs de sessão, mensagem e evento, e metadados (nomes de ferramentas, contagens, branch e commit git, cotas
          e plano, e em alguns casos o caminho de um arquivo lido por comando);
        </li>
        <li>
          <strong>caminhos</strong>: o de cada log lido (com o nome da pasta do projeto, que reproduz o caminho dele, e o ID da sessão), a posição já
          lida e o contexto para continuar (diretório de trabalho, git, nomes e arquivos de chamadas de ferramenta ainda sem resposta);
        </li>
        <li>
          as <strong>raízes</strong> marcadas (caminhos completos), as contas e o último relatório agregado;
        </li>
        <li>
          <strong>metadados por sessão</strong>: ID, diretório de trabalho, branch, versão, cota, e a data de cada requisição, prompt, chamada e erro
          de ferramenta e compactação, com modelo, nome da ferramenta e contagens de tokens.
        </li>
      </ul>
      <p>
        Não ficam guardados os arquivos de log nem o texto de conversas, comandos e saídas de ferramentas. Registros já lembrados continuam no resultado
        mesmo que o log saia da seleção; use “Apagar dados lembrados” para recomeçar. Desmarcar “Lembrar” não apaga o que já foi guardado.
      </p>
      <p>
        Mesmo sem “Lembrar”, ficam no localStorage o que você digitar na página: os dias e intervalos de “Comparar”, os preços por modelo e as suas
        avaliações (estrelas, etiqueta e nota, ligadas ao ID da sessão).
      </p>
    </>
  );
}

export function Privacy() {
  return (
    <section className="notice">
      <p>
        <strong>Nada é enviado.</strong> A leitura e o cálculo acontecem neste navegador. O aviso de “upload de arquivos” do navegador significa
        apenas que esta página poderá lê-los. Só os logs de sessão esperados são abertos; arquivos de autenticação e os demais são ignorados.
      </p>
      <p>
        A análise usa só metadados e contagens (política <code>metadata</code>). O texto das conversas só é exibido se você pedir (aba “Conversa” de
        uma sessão, ou trechos em “Exportar para IA”): é relido dos arquivos selecionados, sanitizado, fica só em memória e nunca é guardado.
      </p>
      <p>Você precisa confiar no código servido por este endereço: é ele que lê os seus logs.</p>
    </section>
  );
}
