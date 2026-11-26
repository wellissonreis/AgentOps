package httpapi

import (
	"cmp"
	"net/http"
	"strconv"
	"strings"

	"agentops/internal/metrics"
	"agentops/internal/metrics/alerts"
	ctxdiag "agentops/internal/metrics/context"
)

// compare returns cohorts of the selection stratified by complexity and, for a
// bounded period, the same period before it.
func (s *server) compare(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	sc, err := s.resolve(queryParams(q.Get))
	if err != nil {
		return nil, err
	}
	minSample := metrics.DefaultMinSample
	if v := q.Get("min_n"); v != "" {
		if minSample, err = strconv.Atoi(v); err != nil || minSample < 1 || minSample > 1000 {
			return nil, badRequest("min_n inválido")
		}
	}
	ds, err := s.selected(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	t, err := s.tasks(r.Context(), sc, ds)
	if err != nil {
		return nil, err
	}
	cohorts, err := metrics.Compare(t.Tasks, cmp.Or(q.Get("by"), "strategy"), minSample)
	if err != nil {
		return nil, badRequest("by inválido (strategy, model ou complexity)")
	}
	var periods *metrics.PeriodComparison
	if window, ok := metrics.PreviousWindow(sc.filter.Window, sc.filter.Location); ok {
		before := sc
		before.filter.Window = window
		prev, err := s.selected(r.Context(), before)
		if err != nil {
			return nil, err
		}
		prevTasks, err := s.tasks(r.Context(), before, prev)
		if err != nil {
			return nil, err
		}
		p := metrics.ComparePeriods(ds, prev, t, prevTasks, s.Now())
		periods = &p
	}
	return map[string]any{"query": sc.echo(), "cohorts": cohorts, "periods": periods,
		"coverage": t.Correlation,
		"note":     "correlação não é causalidade; intervalos de 95% (Wilson) para proporções, mediana e faixa para tempos e tokens"}, nil
}

// storedSources counts every provider/account stored for the project in the
// window, including those outside the allowlist. Only labels and counts leave.
func (s *server) storedSources(r *http.Request, sc scope) ([]alerts.SourceCount, error) {
	where, args := []string{`p.slug=?`}, []any{sc.project.Slug}
	// The layout of the stored timestamps.
	const layout = "2006-01-02T15:04:05.000000000Z"
	if w := sc.filter.Window; w.Bounded() {
		where = append(where, `e.ts IS NOT NULL`)
		if !w.From.IsZero() {
			where, args = append(where, `e.ts >= ?`), append(args, w.From.UTC().Format(layout))
		}
		if !w.To.IsZero() {
			where, args = append(where, `e.ts < ?`), append(args, w.To.UTC().Format(layout))
		}
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT e.provider, e.account, COUNT(*) FROM events e
		JOIN projects p ON p.id=e.project_id WHERE `+strings.Join(where, " AND ")+` GROUP BY 1, 2 ORDER BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []alerts.SourceCount
	for rows.Next() {
		var c alerts.SourceCount
		if err := rows.Scan(&c.Provider, &c.Account, &c.Events); err != nil {
			return nil, err
		}
		c.Provider, c.Account = s.san.String(c.Provider), s.san.String(c.Account)
		out = append(out, c)
	}
	return out, rows.Err()
}

// alerts evaluates the rules over the selection. Nothing is sent or stored.
// The account rule ignores the provider, account, model and agent filters.
func (s *server) alerts(_ http.ResponseWriter, r *http.Request) (any, error) {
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
	// Tool inputs are read for their hashes and read paths, never returned.
	events, err := ctxdiag.Load(r.Context(), s.DB, sc.filter)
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
	stored, err := s.storedSources(r, sc)
	if err != nil {
		return nil, err
	}
	var expected []string
	for _, src := range sc.project.Sources {
		expected = append(expected, src.Provider+"/"+src.Account)
	}
	rep := alerts.Evaluate(alerts.Input{Events: kept, Tasks: t.Tasks, Accounts: stored, Expected: expected}, s.Alerts)
	// Read paths come from content: apply the current rules.
	for i := range rep.Rules {
		for j := range rep.Rules[i].Alerts {
			a := &rep.Rules[i].Alerts[j]
			a.Subject, a.Evidence = s.san.String(a.Subject), s.san.String(a.Evidence)
		}
	}
	return map[string]any{"query": sc.echo(), "events": len(kept), "alerts": rep}, nil
}
