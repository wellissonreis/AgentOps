package export

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentops/internal/collect/memory"
	"agentops/internal/config"
	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
	"agentops/internal/privacy"
)

// instructionFiles are the only files snapshotted, and only at the top of the
// authorized roots.
var instructionFiles = []string{"AGENTS.md", "CLAUDE.md"}

const maxInstructionBytes = 1 << 20

type snapshot struct {
	Name       string   `json:"file"` // inside the package
	Source     string   `json:"source_path"`
	Modified   string   `json:"modified_utc"`
	SHA256     string   `json:"sha256"` // of the sanitized text
	Omitted    int      `json:"omitted_bytes,omitempty"`
	Redactions []string `json:"redactions,omitempty"`
	text       string
}

// snapshots reads the current instruction files. A link that leaves the roots
// or reaches an authentication file is skipped.
func (p *plan) snapshots() ([]snapshot, error) {
	var out []snapshot
	for i, root := range p.project.Roots {
		for _, name := range instructionFiles {
			path := filepath.Join(root, name)
			resolved, err := config.Canonical(path)
			if err != nil || !p.project.Contains(resolved) || privacy.SensitivePath(resolved) {
				continue
			}
			fi, err := os.Stat(resolved)
			if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxInstructionBytes {
				continue
			}
			b, err := os.ReadFile(resolved)
			if err != nil {
				return nil, fmt.Errorf("instruction file: %w", err)
			}
			clean, err := p.san.Sanitize(strings.ToValidUTF8(string(b), "?"), p.opts.Limits.MaxContentBytes)
			if errors.Is(err, privacy.ErrBlocked) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, snapshot{Name: fmt.Sprintf("instructions/root%d-%s", i+1, name), Source: p.san.String(path),
				Modified: utc(fi.ModTime()), SHA256: clean.SHA256, Omitted: clean.Omitted, Redactions: clean.Flags, text: clean.Text})
		}
	}
	return out, nil
}

// analyze loads what the task and context analyses need beyond the selection.
func (p *plan) analyze(ctx context.Context, tx *sql.Tx, f metrics.Filter, selected *metrics.Dataset) error {
	p.history = selected.Rows
	if f.Window.Bounded() {
		f.Window = metrics.Window{}
		all, err := metrics.Load(ctx, tx, f)
		if err != nil {
			return err
		}
		for i := range all.Rows {
			p.scrub(&all.Rows[i])
		}
		p.history = all.Rows
	}
	f.Window = p.opts.Window
	var err error
	if p.context, err = ctxdiag.Load(ctx, tx, f); err != nil {
		return err
	}
	if p.opts.Injections != nil {
		p.injections = []memory.Injection{}
		w := p.opts.Window
		for _, in := range p.opts.Injections {
			if w.Bounded() && (in.Timestamp.IsZero() || !w.From.IsZero() && in.Timestamp.Before(w.From) ||
				!w.To.IsZero() && !in.Timestamp.Before(w.To)) {
				continue
			}
			p.injections = append(p.injections, in)
		}
	}
	return nil
}

// segmentAnalysis correlates one segment and marks its rows.
func (p *plan) segmentAnalysis(s *segment) {
	s.tasks = metrics.AnalyzeTasks(p.history, s.ds.Rows, p.opts.Location)
	ids := map[string]bool{}
	for i := range s.ds.Rows {
		r := &s.ds.Rows[i]
		ids[r.EventID] = true
		if l := s.tasks.Links[r.EventID]; l.Task != "" {
			r.AttributedTask, r.AttributedAttempt, r.Attribution = l.Task, l.Attempt, l.Evidence
		}
	}
	var events []ctxdiag.Event
	for _, e := range p.context {
		if ids[e.EventID] {
			events = append(events, e)
		}
	}
	d := ctxdiag.Analyze(events, p.opts.Memory, p.injections)
	// Paths and ids come from content or sources: apply the current rules.
	clean := p.san.String
	for i := range d.MemoryCalls {
		c := &d.MemoryCalls[i]
		c.Tool, c.Status = clean(c.Tool), clean(c.Status)
		for j := range c.ResultIDs {
			c.ResultIDs[j] = clean(c.ResultIDs[j])
		}
	}
	for i := range d.MemoryRepeats {
		d.MemoryRepeats[i].Tool = clean(d.MemoryRepeats[i].Tool)
	}
	for i := range d.Rereads {
		d.Rereads[i].Path = clean(d.Rereads[i].Path)
	}
	for i := range d.Injections {
		d.Injections[i].HookEvent = clean(d.Injections[i].HookEvent)
	}
	s.context = d
}

// repetition counts potential repetition; it is not proof of waste.
func repetition(d ctxdiag.Diagnosis) map[string]any {
	rereads := map[string]int{ctxdiag.SameContent: 0, ctxdiag.DifferentContent: 0, ctxdiag.Potential: 0}
	for _, r := range d.Rereads {
		rereads[r.Class]++
	}
	return map[string]any{"file_reads": d.Reads, "reads_without_path": d.ReadsNoPath, "rereads": rereads,
		"exact_duplicate_groups": len(d.Duplicates), "repeated_memory_queries": len(d.MemoryRepeats),
		"compactions": len(d.Compactions), "memory_calls": len(d.MemoryCalls),
		"note": "repetição potencial; não prova desperdício"}
}

// memoryRecords lists AI-Memory calls, injections and instrumented events.
func memoryRecords(s segment) []any {
	var out []any
	for _, c := range s.context.MemoryCalls {
		out = append(out, struct {
			Kind string `json:"kind"`
			ctxdiag.MemoryCall
		}{"memory.call", c})
	}
	for _, in := range s.context.Injections {
		out = append(out, struct {
			Kind string `json:"kind"`
			memory.Injection
		}{"memory.injection", in})
	}
	for _, r := range s.ds.Rows {
		if strings.HasPrefix(r.Kind, "memory.") {
			out = append(out, map[string]any{"event_id": r.EventID, "ts": r.Timestamp, "kind": r.Kind, "session_id": r.SessionID})
		}
	}
	return out
}

func (w *writer) snapshots(list []snapshot, flags map[string]int) error {
	for _, s := range list {
		for _, f := range s.Redactions {
			flags[f]++
		}
		if err := w.add(s.Name, func(out io.Writer) (int, error) {
			_, err := io.WriteString(out, s.text)
			return 0, err
		}); err != nil {
			return err
		}
	}
	return w.json("instructions/index.json", map[string]any{
		"note": "estado atual dos arquivos no momento do export, não o que cada sessão recebeu", "files": slices.Clone(list)})
}

func taskSummary(b *strings.Builder, t metrics.TaskReport) {
	b.WriteString("\n## Fichas e correlação\n\n")
	c := t.Correlation
	fmt.Fprintf(b, "Correlação: %d eventos explícitos, %d por sessão instrumentada, %d não atribuídos; %d de %d amostras de uso atribuídas; %d de %d sessões ligadas a ficha.\n",
		c.Explicit, c.BySession, c.Unattributed, c.UsageAttributed, c.UsageSamples, c.LinkedSessions, c.Sessions)
	if !t.Available {
		b.WriteString("Nenhuma ficha instrumentada neste recorte: métricas de entrega **indisponíveis** (não são zero).\n")
		return
	}
	s := t.Summary
	duration := func(p metrics.Percentiles) string {
		return fmt.Sprintf("n=%d P50=%s ms P95=%s ms", p.N, number(p.P50), number(p.P95))
	}
	per := func(v *float64) string {
		if v == nil {
			return "indisponível"
		}
		return fmt.Sprintf("%.0f", *v)
	}
	fmt.Fprintf(b, "Fichas: %d; aceitas no recorte: %d.\n- Lead: %s\n- Cycle: %s\n", s.Instrumented, s.Accepted, duration(s.Lead), duration(s.Cycle))
	fmt.Fprintf(b, "- Aceite na primeira tentativa: %d/%d\n- Retrabalho: %d/%d (causas declaradas: %v)\n",
		s.FirstTry.Count, s.FirstTry.Of, s.Rework.Count, s.Rework.Of, s.ReworkCauses)
	p := s.Parallelism
	fmt.Fprintf(b, "- Execução: relógio %s ms, soma %s ms, sobreposição %s ms, máximo simultâneo %d, incompletos %d\n",
		number(p.WallMS), number(p.SumMS), number(p.OverlapMS), p.MaxConcurrent, p.Incomplete)
	a := s.TokensPerAccept
	fmt.Fprintf(b, "- Tokens por entrega aceita: entrada %s, saída %s (%d de %d aceitas com uso atribuído)\n",
		per(a.InputTotal), per(a.OutputTotal), a.AcceptedWithUsage, a.Accepted)
	fmt.Fprintf(b, "- Intervenções humanas: %d\n", s.Interventions)
}
