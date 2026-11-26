package metrics

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// DefaultMinSample is the smallest number of accepted tasks per cohort for a
// comparison to be offered. It is a reading aid, not a significance test.
const DefaultMinSample = 5

// Warning codes.
const (
	WarnMixedComplexity   = "mixed_complexity"
	WarnUnknownComplexity = "unknown_complexity"
	WarnScopeChange       = "scope_change"
	WarnSmallSample       = "small_sample"
	WarnNoStratum         = "no_comparable_stratum"
	WarnIncompleteUsage   = "incomplete_usage"
	WarnIncompleteTime    = "incomplete_time"
)

// Warning explains why a reading is limited.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Interval is a ratio with its 95% Wilson interval; nil without denominator.
type Interval struct {
	Ratio
	Low  *float64 `json:"low"`
	High *float64 `json:"high"`
}

// Spread describes the observed values: N of them, median and range.
type Spread struct {
	N      int    `json:"n"`
	Median *int64 `json:"median"`
	Min    *int64 `json:"min"`
	Max    *int64 `json:"max"`
}

// TokenMean is the mean over the accepted tasks that have the value.
type TokenMean struct {
	N    int      `json:"n"`
	Mean *float64 `json:"mean"`
	Min  *int64   `json:"min"`
	Max  *int64   `json:"max"`
}

// CompareRow is one cohort inside one complexity stratum.
type CompareRow struct {
	Complexity   string    `json:"complexity"`
	Key          string    `json:"key"`
	Tasks        int       `json:"tasks"`
	Accepted     int       `json:"accepted"`
	WithUsage    int       `json:"accepted_with_usage"`
	FirstTry     Interval  `json:"first_attempt_acceptance"`
	Rework       Interval  `json:"rework"`
	LeadMS       Spread    `json:"lead_ms"`
	CycleMS      Spread    `json:"cycle_ms"`
	InputTokens  TokenMean `json:"input_tokens_per_accept"`
	OutputTokens TokenMean `json:"output_tokens_per_accept"`
	SmallSample  bool      `json:"small_sample"`
}

// Comparison is always stratified by complexity: cohorts are only comparable
// inside a stratum listed in Comparable.
type Comparison struct {
	By            string       `json:"by"`
	MinSample     int          `json:"min_sample"`
	Tasks         int          `json:"tasks"`
	ExcludedScope int          `json:"excluded_scope_change"`
	Rows          []CompareRow `json:"rows"`
	Comparable    []string     `json:"comparable_strata"`
	Warnings      []Warning    `json:"warnings"`
}

// cohortKey returns the grouping function of a dimension.
func cohortKey(by string) (func(Task) string, error) {
	switch by {
	case "strategy":
		return func(t Task) string { return t.Strategy }, nil
	case "model":
		return workerModels, nil
	case "complexity":
		return func(t Task) string { return t.Complexity }, nil
	}
	return nil, fmt.Errorf("unknown dimension %q (strategy, model, complexity)", by)
}

func workerModels(t Task) string {
	var models []string
	for _, a := range t.Attempts {
		if a.Model != "" && !slices.Contains(models, a.Model) {
			models = append(models, a.Model)
		}
	}
	slices.Sort(models)
	return cmp.Or(strings.Join(models, "+"), "unknown")
}

// wilson is the 95% score interval, which stays sane for small samples.
func wilson(r Ratio) Interval {
	out := Interval{Ratio: r}
	if r.Of == 0 {
		return out
	}
	const z = 1.959963984540054
	n, p := float64(r.Of), float64(r.Count)/float64(r.Of)
	d := 1 + z*z/n
	center, half := (p+z*z/(2*n))/d, z*math.Sqrt(p*(1-p)/n+z*z/(4*n*n))/d
	low, high := max(0, center-half), min(1, center+half)
	out.Low, out.High = &low, &high
	return out
}

func spread(values []int64) Spread {
	s := Spread{N: len(values)}
	if s.N == 0 {
		return s
	}
	v := slices.Sorted(slices.Values(values))
	median := v[(s.N+1)/2-1] // nearest rank, as the P50 elsewhere
	s.Median, s.Min, s.Max = &median, &v[0], &v[s.N-1]
	return s
}

func tokenMean(values []int64) TokenMean {
	s := spread(values)
	out := TokenMean{N: s.N, Min: s.Min, Max: s.Max}
	if s.N > 0 {
		var sum float64
		for _, v := range values {
			sum += float64(v)
		}
		mean := sum / float64(s.N)
		out.Mean = &mean
	}
	return out
}

// Compare groups the tasks by the dimension inside each complexity. Tasks with
// a declared scope change are left out and counted. minSample <= 0 means the
// default.
func Compare(tasks []Task, by string, minSample int) (Comparison, error) {
	key, err := cohortKey(by)
	if err != nil {
		return Comparison{}, err
	}
	if minSample <= 0 {
		minSample = DefaultMinSample
	}
	c := Comparison{By: by, MinSample: minSample, Rows: []CompareRow{}, Comparable: []string{}, Warnings: []Warning{}}
	type values struct {
		row                               CompareRow
		lead, cycle, input, output        []int64
		firstTry, tried, reworked, worked int
	}
	m := map[[2]string]*values{}
	for _, t := range tasks {
		if t.ScopeChanged {
			c.ExcludedScope++
			continue
		}
		c.Tasks++
		k := [2]string{t.Complexity, key(t)}
		v := m[k]
		if v == nil {
			v = &values{row: CompareRow{Complexity: k[0], Key: k[1]}}
			m[k] = v
		}
		v.row.Tasks++
		if len(t.Attempts) > 0 {
			v.worked++
			if t.Reworked {
				v.reworked++
			}
		}
		if !t.InCohort {
			continue
		}
		v.row.Accepted++
		if t.LeadMS != nil {
			v.lead = append(v.lead, *t.LeadMS)
		}
		if t.CycleMS != nil {
			v.cycle = append(v.cycle, *t.CycleMS)
		}
		if len(t.Attempts) > 0 {
			v.tried++
			if len(t.Attempts) == 1 && t.Reopens == 0 {
				v.firstTry++
			}
		}
		if t.Tokens.Samples > 0 {
			v.row.WithUsage++
			if t.Tokens.InputTotal != nil {
				v.input = append(v.input, *t.Tokens.InputTotal)
			}
			if t.Tokens.OutputTotal != nil {
				v.output = append(v.output, *t.Tokens.OutputTotal)
			}
		}
	}

	strata := map[string][]CompareRow{}
	var small, noUsage, noTime bool
	for _, k := range slices.SortedFunc(maps.Keys(m), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) }) {
		v := m[k]
		r := v.row
		r.FirstTry, r.Rework = wilson(ratio(v.firstTry, v.tried)), wilson(ratio(v.reworked, v.worked))
		r.LeadMS, r.CycleMS = spread(v.lead), spread(v.cycle)
		r.InputTokens, r.OutputTokens = tokenMean(v.input), tokenMean(v.output)
		r.SmallSample = r.Accepted < minSample
		small = small || r.SmallSample
		noUsage = noUsage || r.WithUsage < r.Accepted
		noTime = noTime || r.CycleMS.N < r.Accepted
		c.Rows = append(c.Rows, r)
		strata[r.Complexity] = append(strata[r.Complexity], r)
	}

	warn := func(code, message string) { c.Warnings = append(c.Warnings, Warning{code, message}) }
	if by != "complexity" {
		for _, name := range slices.Sorted(maps.Keys(strata)) {
			enough := 0
			for _, r := range strata[name] {
				if !r.SmallSample {
					enough++
				}
			}
			if name != "unknown" && enough >= 2 {
				c.Comparable = append(c.Comparable, name)
			}
		}
		if len(strata["unknown"]) > 0 {
			warn(WarnUnknownComplexity, "há fichas sem complexidade declarada; elas não são comparáveis")
		}
		if len(strata) > 1 {
			warn(WarnMixedComplexity, "há mais de uma complexidade: compare somente linhas da mesma complexidade")
		}
	} else if len(c.Rows) > 1 {
		warn(WarnMixedComplexity, "complexidades diferentes são tarefas diferentes: a tabela descreve, não compara desempenho")
	}
	if c.ExcludedScope > 0 {
		warn(WarnScopeChange, fmt.Sprintf("%d ficha(s) com mudança de escopo declarada ficaram fora da comparação", c.ExcludedScope))
	}
	if small {
		warn(WarnSmallSample, fmt.Sprintf("há coortes com menos de %d entregas aceitas: amostra insuficiente para concluir", minSample))
	}
	if noUsage {
		warn(WarnIncompleteUsage, "há aceitas sem uso atribuído: tokens por entrega cobrem só parte da coorte")
	}
	if noTime {
		warn(WarnIncompleteTime, "há aceitas sem cycle time observado")
	}
	if by != "complexity" && len(c.Comparable) == 0 {
		warn(WarnNoStratum, "nenhuma complexidade tem duas coortes com amostra suficiente: nada a comparar")
	}
	return c, nil
}

// PreviousWindow is the window of the same number of calendar days just before
// a bounded one; ok is false for open windows.
func PreviousWindow(w Window, loc *time.Location) (Window, bool) {
	if w.From.IsZero() || w.To.IsZero() || !w.From.Before(w.To) {
		return Window{}, false
	}
	days := int(math.Round(w.To.Sub(w.From).Hours() / 24))
	return Window{From: w.From.In(loc).AddDate(0, 0, -days).UTC(), To: w.From}, true
}

// PeriodSide summarizes one period.
type PeriodSide struct {
	From          string `json:"from_utc"`
	To            string `json:"to_utc_exclusive"`
	Events        int    `json:"events"`
	Sessions      int    `json:"sessions"`
	SessionsUsage int    `json:"sessions_with_usage"`
	Tokens        Tokens `json:"tokens"`
	Tasks         int    `json:"instrumented_tasks"`
	Accepted      int    `json:"accepted"`
	Rework        Ratio  `json:"rework"`
	CycleP50      *int64 `json:"cycle_p50_ms"`
	InputPerTask  *int64 `json:"input_tokens_per_accept"`
	AcceptedUsage int    `json:"accepted_with_usage"`
}

// PeriodComparison places two periods side by side, with what differs in them.
type PeriodComparison struct {
	Current  PeriodSide `json:"current"`
	Previous PeriodSide `json:"previous"`
	Warnings []Warning  `json:"warnings"`
}

func side(ds *Dataset, tasks TaskReport) (PeriodSide, []string, []string) {
	rep := Aggregate(ds)
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	s := PeriodSide{From: stamp(ds.Filter.Window.From), To: stamp(ds.Filter.Window.To), Events: rep.Totals.Events,
		Sessions: rep.Totals.Sessions, Tokens: rep.Totals.Tokens, Tasks: tasks.Summary.Instrumented,
		Accepted: tasks.Summary.Accepted, Rework: tasks.Summary.Rework, CycleP50: tasks.Summary.Cycle.P50,
		AcceptedUsage: tasks.Summary.TokensPerAccept.AcceptedWithUsage}
	if v := tasks.Summary.TokensPerAccept.InputTotal; v != nil {
		n := int64(math.Round(*v))
		s.InputPerTask = &n
	}
	for _, x := range rep.BySession {
		if x.Tokens.Samples > 0 {
			s.SessionsUsage++
		}
	}
	var sources, models []string
	for _, x := range rep.Coverage {
		if x.Available {
			sources = append(sources, x.Provider+"/"+x.Account)
		}
	}
	for _, g := range rep.ByModel {
		if g.Key != "unknown" {
			models = append(models, g.Key)
		}
	}
	return s, sources, models
}

// ComparePeriods compares two selections with bounded windows. now marks a
// period that has not ended.
func ComparePeriods(current, previous *Dataset, currentTasks, previousTasks TaskReport, now time.Time) PeriodComparison {
	a, sourcesA, modelsA := side(current, currentTasks)
	b, sourcesB, modelsB := side(previous, previousTasks)
	c := PeriodComparison{Current: a, Previous: b, Warnings: []Warning{}}
	warn := func(code, message string) { c.Warnings = append(c.Warnings, Warning{code, message}) }
	if a.Events == 0 || b.Events == 0 {
		warn("missing_period", "um dos períodos não tem dados importados: isso é ausência, não atividade zero")
	}
	if current.Filter.Window.To.After(now) {
		warn("partial_period", "o período atual ainda não terminou")
	}
	if !slices.Equal(sourcesA, sourcesB) {
		warn("different_sources", "as fontes com dados diferem entre os períodos: totais não são comparáveis")
	}
	if !slices.Equal(modelsA, modelsB) {
		warn("different_models", "os modelos observados diferem entre os períodos")
	}
	if a.SessionsUsage < a.Sessions || b.SessionsUsage < b.Sessions {
		warn(WarnIncompleteUsage, "há sessões sem amostra de uso: tokens são limite inferior")
	}
	if a.Accepted == 0 || b.Accepted == 0 {
		warn("no_deliveries", "sem entrega aceita instrumentada nos dois períodos: consumo bruto não mede produtividade")
	} else {
		warn("task_mix", "totais por período não controlam complexidade; use a comparação por coorte")
	}
	return c
}
