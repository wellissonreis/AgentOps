package httpapi

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"agentops/internal/config"
	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
	"agentops/internal/privacy"
	"agentops/internal/store"
)

const (
	// maxShownContent bounds each content on screen; the rest is counted.
	maxShownContent = 16 << 10
	maxListed       = 100
)

type shownContent struct {
	Text          string   `json:"text"`
	OriginalBytes int64    `json:"original_bytes"`
	OmittedBytes  int64    `json:"omitted_bytes,omitempty"`
	Redactions    []string `json:"redactions,omitempty"`
}

type shownEvent struct {
	EventID       string        `json:"event_id"`
	Timestamp     string        `json:"ts,omitempty"`
	Kind          string        `json:"kind"`
	Status        string        `json:"status,omitempty"`
	Quality       string        `json:"quality"`
	Agent         string        `json:"agent,omitempty"`
	Model         string        `json:"model,omitempty"`
	CorrelationID string        `json:"correlation_id,omitempty"`
	Tool          any           `json:"tool,omitempty"`
	ObservedBytes *int64        `json:"observed_bytes,omitempty"`
	Usage         *store.Usage  `json:"usage,omitempty"`
	Content       *shownContent `json:"content,omitempty"`
	Withheld      string        `json:"content_withheld,omitempty"`
}

// content reads one stored text under the same rules as the forensic export:
// project and content policy must allow it and it is sanitized again.
func (s *server) content(ctx context.Context, project config.Project, ref string, e *shownEvent) error {
	if project.ContentPolicy != config.PolicyContent {
		e.Withheld = "policy"
		return nil
	}
	var text, policy string
	var original, cut sql.NullInt64
	var stored sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT text, original_size, truncated, redaction_flags, policy FROM contents WHERE id=?`,
		ref).Scan(&text, &original, &cut, &stored, &policy)
	if errors.Is(err, sql.ErrNoRows) { // purged since the selection was loaded
		e.Withheld = "removed"
		return nil
	}
	if err != nil {
		return err
	}
	if policy != config.PolicyContent {
		e.Withheld = "policy"
		return nil
	}
	clean, err := s.san.Sanitize(text, maxShownContent)
	if errors.Is(err, privacy.ErrBlocked) {
		e.Withheld = "blocked"
		return nil
	}
	if err != nil {
		return err
	}
	flags := clean.Flags
	if stored.String != "" {
		flags = append(flags, strings.Split(stored.String, ",")...)
	}
	slices.Sort(flags)
	e.Content = &shownContent{Text: clean.Text, OriginalBytes: original.Int64, OmittedBytes: cut.Int64 + int64(clean.Omitted),
		Redactions: slices.Compact(flags)}
	return nil
}

// session returns the aggregate of one session and one page of its events.
// Contents are read only for that page.
func (s *server) session(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	sc, err := s.resolve(queryParams(q.Get))
	if err != nil {
		return nil, err
	}
	sc.filter.Session = r.PathValue("id")
	ds, err := s.selected(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	rep := metrics.Aggregate(ds)
	if len(rep.BySession) == 0 {
		return nil, notFound("sessão sem eventos neste recorte (confira o período e os filtros)")
	}
	p, from, to, err := paginate(q.Get, len(ds.Rows), 50, 100)
	if err != nil {
		return nil, err
	}
	events := []shownEvent{}
	for _, row := range ds.Rows[from:to] {
		e := shownEvent{EventID: row.EventID, Timestamp: row.Timestamp, Kind: row.Kind, Status: row.Status,
			Quality: row.Quality, Agent: row.Agent, Model: row.Model, CorrelationID: row.CorrelationID,
			Tool: row.Metadata["tool"], ObservedBytes: row.ObservedBytes, Usage: row.Usage}
		for _, key := range []string{"agentops_content_withheld", "content_omitted"} {
			if v, ok := row.Metadata[key].(string); ok {
				e.Withheld = cmp.Or(e.Withheld, v)
			}
		}
		if row.ContentRef != "" {
			if err := s.content(r.Context(), sc.project, row.ContentRef, &e); err != nil {
				return nil, err
			}
		}
		events = append(events, e)
	}
	return map[string]any{"query": sc.echo(), "content_policy": sc.project.ContentPolicy, "session": rep.BySession[0],
		"pagination": p, "events": events}, nil
}

// task returns the timeline of one instrumented task.
func (s *server) task(_ http.ResponseWriter, r *http.Request) (any, error) {
	sc, err := s.resolve(queryParams(r.URL.Query().Get))
	if err != nil {
		return nil, err
	}
	ds, err := s.selected(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	t, err := s.tasks(r.Context(), sc, ds)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(t.Tasks, func(x metrics.Task) bool { return x.ID == r.PathValue("id") })
	if i < 0 {
		return nil, notFound("ficha sem eventos neste recorte (confira o período e os filtros)")
	}
	return map[string]any{"query": sc.echo(), "task": t.Tasks[i], "definitions": metrics.TaskDefinitions}, nil
}

// diagnosis is cached: it reads the tool inputs of the whole selection.
func (s *server) diagnosis(ctx context.Context, sc scope) (*ctxdiag.Diagnosis, error) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if err := s.refresh(ctx); err != nil {
		return nil, err
	}
	key := filterKey(sc.filter) + "\x00" + sc.Model + "\x00" + sc.Agent
	if d := s.cache.contexts[key]; d != nil {
		return d, nil
	}
	events, err := ctxdiag.Load(ctx, s.DB, sc.filter)
	if err != nil {
		return nil, err
	}
	kept := events[:0]
	for _, e := range events {
		s.scrub(&e.Row)
		if sc.matches(&e.Row) {
			kept = append(kept, e)
		}
	}
	// AI-Memory database and injections are export opt-ins, not read here.
	d := ctxdiag.Analyze(kept, nil, nil)
	// Paths and ids come from content: apply the current rules, as the export.
	for i := range d.MemoryCalls {
		c := &d.MemoryCalls[i]
		c.Tool, c.Status = s.san.String(c.Tool), s.san.String(c.Status)
		for j := range c.ResultIDs {
			c.ResultIDs[j] = s.san.String(c.ResultIDs[j])
		}
	}
	for i := range d.MemoryRepeats {
		d.MemoryRepeats[i].Tool = s.san.String(d.MemoryRepeats[i].Tool)
	}
	for i := range d.Rereads {
		d.Rereads[i].Path = s.san.String(d.Rereads[i].Path)
	}
	s.cache.contexts[key] = &d
	return &d, nil
}

func head[T any](list []T) []T {
	if len(list) == 0 {
		return []T{}
	}
	return list[:min(len(list), maxListed)]
}

// context reports observable context. Lists are cut; counts cover everything.
func (s *server) context(_ http.ResponseWriter, r *http.Request) (any, error) {
	sc, err := s.resolve(queryParams(r.URL.Query().Get))
	if err != nil {
		return nil, err
	}
	d, err := s.diagnosis(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	classes := map[string]int{ctxdiag.SameContent: 0, ctxdiag.DifferentContent: 0, ctxdiag.Potential: 0}
	for _, x := range d.Rereads {
		classes[x.Class]++
	}
	// Largest groups first.
	duplicates := slices.Clone(d.Duplicates)
	slices.SortStableFunc(duplicates, func(a, b ctxdiag.Duplicate) int { return cmp.Compare(b.Count, a.Count) })
	return map[string]any{"query": sc.echo(),
		"counts": map[string]any{"file_reads": d.Reads, "reads_without_path": d.ReadsNoPath, "rereads": classes,
			"exact_duplicate_groups": len(d.Duplicates), "memory_calls": len(d.MemoryCalls),
			"repeated_memory_queries": len(d.MemoryRepeats), "compactions": len(d.Compactions)},
		"listed_limit": maxListed, "sources": head(d.Sources), "rereads": head(d.Rereads),
		"duplicates": head(duplicates), "compactions": head(d.Compactions), "memory_calls": head(d.MemoryCalls),
		"response_tokens": d.ResponseTokens, "internal_context": d.InternalContext, "memory_db": d.MemoryDB,
		"note": "repetição potencial não prova desperdício; tamanhos são bytes, nunca tokens"}, nil
}
