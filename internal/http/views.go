package httpapi

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"agentops/internal/metrics"
)

// meta lists what the filters accept.
func (s *server) meta(_ http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.project(r.URL.Query().Get("project"))
	if err != nil {
		return nil, err
	}
	var projects []map[string]any
	for _, c := range s.Config.Projects {
		projects = append(projects, map[string]any{"slug": c.Slug, "content_policy": c.ContentPolicy, "sources": c.Sources})
	}
	var allowed []string
	args := []any{p.Slug}
	for _, src := range p.Sources {
		allowed = append(allowed, `(e.provider=? AND e.account=?)`)
		args = append(args, src.Provider, src.Account)
	}
	distinct := func(column, absent string) ([]string, error) {
		rows, err := s.DB.QueryContext(r.Context(), `SELECT DISTINCT COALESCE(e.`+column+`, '') FROM events e
			JOIN projects p ON p.id=e.project_id WHERE p.slug=? AND (`+strings.Join(allowed, " OR ")+`)`, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				return nil, err
			}
			out = append(out, cmp.Or(s.san.String(v), absent))
		}
		slices.Sort(out)
		return slices.Compact(out), rows.Err()
	}
	models, err := distinct("model", "unknown")
	if err != nil {
		return nil, err
	}
	agents, err := distinct("agent", "unattributed")
	if err != nil {
		return nil, err
	}
	return map[string]any{"version": s.Version, "projects": projects, "project": p.Slug, "models": models,
		"agents": agents, "default_period": defaultPeriod, "default_timezone": defaultTimezone}, nil
}

// version lets the dashboard poll cheaply and reload only after a change.
func (s *server) version(_ http.ResponseWriter, r *http.Request) (any, error) {
	v, err := s.dataVersion(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"data_version": v}, nil
}

type taskItem struct {
	ID         string         `json:"task_id"`
	State      string         `json:"state"`
	Complexity string         `json:"complexity"`
	Strategy   string         `json:"strategy"`
	CreatedAt  string         `json:"created_at,omitempty"`
	AcceptedAt string         `json:"accepted_at,omitempty"`
	LeadMS     *int64         `json:"lead_ms"`
	CycleMS    *int64         `json:"cycle_ms"`
	Attempts   int            `json:"attempts"`
	Tokens     metrics.Tokens `json:"tokens"`
}

func (s *server) overview(_ http.ResponseWriter, r *http.Request) (any, error) {
	sc, err := s.resolve(queryParams(r.URL.Query().Get))
	if err != nil {
		return nil, err
	}
	ds, err := s.selected(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	rep := metrics.Aggregate(ds)
	t, err := s.tasks(r.Context(), sc, ds)
	if err != nil {
		return nil, err
	}
	list := []taskItem{}
	for _, x := range t.Tasks {
		list = append(list, taskItem{x.ID, x.State, x.Complexity, x.Strategy, x.CreatedAt, x.AcceptedAt,
			x.LeadMS, x.CycleMS, len(x.Attempts), x.Tokens})
	}
	tasks := map[string]any{"available": t.Available, "list": list, "days": t.Days, "correlation": t.Correlation,
		"definitions": metrics.TaskDefinitions, "summary": nil}
	// As in the export, no delivery metric without instrumented tasks.
	if t.Available {
		tasks["summary"] = t.Summary
	}
	return map[string]any{"query": sc.echo(), "totals": rep.Totals, "by_day": rep.ByDay, "by_account": rep.ByAccount,
		"by_model": rep.ByModel, "by_agent": rep.ByAgent, "tools": rep.Tools, "coverage": rep.Coverage,
		"quality": rep.Quality, "tasks": tasks}, nil
}

// sessions lists aggregates only: no content is read.
func (s *server) sessions(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	sc, err := s.resolve(queryParams(q.Get))
	if err != nil {
		return nil, err
	}
	ds, err := s.selected(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	list := metrics.Aggregate(ds).BySession
	// Most recent first; undated sessions last.
	slices.SortStableFunc(list, func(a, b metrics.Session) int { return cmp.Compare(b.Last, a.Last) })
	p, from, to, err := paginate(q.Get, len(list), 25, 100)
	if err != nil {
		return nil, err
	}
	return map[string]any{"query": sc.echo(), "pagination": p, "sessions": list[from:to]}, nil
}
