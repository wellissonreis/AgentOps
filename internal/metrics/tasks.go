package metrics

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// Phase is the time of one phase. WallMS is the union of its intervals, so that
// overlaps do not inflate it; SumMS adds them. Both are nil without a complete
// interval.
type Phase struct {
	WallMS     *int64 `json:"wall_ms"`
	SumMS      *int64 `json:"sum_ms"`
	Intervals  int    `json:"intervals"`
	Incomplete int    `json:"incomplete"`
}

// Attempt is one worker attempt of a task.
type Attempt struct {
	ID      string `json:"attempt_id"`
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
	First   string `json:"first_ts,omitempty"`
	Last    string `json:"last_ts,omitempty"`
	Outcome string `json:"outcome,omitempty"` // last completed, blocked or failed
	Cause   string `json:"declared_cause,omitempty"`
}

// Step is one explicit event of a task timeline.
type Step struct {
	EventID   string `json:"event_id"`
	Timestamp string `json:"ts,omitempty"`
	Kind      string `json:"kind"`
	Status    string `json:"status,omitempty"`
	AttemptID string `json:"attempt_id,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Quality   string `json:"quality"`
	Outside   bool   `json:"outside_selection,omitempty"`
}

// Task is the reconstruction of one instrumented task.
type Task struct {
	ID             string           `json:"task_id"`
	State          string           `json:"state"` // accepted, reopened, failed or open
	Complexity     string           `json:"complexity"`
	Strategy       string           `json:"strategy"`
	CreatedAt      string           `json:"created_at,omitempty"`
	FirstStartedAt string           `json:"first_started_at,omitempty"`
	AcceptedAt     string           `json:"accepted_at,omitempty"`
	InCohort       bool             `json:"accepted_in_selection"`
	LeadMS         *int64           `json:"lead_ms"`
	CycleMS        *int64           `json:"cycle_ms"`
	WallMS         *int64           `json:"instrumented_wall_ms"`
	Phases         map[string]Phase `json:"phases"`
	Attempts       []Attempt        `json:"attempts"`
	Reopens        int              `json:"reopens"`
	Reworked       bool             `json:"reworked"`
	ReworkCause    string           `json:"rework_cause,omitempty"` // declared: scope, error, mixed or unknown
	ScopeChanged   bool             `json:"declared_scope_change"`
	Validations    map[string]int   `json:"validations"`
	Interventions  int              `json:"human_interventions"`
	Dispatches     int              `json:"dispatches"`
	Briefings      int              `json:"briefings"`
	Handoffs       int              `json:"handoffs"`
	HumanMessages  int              `json:"user_messages"`
	AgentMessages  int              `json:"agent_messages"`
	ToolCalls      int              `json:"tool_calls"`
	ReportBytes    int64            `json:"report_bytes"`
	UnverifiedTime int              `json:"events_with_unverified_time"`
	Tokens         Tokens           `json:"tokens"`
	Timeline       []Step           `json:"timeline"`
}

// Percentiles uses the nearest rank method over N observed values.
type Percentiles struct {
	N   int    `json:"n"`
	P50 *int64 `json:"p50_ms"`
	P95 *int64 `json:"p95_ms"`
}

// Ratio keeps its denominator; Rate is nil without one.
type Ratio struct {
	Count int      `json:"count"`
	Of    int      `json:"of"`
	Rate  *float64 `json:"rate"`
}

// Parallelism describes the overlap of complete execution intervals. It is not
// a measure of working time.
type Parallelism struct {
	MaxConcurrent int    `json:"max_concurrent"`
	WallMS        *int64 `json:"wall_ms"`
	SumMS         *int64 `json:"sum_ms"`
	OverlapMS     *int64 `json:"overlap_ms"`
	Intervals     int    `json:"intervals"`
	Incomplete    int    `json:"incomplete"`
}

// PerAccept divides the tokens attributed to the accepted cohort by the number
// of cohort tasks that have attributed usage.
type PerAccept struct {
	Accepted          int      `json:"accepted"`
	AcceptedWithUsage int      `json:"accepted_with_usage"`
	InputTotal        *float64 `json:"input_total"`
	OutputTotal       *float64 `json:"output_total"`
}

// Cohort compares tasks sharing a declared property.
type Cohort struct {
	Key      string      `json:"key"`
	Tasks    int         `json:"tasks"`
	Accepted int         `json:"accepted"`
	FirstTry Ratio       `json:"first_attempt_acceptance"`
	Lead     Percentiles `json:"lead"`
	Cycle    Percentiles `json:"cycle"`
}

// TaskSummary aggregates the tasks of a selection.
type TaskSummary struct {
	Instrumented       int                    `json:"instrumented_tasks"`
	Accepted           int                    `json:"accepted"`
	Lead               Percentiles            `json:"lead"`
	Cycle              Percentiles            `json:"cycle"`
	Phases             map[string]Percentiles `json:"phase_wall_per_task"`
	FirstTry           Ratio                  `json:"first_attempt_acceptance"`
	Rework             Ratio                  `json:"rework"`
	ReworkCauses       map[string]int         `json:"rework_by_declared_cause"`
	Parallelism        Parallelism            `json:"parallelism"`
	TokensPerAccept    PerAccept              `json:"tokens_per_accept"`
	AttributedTokens   Tokens                 `json:"attributed_tokens"`
	UnattributedTokens Tokens                 `json:"unattributed_tokens"`
	Interventions      int                    `json:"human_interventions"`
	ByComplexity       []Cohort               `json:"by_complexity"`
	ByStrategy         []Cohort               `json:"by_strategy"`
	ByModel            []Cohort               `json:"by_worker_model"`
}

// TaskDay allows comparing local calendar days.
type TaskDay struct {
	Day                string `json:"day"`
	Accepted           int    `json:"accept_events"`
	Reopened           int    `json:"reopen_events"`
	Failed             int    `json:"fail_events"`
	Interventions      int    `json:"human_interventions"`
	ValidationsPassed  int    `json:"validations_passed"`
	ValidationsFailed  int    `json:"validations_not_passed"`
	AttributedTokens   Tokens `json:"attributed_tokens"`
	UnattributedTokens Tokens `json:"unattributed_tokens"`
}

// CorrelationCoverage states how much of the selection could be attributed.
type CorrelationCoverage struct {
	Events          int            `json:"events"`
	Explicit        int            `json:"explicit"`
	BySession       int            `json:"by_session_interval"`
	Unattributed    int            `json:"unattributed"`
	Reasons         map[string]int `json:"unattributed_reasons"`
	UsageSamples    int            `json:"usage_samples"`
	UsageAttributed int            `json:"usage_samples_attributed"`
	Sessions        int            `json:"sessions"`
	LinkedSessions  int            `json:"sessions_linked_to_a_task"`
}

// TaskReport holds the task metrics of a selection. Links is keyed by event id
// and covers the whole history.
type TaskReport struct {
	Available   bool                `json:"available"`
	Summary     TaskSummary         `json:"summary"`
	Tasks       []Task              `json:"tasks"`
	Days        []TaskDay           `json:"days"`
	Correlation CorrelationCoverage `json:"correlation"`
	Links       map[string]Link     `json:"-"`
}

// TaskDefinitions documents the task metrics.
var TaskDefinitions = map[string]string{
	"correlation":              "task_id registrado no evento, ou sessão citada por worker.started/completed/blocked/failed dentro do intervalo da tentativa; ambíguo = não atribuído; sem inferência por horário, texto, modelo ou agente",
	"scope":                    "fichas com evento no recorte; linha do tempo, fases e tokens da ficha consideram todo o histórico dela",
	"lead_ms":                  "último aceite menos task.created; null se faltar um deles",
	"cycle_ms":                 "último aceite menos o primeiro worker.started (dispatched não conta); null se faltar um deles",
	"phases":                   "pares completos; wall_ms é a união dos intervalos, sum_ms a soma; waiting = dispatched→started e blocked→started; incompletos são só contados",
	"percentiles":              "nearest rank sobre os n valores observados",
	"cohort":                   "aceitas = estado final accepted com o aceite dentro do recorte",
	"first_attempt_acceptance": "aceitas com exatamente uma tentativa e sem reabertura / aceitas com tentativa observada",
	"rework":                   "fichas reabertas ou com mais de uma tentativa / fichas com tentativa observada; causa só quando declarada (cause=scope|error)",
	"tokens_per_accept":        "tokens atribuídos às aceitas / aceitas com uso atribuído; null sem entrega aceita ou sem uso",
	"parallelism":              "sobreposição de intervalos de execução completos; não é tempo de trabalho",
	"unverified_time":          "eventos manuais sem --time: o horário é o do registro",
}

func millis(d time.Duration) *int64 {
	v := d.Milliseconds()
	return &v
}

func between(from, to string) *int64 {
	a, errA := time.Parse(time.RFC3339Nano, from)
	b, errB := time.Parse(time.RFC3339Nano, to)
	if errA != nil || errB != nil || b.Before(a) {
		return nil
	}
	return millis(b.Sub(a))
}

func percentiles(values []int64) Percentiles {
	p := Percentiles{N: len(values)}
	if p.N == 0 {
		return p
	}
	values = slices.Sorted(slices.Values(values))
	rank := func(percent int) *int64 { v := values[(percent*p.N+99)/100-1]; return &v }
	p.P50, p.P95 = rank(50), rank(95)
	return p
}

func ratio(count, of int) Ratio {
	r := Ratio{Count: count, Of: of}
	if of > 0 {
		v := float64(count) / float64(of)
		r.Rate = &v
	}
	return r
}

func phaseOf(p *phaseSpans) Phase {
	out := Phase{Intervals: len(p.closed), Incomplete: p.incomplete}
	if len(p.closed) == 0 {
		return out
	}
	wall, _ := union(p.closed, 1)
	var sum time.Duration
	for _, s := range p.closed {
		sum += s.end.Sub(s.start)
	}
	out.WallMS, out.SumMS = millis(wall), millis(sum)
	return out
}

// byTime orders events by timestamp, undated last, keeping ties stable.
func byTime(a, b *Row) int {
	ta, okA := at(a)
	tb, okB := at(b)
	switch {
	case okA && okB:
		return ta.Compare(tb)
	case okA:
		return -1
	case okB:
		return 1
	}
	return 0
}

func lifecycle(kind string) bool {
	return !strings.HasPrefix(kind, "message.") && !strings.HasPrefix(kind, "tool.") && kind != "usage.reported"
}

// AnalyzeTasks correlates the whole history and reports the tasks that have an
// event among the selected rows.
func AnalyzeTasks(history, selected []Row, loc *time.Location) TaskReport {
	if loc == nil {
		loc = time.UTC
	}
	rep := TaskReport{Tasks: []Task{}, Days: []TaskDay{}, Links: map[string]Link{},
		Correlation: CorrelationCoverage{Reasons: map[string]int{}}}

	explicit := map[string][]*Row{}
	for i := range history {
		if r := &history[i]; r.TaskID != "" {
			explicit[r.TaskID] = append(explicit[r.TaskID], r)
		}
	}
	works := map[string]work{}
	sessions := map[string][]assignment{}
	for _, id := range slices.Sorted(maps.Keys(explicit)) {
		slices.SortStableFunc(explicit[id], byTime)
		w := intervals(id, explicit[id])
		works[id] = w
		for s, a := range w.sessions {
			sessions[s] = append(sessions[s], a...)
		}
	}
	attributed := map[string][]*Row{}
	for i := range history {
		r := &history[i]
		l := attribute(r, sessions)
		rep.Links[r.EventID] = l
		if l.Task != "" {
			attributed[l.Task] = append(attributed[l.Task], r)
		}
	}

	// Coverage and days describe the selection only.
	inSelection, included := map[string]bool{}, map[string]bool{}
	days := map[string]*TaskDay{}
	seen, linked := map[string]bool{}, map[string]bool{}
	c := &rep.Correlation
	s := &rep.Summary
	for i := range selected {
		r := &selected[i]
		inSelection[r.EventID] = true
		l := rep.Links[r.EventID]
		c.Events++
		switch l.Evidence {
		case ByExplicit:
			c.Explicit++
		case BySession:
			c.BySession++
		default:
			c.Unattributed++
			c.Reasons[l.Reason]++
		}
		if l.Task != "" {
			included[l.Task] = true
		}
		if r.SessionID != "" {
			seen[r.SessionID] = true
			if l.Task != "" {
				linked[r.SessionID] = true
			}
		}
		key := Day(r.Timestamp, loc)
		d := days[key]
		if d == nil {
			d = &TaskDay{Day: key}
			days[key] = d
		}
		switch r.Kind {
		case "task.accepted":
			d.Accepted++
		case "task.reopened":
			d.Reopened++
		case "task.failed":
			d.Failed++
		case "human.intervention":
			d.Interventions++
			s.Interventions++
		case "validation.completed":
			if r.Status == "passed" {
				d.ValidationsPassed++
			} else {
				d.ValidationsFailed++
			}
		}
		if r.Usage != nil && r.Usage.SampleKind == "delta" {
			c.UsageSamples++
			if l.Task != "" {
				c.UsageAttributed++
				s.AttributedTokens.add(r.Usage)
				d.AttributedTokens.add(r.Usage)
			} else {
				s.UnattributedTokens.add(r.Usage)
				d.UnattributedTokens.add(r.Usage)
			}
		}
	}
	c.Sessions, c.LinkedSessions = len(seen), len(linked)
	for _, k := range slices.Sorted(maps.Keys(days)) {
		rep.Days = append(rep.Days, *days[k])
	}

	for _, id := range slices.Sorted(maps.Keys(included)) {
		rep.Tasks = append(rep.Tasks, buildTask(id, explicit[id], attributed[id], works[id], inSelection))
	}
	rep.Available = len(rep.Tasks) > 0
	summarize(s, rep.Tasks, works)
	return rep
}

func buildTask(id string, explicit, attributed []*Row, w work, inSelection map[string]bool) Task {
	t := Task{ID: id, State: "open", Complexity: "unknown", Strategy: "unknown", Phases: map[string]Phase{},
		Attempts: []Attempt{}, Validations: map[string]int{}, Timeline: []Step{}}
	attempts := map[string]*Attempt{}
	var order []string
	causes := map[string]bool{} // declared on reopenings
	byAttempt := map[string]map[string]bool{}
	accepted := ""
	for _, e := range explicit {
		t.Timeline = append(t.Timeline, Step{e.EventID, e.Timestamp, e.Kind, e.Status, e.AttemptID, e.Agent, e.Quality,
			!inSelection[e.EventID]})
		if e.Quality == "unknown" && lifecycle(e.Kind) {
			t.UnverifiedTime++
		}
		if v, ok := e.Metadata["complexity"].(string); ok {
			t.Complexity = v
		}
		if v, ok := e.Metadata["strategy"].(string); ok {
			t.Strategy = v
		}
		cause, _ := e.Metadata["cause"].(string)
		if cause == "scope" {
			t.ScopeChanged = true
		}
		if v, ok := e.Metadata["report_bytes"].(float64); ok {
			t.ReportBytes += int64(v)
		}
		if verb, ok := strings.CutPrefix(e.Kind, "worker."); ok {
			a := attempts[e.AttemptID]
			if a == nil {
				a = &Attempt{ID: e.AttemptID, First: e.Timestamp}
				attempts[e.AttemptID], order = a, append(order, e.AttemptID)
				byAttempt[e.AttemptID] = map[string]bool{}
			}
			a.Agent, a.Model = cmp.Or(e.Agent, a.Agent), cmp.Or(e.Model, a.Model)
			a.Last = cmp.Or(e.Timestamp, a.Last)
			switch verb {
			case "dispatched":
				t.Dispatches++
			case "started":
				t.FirstStartedAt = cmp.Or(t.FirstStartedAt, e.Timestamp)
			default:
				a.Outcome = verb
			}
		}
		if cause == "scope" || cause == "error" {
			if e.Kind == "task.reopened" {
				causes[cause] = true
			} else if m := byAttempt[e.AttemptID]; m != nil {
				m[cause] = true
			}
		}
		switch e.Kind {
		case "task.created":
			t.CreatedAt = cmp.Or(t.CreatedAt, e.Timestamp)
		case "task.accepted":
			t.State, t.AcceptedAt, accepted = "accepted", e.Timestamp, e.EventID
		case "task.reopened":
			t.State, t.AcceptedAt, accepted = "reopened", "", ""
			t.Reopens++
		case "task.failed":
			t.State, t.AcceptedAt, accepted = "failed", "", ""
		case "human.intervention":
			t.Interventions++
		case "validation.completed":
			t.Validations[cmp.Or(e.Status, "unknown")]++
		}
	}
	for i, name := range order {
		a := attempts[name]
		declared := slices.Sorted(maps.Keys(byAttempt[name]))
		a.Cause = strings.Join(declared, "+")
		if i > 0 { // the first attempt is not rework
			for _, v := range declared {
				causes[v] = true
			}
		}
		t.Attempts = append(t.Attempts, *a)
	}
	t.Reworked = t.Reopens > 0 || len(order) > 1
	if t.Reworked {
		switch len(causes) {
		case 0:
			t.ReworkCause = "unknown"
		case 1:
			t.ReworkCause = slices.Collect(maps.Keys(causes))[0]
		default:
			t.ReworkCause = "mixed"
		}
	}
	t.InCohort = accepted != "" && inSelection[accepted]
	if t.State == "accepted" {
		t.LeadMS, t.CycleMS = between(t.CreatedAt, t.AcceptedAt), between(t.FirstStartedAt, t.AcceptedAt)
	}
	var all []span
	for name, p := range w.phases {
		t.Phases[name] = phaseOf(p)
		all = append(all, p.closed...)
	}
	if len(all) > 0 {
		wall, _ := union(all, 1)
		t.WallMS = millis(wall)
	}
	for _, e := range attributed {
		switch {
		case e.Kind == "message.briefing":
			t.Briefings++
		case e.Kind == "message.handoff":
			t.Handoffs++
		case e.Kind == "message.user":
			t.HumanMessages++
		case e.Kind == "message.agent":
			t.AgentMessages++
		case e.Kind == "tool.started" && e.Metadata["level"] != "item":
			t.ToolCalls++
		}
		if e.Usage != nil && e.Usage.SampleKind == "delta" {
			t.Tokens.add(e.Usage)
		}
	}
	return t
}

func summarize(s *TaskSummary, tasks []Task, works map[string]work) {
	s.Instrumented = len(tasks)
	s.ReworkCauses = map[string]int{}
	s.Phases = map[string]Percentiles{}
	var lead, cycle []int64
	phases := map[string][]int64{}
	var execution []span
	var firstTry, tried, reworked, withAttempts int
	var input, output *int64
	add := func(sum **int64, v *int64) {
		if v != nil {
			if *sum == nil {
				*sum = new(int64)
			}
			**sum += *v
		}
	}
	for _, t := range tasks {
		if len(t.Attempts) > 0 {
			withAttempts++
			if t.Reworked {
				reworked++
			}
		}
		if t.Reworked {
			s.ReworkCauses[t.ReworkCause]++
		}
		for name, p := range t.Phases {
			if p.WallMS != nil {
				phases[name] = append(phases[name], *p.WallMS)
			}
		}
		if p := works[t.ID].phases["execution"]; p != nil {
			execution = append(execution, p.closed...)
			s.Parallelism.Incomplete += p.incomplete
		}
		if !t.InCohort {
			continue
		}
		s.Accepted++
		if t.LeadMS != nil {
			lead = append(lead, *t.LeadMS)
		}
		if t.CycleMS != nil {
			cycle = append(cycle, *t.CycleMS)
		}
		if len(t.Attempts) > 0 {
			tried++
			if len(t.Attempts) == 1 && t.Reopens == 0 {
				firstTry++
			}
		}
		if t.Tokens.Samples > 0 {
			s.TokensPerAccept.AcceptedWithUsage++
			add(&input, t.Tokens.InputTotal)
			add(&output, t.Tokens.OutputTotal)
		}
	}
	s.Lead, s.Cycle = percentiles(lead), percentiles(cycle)
	for name, v := range phases {
		s.Phases[name] = percentiles(v)
	}
	s.FirstTry, s.Rework = ratio(firstTry, tried), ratio(reworked, withAttempts)
	s.TokensPerAccept.Accepted = s.Accepted
	per := func(sum *int64) *float64 {
		if sum == nil {
			return nil
		}
		v := float64(*sum) / float64(s.TokensPerAccept.AcceptedWithUsage)
		return &v
	}
	s.TokensPerAccept.InputTotal, s.TokensPerAccept.OutputTotal = per(input), per(output)

	p := &s.Parallelism
	p.Intervals = len(execution)
	if len(execution) > 0 {
		wall, peak := union(execution, 1)
		overlap, _ := union(execution, 2)
		var sum time.Duration
		for _, x := range execution {
			sum += x.end.Sub(x.start)
		}
		p.MaxConcurrent, p.WallMS, p.OverlapMS, p.SumMS = peak, millis(wall), millis(overlap), millis(sum)
	}

	s.ByComplexity = cohorts(tasks, func(t Task) string { return t.Complexity })
	s.ByStrategy = cohorts(tasks, func(t Task) string { return t.Strategy })
	s.ByModel = cohorts(tasks, workerModels)
}

func cohorts(tasks []Task, key func(Task) string) []Cohort {
	type values struct {
		Cohort
		lead, cycle     []int64
		firstTry, tried int
	}
	m := map[string]*values{}
	for _, t := range tasks {
		k := key(t)
		v := m[k]
		if v == nil {
			v = &values{Cohort: Cohort{Key: k}}
			m[k] = v
		}
		v.Tasks++
		if !t.InCohort {
			continue
		}
		v.Accepted++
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
	}
	out := []Cohort{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v := m[k]
		v.Lead, v.Cycle, v.FirstTry = percentiles(v.lead), percentiles(v.cycle), ratio(v.firstTry, v.tried)
		out = append(out, v.Cohort)
	}
	return out
}
