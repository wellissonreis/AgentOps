package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentops/internal/collect/memory"
	"agentops/internal/metrics"
)

// categories are forensic files written only when the selection has events of
// the kind; otherwise the manifest declares them unavailable.
var categories = []struct{ file, prefix, reason string }{
	{"tmux-events.jsonl", "tmux.", "nenhuma observação de tmux registrada (agentops event observe)"},
	{"git-events.jsonl", "git.", "nenhum evento Git coletado (agentops validation git)"},
	{"validation-events.jsonl", "validation.", "nenhuma validação registrada (agentops validation run)"},
	{"human-interventions.jsonl", "human.", "nenhuma intervenção registrada (agentops event emit --kind human.intervention)"},
}

func (p *plan) fill(ctx context.Context, tx *sql.Tx, w *writer, s segment) (Manifest, error) {
	o := p.opts
	rep := metrics.Aggregate(s.ds)
	m := Manifest{Schema: schemaName, SchemaVersion: schemaVersion, ToolVersion: o.Version, GeneratedAt: o.Now.UTC(),
		Mode: mode(o.Forensic), Coverage: rep.Coverage, Events: rep.Totals.Events, Sessions: rep.Totals.Sessions,
		Limits: o.Limits, Omitted: map[string]int{}, Unavailable: []Unavailable{}}
	f := &m.Filters
	f.Project, f.Provider, f.Account, f.Session, f.Segment = o.Project, o.Provider, o.Account, o.Session, s.name
	m.Period.Label, m.Period.Timezone = o.PeriodLabel, o.Location.String()
	m.Period.From, m.Period.To = utc(o.Window.From), utc(o.Window.To)
	m.Period.FirstEvent, m.Period.LastEvent = rep.Totals.First, rep.Totals.Last

	missing := func(name, reason string) { m.Unavailable = append(m.Unavailable, Unavailable{name, reason}) }
	if !s.tasks.Available {
		missing("tasks", noTasks)
	}
	missing("claude cost-state", "totais auxiliares do CLI não coletados; tokens do Claude são limite inferior")
	missing("custo e cota em dinheiro", "preço e consumo da assinatura não são calculados")
	if o.Forensic {
		if len(p.instructions) == 0 {
			missing("instruction snapshots", "nenhum AGENTS.md/CLAUDE.md legível no topo das raízes autorizadas")
		}
		if p.opts.Memory == nil {
			missing("AI-Memory database", "não consultado (opt-in --ai-memory-db)")
		} else if p.opts.Memory.Status != memory.OK {
			missing("AI-Memory database", "indisponível: "+p.opts.Memory.Reason)
		}
		if p.injections == nil {
			missing("AI-Memory injections", "transcripts não lidos para injeções (opt-in --claude-dir)")
		}
		missing("contexto interno e tokens por resposta de ferramenta", "não expostos pelas fontes; não estimados")
	} else {
		missing("interactions.jsonl", "conteúdo textual só no modo forense (opt-in com prévia e confirmação)")
	}
	for _, c := range rep.Coverage {
		if !c.Available {
			missing("source "+c.Provider+"/"+c.Account, "fonte autorizada sem eventos neste recorte (lacuna)")
		}
	}

	// Streams come first so that the texts can report what they omitted.
	err := w.jsonl("events.jsonl", s.ds.Rows, o.Limits, m.Omitted, func(r metrics.Row) (any, error) { return r, nil })
	if err != nil {
		return m, err
	}
	if o.Forensic {
		m.RedactionFlags = map[string]int{}
		err := w.jsonl("interactions.jsonl", s.ds.Rows, o.Limits, m.Omitted, func(r metrics.Row) (any, error) {
			return p.interaction(ctx, tx, r, m.RedactionFlags)
		})
		if err != nil {
			return m, err
		}
		if records := memoryRecords(s); len(records) == 0 {
			missing("memory-events.jsonl", "nenhuma chamada ou injeção de AI-Memory observada neste recorte")
		} else if err := w.records("memory-events.jsonl", records, o.Limits, m.Omitted); err != nil {
			return m, err
		}
		if err := w.json("context-analysis.json", s.context); err != nil {
			return m, err
		}
		if len(p.instructions) > 0 {
			if err := w.snapshots(p.instructions, m.RedactionFlags); err != nil {
				return m, err
			}
		}
		for _, c := range categories {
			match := func(r metrics.Row) bool { return strings.HasPrefix(r.Kind, c.prefix) }
			if !slices.ContainsFunc(s.ds.Rows, match) {
				missing(c.file, c.reason)
				continue
			}
			err := w.jsonl(c.file, s.ds.Rows, o.Limits, m.Omitted, func(r metrics.Row) (any, error) {
				if !match(r) {
					return nil, nil
				}
				// References only: payloads are not duplicated.
				return map[string]any{"event_id": r.EventID, "ts": r.Timestamp, "kind": r.Kind, "session_id": r.SessionID}, nil
			})
			if err != nil {
				return m, err
			}
		}
	}

	head := map[string]any{"timezone": m.Period.Timezone, "period": m.Period, "filters": m.Filters}
	with := func(extra map[string]any) map[string]any {
		maps.Copy(extra, head)
		return extra
	}
	steps := []func() error{
		func() error {
			return w.json("daily-metrics.json", with(map[string]any{"totals": rep.Totals, "days": rep.ByDay,
				"tools": rep.Tools, "definitions": definitions}))
		},
		func() error { return w.json("sessions.json", with(map[string]any{"sessions": rep.BySession})) },
		func() error {
			return w.json("agents.json", with(map[string]any{"by_agent": rep.ByAgent, "by_model": rep.ByModel,
				"by_account": rep.ByAccount}))
		},
		func() error {
			t := s.tasks
			body := map[string]any{"available": t.Available, "tasks": t.Tasks, "summary": t.Summary, "days": t.Days,
				"correlation": t.Correlation, "repetition": repetition(s.context), "definitions": metrics.TaskDefinitions}
			if !t.Available {
				// No delivery metric is reported without instrumented tasks.
				body["summary"], body["reason"] = nil, noTasks
			}
			return w.json("tasks.json", with(body))
		},
		func() error {
			return w.json("data-quality.json", with(map[string]any{"quality": rep.Quality, "coverage": rep.Coverage,
				"correlation":     s.tasks.Correlation,
				"omitted_records": m.Omitted}))
		},
		func() error { return w.text("summary.md", summary(m, rep, s.tasks)) },
		func() error { return w.text("limitations.md", limitations(m)) },
		func() error { return w.text("README.md", readme(m)) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return m, err
		}
	}
	m.Files = slices.Clone(w.files)
	// Written last and not listed in itself.
	return m, w.add("manifest.json", func(out io.Writer) (int, error) {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return 0, enc.Encode(m)
	})
}

const noTasks = "nenhuma ficha instrumentada neste recorte: lead/cycle time, aceite, retrabalho e tokens por entrega indisponíveis"

// records streams prepared values under the same limits as jsonl.
func (w *writer) records(name string, values []any, l Limits, omitted map[string]int) error {
	rows := make([]metrics.Row, len(values))
	next := 0
	return w.jsonl(name, rows, l, omitted, func(metrics.Row) (any, error) {
		next++
		return values[next-1], nil
	})
}

func utc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

var definitions = map[string]string{
	"input_total":      "entrada processada; inclui cache (Claude: sem cache + escrita + leitura; Codex: input já inclui cached)",
	"input_uncached":   "entrada sem cache, quando observada ou derivável",
	"cache_read":       "subconjunto de input_total",
	"cache_write":      "escrita de cache, quando informada",
	"output_total":     "saída; inclui raciocínio",
	"reasoning_output": "subconjunto de output_total; não somar de novo",
	"missing":          "amostras sem o campo: a soma daquele campo é parcial",
	"tool_calls":       "chamadas de ferramenta do modelo; tool_items são comandos/arquivos dentro de uma chamada",
	"observed_bytes":   "tamanhos observados antes da sanitização; não são tokens e itens repetem texto da chamada",
	"by_day":           "dia civil no timezone do pacote",
}

func number(v *int64) string {
	if v == nil {
		return "indisponível"
	}
	return strconv.FormatInt(*v, 10)
}

func summary(m Manifest, rep metrics.Report, tasks metrics.TaskReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Resumo — %s (%s)\n\nPeríodo: %s, timezone %s. Eventos entre %s e %s (UTC).\n",
		m.Filters.Project, m.Mode, m.Period.Label, m.Period.Timezone, orNone(rep.Totals.First), orNone(rep.Totals.Last))
	fmt.Fprintf(&b, "Eventos: %d. Sessões: %d. Mensagens: %d. Chamadas de ferramenta: %d (itens internos: %d).\n",
		rep.Totals.Events, rep.Totals.Sessions, rep.Totals.Messages, rep.Totals.ToolCalls, rep.Totals.ToolItems)
	table := func(title string, groups []metrics.Group) {
		fmt.Fprintf(&b, "\n## %s\n\n| chave | eventos | respostas | entrada total | sem cache | cache lido | cache escrito | saída | raciocínio |\n|---|---|---|---|---|---|---|---|---|\n", title)
		for _, g := range groups {
			t := g.Tokens
			fmt.Fprintf(&b, "| %s | %d | %d | %s | %s | %s | %s | %s | %s |\n", g.Key, g.Events, t.Samples, number(t.InputTotal),
				number(t.InputUncached), number(t.CacheRead), number(t.CacheWrite), number(t.OutputTotal), number(t.ReasoningOutput))
		}
	}
	total := rep.Totals
	total.Key = "total"
	table("Total", []metrics.Group{total})
	table("Por conta", rep.ByAccount)
	table("Por dia", rep.ByDay)
	table("Por modelo", rep.ByModel)
	taskSummary(&b, tasks)
	b.WriteString("\n## Cobertura\n\n")
	for _, c := range rep.Coverage {
		if c.Available {
			fmt.Fprintf(&b, "- %s/%s: %d eventos, %d sessões, %d amostras de uso (%s a %s)\n",
				c.Provider, c.Account, c.Events, c.Sessions, c.UsageSamples, orNone(c.First), orNone(c.Last))
		} else {
			fmt.Fprintf(&b, "- %s/%s: **indisponível** neste recorte\n", c.Provider, c.Account)
		}
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func limitations(m Manifest) string {
	var b strings.Builder
	b.WriteString(`# Limitações

- Tokens vêm dos logs locais das CLIs. Não são custo, cota nem o contexto enviado ao modelo.
- Claude: o transcript é limite inferior (chamadas auxiliares do CLI não aparecem); cost-state não é coletado nem somado.
- Somente contas/projetos autorizados. Outras contas (inclusive a conta Claude principal) ficam fora dos totais.
- Valores nulos significam indisponível; não são zero. Somas parciais trazem contagem em "missing".
- Raciocínio interno, prompts de sistema ocultos, imagens e saídas persistidas fora do transcript não são coletados.
- Fichas, tentativas, aceite, tmux, Git e validações só existem quando emitidos explicitamente; nada é inferido.
- Correlação: só task_id explícito ou sessão informada em worker.* (--source-session) dentro do intervalo da tentativa; o resto fica não atribuído. Os scripts de tmux não informam a sessão do worker.
- Causa de retrabalho é a declarada; sem declaração é "unknown". Não indica culpa.
- Repetição (releituras, duplicatas, consultas) é potencial e não prova desperdício.
- Subagentes: o nome do agente é o identificador da fonte; nada é inferido a partir do modelo.
- Sanitização é de melhor esforço: não garante anonimização; caminhos, nomes e outros dados pessoais permanecem.
- Revise o pacote antes de compartilhar. O AgentOps não envia nada automaticamente.
`)
	if len(m.Omitted) > 0 {
		b.WriteString("\n## Truncamento\n\nOs limites cortaram o final (ordem cronológica) dos arquivos abaixo; as agregações cobrem o recorte inteiro.\n\n")
		for _, name := range slices.Sorted(maps.Keys(m.Omitted)) {
			fmt.Fprintf(&b, "- %s: %d registros omitidos\n", name, m.Omitted[name])
		}
	}
	b.WriteString("\n## Indisponível\n\n")
	for _, u := range m.Unavailable {
		fmt.Fprintf(&b, "- %s: %s\n", u.Name, u.Reason)
	}
	return b.String()
}

func readme(m Manifest) string {
	content := "Modo compacto: somente metadados e agregações, sem texto de prompts, respostas ou ferramentas."
	if m.Mode == "forensic" {
		content = "Modo forense: interactions.jsonl contém prompts, respostas e ferramentas **sanitizados** (texto sensível possível). " +
			"Ligue com events.jsonl por event_id; chamada e resultado pela correlation_id."
	}
	return "# Pacote de diagnóstico AgentOps\n\n" + content + `

- manifest.json: filtros, cobertura, limites, tamanho e SHA-256 de cada arquivo (exceto o próprio).
- summary.md: totais por conta, dia e modelo.
- daily-metrics.json: totais, dias, ferramentas e definições.
- sessions.json, agents.json: agregações por sessão, agente, modelo e conta.
- tasks.json: fichas instrumentadas (linha do tempo, tentativas, fases, métricas, definições), correlação e repetição potencial.
- events.jsonl: cronologia (metadados), ordenada por tempo e event_id; sem data ao final; attributed_task é derivado.
- Só no forense: context-analysis.json, memory-events.jsonl, instructions/ (estado atual dos arquivos) e *-events.jsonl por categoria.
- data-quality.json, limitations.md: lacunas e limites.
`
}
