package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
	_ "time/tzdata" // timezones without a system database

	"agentops/internal/config"
	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
)

const (
	defaultPeriod   = "7d"
	defaultTimezone = "America/Sao_Paulo"
	maxCached       = 6
)

// params are the filters shared by every view.
type params struct {
	Project  string `json:"project"`
	Period   string `json:"period"`
	From     string `json:"from"`
	To       string `json:"to"`
	Timezone string `json:"timezone"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Model    string `json:"model"`
	Agent    string `json:"agent"`
}

func queryParams(get func(string) string) params {
	return params{Project: get("project"), Period: get("period"), From: get("from"), To: get("to"),
		Timezone: get("timezone"), Provider: get("provider"), Account: get("account"), Model: get("model"), Agent: get("agent")}
}

// scope is the resolved form of params.
type scope struct {
	params
	project config.Project
	filter  metrics.Filter
	label   string
}

// echo states what a response covers.
func (sc scope) echo() map[string]any {
	stamp := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.UTC().Format(time.RFC3339)
	}
	return map[string]any{"project": sc.project.Slug, "period": sc.label, "timezone": sc.filter.Location.String(),
		"from_utc": stamp(sc.filter.Window.From), "to_utc_exclusive": stamp(sc.filter.Window.To),
		"provider": sc.Provider, "account": sc.Account, "model": sc.Model, "agent": sc.Agent}
}

func (s *server) project(slug string) (config.Project, error) {
	if slug == "" && len(s.Config.Projects) > 0 {
		return s.Config.Projects[0], nil
	}
	i := slices.IndexFunc(s.Config.Projects, func(p config.Project) bool { return p.Slug == slug })
	if i < 0 {
		return config.Project{}, notFound("projeto não configurado")
	}
	return s.Config.Projects[i], nil
}

func (s *server) resolve(p params) (scope, error) {
	sc := scope{params: p}
	var err error
	if sc.project, err = s.project(p.Project); err != nil {
		return sc, err
	}
	sc.Project = sc.project.Slug
	loc, err := time.LoadLocation(cmp.Or(p.Timezone, defaultTimezone))
	if err != nil {
		return sc, badRequest("timezone inválido")
	}
	period := p.Period
	if p.From != "" || p.To != "" {
		sc.label = p.From + "_" + p.To
	} else {
		period = cmp.Or(period, defaultPeriod)
		sc.label = period
	}
	window, err := metrics.ResolvePeriod(period, p.From, p.To, s.Now(), loc)
	if err != nil {
		return sc, badRequest(err.Error())
	}
	sc.filter = metrics.Filter{Project: sc.project.Slug, Sources: sc.project.Sources, Provider: p.Provider,
		Account: p.Account, Window: window, Location: loc}
	return sc, nil
}

// cache keeps loaded selections until the database changes: a full history
// takes seconds to read.
type cache struct {
	mu       sync.Mutex
	version  int64
	datasets map[string]*metrics.Dataset
	contexts map[string]*ctxdiag.Diagnosis
}

func (s *server) dataVersion(ctx context.Context) (int64, error) {
	var v int64
	err := s.DB.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&v)
	return v, err
}

// refresh drops stale entries; the caller holds the lock.
func (s *server) refresh(ctx context.Context) error {
	v, err := s.dataVersion(ctx)
	if err != nil {
		return err
	}
	c := &s.cache
	if c.datasets == nil || v != c.version || len(c.datasets) >= maxCached || len(c.contexts) >= maxCached {
		c.version, c.datasets, c.contexts = v, map[string]*metrics.Dataset{}, map[string]*ctxdiag.Diagnosis{}
	}
	return nil
}

func filterKey(f metrics.Filter) string {
	return fmt.Sprintf("%q %q %q %q %d %d %s", f.Project, f.Provider, f.Account, f.Session,
		stampKey(f.Window.From), stampKey(f.Window.To), f.Location)
}

func stampKey(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// load returns a scrubbed selection shared between requests: do not modify it.
func (s *server) load(ctx context.Context, f metrics.Filter) (*metrics.Dataset, error) {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if err := s.refresh(ctx); err != nil {
		return nil, err
	}
	key := filterKey(f)
	if ds := s.cache.datasets[key]; ds != nil {
		return ds, nil
	}
	ds, err := metrics.Load(ctx, s.DB, f)
	if err != nil {
		return nil, err
	}
	for i := range ds.Rows {
		s.scrub(&ds.Rows[i])
	}
	s.cache.datasets[key] = ds
	return ds, nil
}

// scrub applies the current redaction rules to every free field, as the export
// does, so that data stored before a rule existed does not leave unchecked.
func (s *server) scrub(r *metrics.Row) {
	for _, f := range []*string{&r.Agent, &r.Model, &r.ReasoningEffort, &r.Status} {
		*f = s.san.String(*f)
	}
	for _, f := range []*string{&r.SourceVersion, &r.SourceSessionID, &r.TaskID, &r.AttemptID, &r.CorrelationID, &r.ParentID} {
		if s.san.HasSecret(*f) {
			*f = "[REDACTED:identifier]"
		}
	}
	if r.Metadata != nil {
		clean := map[string]any{}
		for k, v := range r.Metadata {
			clean[s.san.String(k)] = s.san.Field(k, v)
		}
		r.Metadata = clean
	}
}

// matches applies the model and agent filters, with the same keys the
// aggregations group by. Events without the field fall under the placeholder.
func (p params) matches(r *metrics.Row) bool {
	return (p.Model == "" || cmp.Or(r.Model, "unknown") == p.Model) &&
		(p.Agent == "" || cmp.Or(r.Agent, "unattributed") == p.Agent)
}

// selected loads the selection of a scope.
func (s *server) selected(ctx context.Context, sc scope) (*metrics.Dataset, error) {
	ds, err := s.load(ctx, sc.filter)
	if err != nil || (sc.Model == "" && sc.Agent == "") {
		return ds, err
	}
	part := *ds
	part.Rows = nil
	for i := range ds.Rows {
		if sc.matches(&ds.Rows[i]) {
			part.Rows = append(part.Rows, ds.Rows[i])
		}
	}
	return &part, nil
}

// tasks correlates the selection against the whole history, as the export does.
func (s *server) tasks(ctx context.Context, sc scope, selected *metrics.Dataset) (metrics.TaskReport, error) {
	f := sc.filter
	f.Window = metrics.Window{}
	history, err := s.load(ctx, f)
	if err != nil {
		return metrics.TaskReport{}, err
	}
	return metrics.AnalyzeTasks(history.Rows, selected.Rows, f.Location), nil
}

type page struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}

// paginate reads page and page_size and returns the bounds within total.
func paginate(get func(string) string, total, size, maxSize int) (page, int, int, error) {
	p := page{Page: 1, PageSize: size, Total: total}
	for name, target := range map[string]*int{"page": &p.Page, "page_size": &p.PageSize} {
		if v := get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1_000_000 {
				return p, 0, 0, badRequest(name + " inválido")
			}
			*target = n
		}
	}
	p.PageSize = min(p.PageSize, maxSize)
	from := min((p.Page-1)*p.PageSize, total)
	return p, from, min(from+p.PageSize, total), nil
}
