package metrics

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"agentops/internal/store"
)

// Tokens sums delta samples. A field is nil when no sample had it; Missing
// counts the samples without a value, so that a partial sum is visible.
type Tokens struct {
	Samples         int            `json:"samples"`
	InputTotal      *int64         `json:"input_total"`
	InputUncached   *int64         `json:"input_uncached"`
	CacheRead       *int64         `json:"cache_read"`
	CacheWrite      *int64         `json:"cache_write"`
	OutputTotal     *int64         `json:"output_total"`
	ReasoningOutput *int64         `json:"reasoning_output"`
	Missing         map[string]int `json:"missing,omitempty"`
}

func (t *Tokens) add(u *store.Usage) {
	t.Samples++
	for _, f := range []struct {
		name string
		sum  **int64
		v    *int64
	}{
		{"input_total", &t.InputTotal, u.InputTotal},
		{"input_uncached", &t.InputUncached, u.InputUncached},
		{"cache_read", &t.CacheRead, u.CacheRead},
		{"cache_write", &t.CacheWrite, u.CacheWrite},
		{"output_total", &t.OutputTotal, u.OutputTotal},
		{"reasoning_output", &t.ReasoningOutput, u.ReasoningOutput},
	} {
		if f.v == nil {
			if t.Missing == nil {
				t.Missing = map[string]int{}
			}
			t.Missing[f.name]++
			continue
		}
		if *f.sum == nil {
			*f.sum = new(int64)
		}
		**f.sum += *f.v
	}
}

// Group aggregates the events sharing a key. ToolCalls and ToolResults are the
// model tool calls; ToolItems are commands and file changes reported inside a
// call. ObservedBytes adds the observed sizes of messages and tools: it is not
// a token count and items repeat text of their call.
type Group struct {
	Key           string `json:"key,omitempty"`
	Events        int    `json:"events"`
	Sessions      int    `json:"sessions"`
	Messages      int    `json:"messages"`
	ToolCalls     int    `json:"tool_calls"`
	ToolResults   int    `json:"tool_results"`
	ToolItems     int    `json:"tool_items"`
	ObservedBytes int64  `json:"observed_bytes"`
	SizedEvents   int    `json:"sized_events"`
	First         string `json:"first_ts,omitempty"`
	Last          string `json:"last_ts,omitempty"`
	Tokens        Tokens `json:"tokens"`
	sessions      map[string]bool
	last          string // session of the previous row, often the same
}

func (g *Group) add(r *Row) {
	g.Events++
	if r.SessionID != "" && r.SessionID != g.last && !g.sessions[r.SessionID] {
		if g.sessions == nil {
			g.sessions = map[string]bool{}
		}
		g.sessions[r.SessionID] = true
		g.Sessions++
	}
	if r.SessionID != "" {
		g.last = r.SessionID
	}
	switch {
	case strings.HasPrefix(r.Kind, "message."):
		g.Messages++
	case strings.HasPrefix(r.Kind, "tool.") && r.Metadata["level"] == "item":
		g.ToolItems++
	case r.Kind == "tool.started":
		g.ToolCalls++
	case r.Kind == "tool.completed":
		g.ToolResults++
	}
	if r.ObservedBytes != nil {
		g.ObservedBytes += *r.ObservedBytes
		g.SizedEvents++
	}
	if r.Timestamp != "" {
		if g.First == "" || r.Timestamp < g.First {
			g.First = r.Timestamp
		}
		g.Last = max(g.Last, r.Timestamp)
	}
	// Cumulative samples would double count; the importers store deltas.
	if r.Usage != nil && r.Usage.SampleKind == "delta" {
		g.Tokens.add(r.Usage)
	}
}

// Session is the aggregate of one session within the selection.
type Session struct {
	SessionID       string   `json:"session_id"`
	SourceSessionID string   `json:"source_session_id"`
	Provider        string   `json:"provider"`
	Account         string   `json:"account"`
	Models          []string `json:"models"`
	Agents          []string `json:"agents"`
	Group
}

// Tool counts one tool of a provider at one level (call or item).
type Tool struct {
	Provider      string `json:"provider"`
	Tool          string `json:"tool"`
	Level         string `json:"level"`
	Started       int    `json:"started"`
	Completed     int    `json:"completed"`
	Errors        int    `json:"errors"`
	ObservedBytes int64  `json:"observed_bytes"`
	SizedEvents   int    `json:"sized_events"`
}

// Coverage tells whether an allowed source has data in the selection.
type Coverage struct {
	Provider     string `json:"provider"`
	Account      string `json:"account"`
	Available    bool   `json:"available"`
	Events       int    `json:"events"`
	Sessions     int    `json:"sessions"`
	UsageSamples int    `json:"usage_samples"`
	First        string `json:"first_ts,omitempty"`
	Last         string `json:"last_ts,omitempty"`
}

// Quality describes gaps and limitations found in the selection.
type Quality struct {
	EventQuality       map[string]int `json:"event_quality"`
	Kinds              map[string]int `json:"kinds"`
	UndatedIncluded    int            `json:"undated_included"`
	UndatedExcluded    int            `json:"undated_excluded"`
	CumulativeIgnored  int            `json:"cumulative_samples_not_summed"`
	QuotaEvents        int            `json:"quota_events_not_tokens"`
	UsageWithoutValues int            `json:"usage_events_without_sample"`
	CounterResets      int            `json:"counter_resets"`
	UnattributedTotal  int64          `json:"unattributed_total_tokens"`
	ContentWithheld    map[string]int `json:"content_withheld"`
}

// Report holds every aggregation of a selection.
type Report struct {
	Totals    Group      `json:"totals"`
	ByDay     []Group    `json:"by_day"` // local calendar day; "unknown" last
	ByAccount []Group    `json:"by_account"`
	ByModel   []Group    `json:"by_model"`
	ByAgent   []Group    `json:"by_agent"`
	BySession []Session  `json:"by_session"`
	Tools     []Tool     `json:"tools"`
	Coverage  []Coverage `json:"coverage"`
	Quality   Quality    `json:"quality"`
}

type groups map[string]*Group

func (m groups) add(key string, r *Row) {
	g := m[key]
	if g == nil {
		g = &Group{Key: key}
		m[key] = g
	}
	g.add(r)
}

func (m groups) sorted() []Group {
	out := []Group{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, *m[k])
	}
	return out
}

// Day returns the local calendar day of a stored timestamp.
func Day(ts string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return "unknown"
	}
	return t.In(loc).Format(time.DateOnly)
}

// Aggregate computes every grouping over the whole selection.
func Aggregate(ds *Dataset) Report {
	loc := ds.Filter.Location
	if loc == nil {
		loc = time.UTC
	}
	rep := Report{Quality: Quality{EventQuality: map[string]int{}, Kinds: map[string]int{},
		UndatedExcluded: ds.UndatedExcluded, ContentWithheld: map[string]int{}}}
	q := &rep.Quality
	days, accounts, models, agents := groups{}, groups{}, groups{}, groups{}
	sessions := map[string]*Session{}
	tools := map[[3]string]*Tool{}
	sources := map[[2]string]*Group{}
	var utcDay string // in UTC the day is the date part of a stored timestamp
	var session *Session
	for i := range ds.Rows {
		r := &ds.Rows[i]
		rep.Totals.add(r)
		day := utcDay
		if day == "" || len(r.Timestamp) != len(storedLayout) || r.Timestamp[:len(day)] != day {
			day = Day(r.Timestamp, loc)
			if loc == time.UTC && len(r.Timestamp) == len(storedLayout) && strings.HasPrefix(r.Timestamp, day) {
				utcDay = day
			}
		}
		days.add(day, r)
		accounts.add(r.Provider+"/"+r.Account, r)
		models.add(cmp.Or(r.Model, "unknown"), r)
		agents.add(cmp.Or(r.Agent, "unattributed"), r)
		key := [2]string{r.Provider, r.Account}
		if sources[key] == nil {
			sources[key] = &Group{}
		}
		sources[key].add(r)
		if r.SessionID != "" {
			s := session
			if s == nil || s.SessionID != r.SessionID {
				s = sessions[r.SessionID]
			}
			if s == nil {
				s = &Session{SessionID: r.SessionID, SourceSessionID: r.SourceSessionID, Provider: r.Provider,
					Account: r.Account, Models: []string{}, Agents: []string{}}
				sessions[r.SessionID] = s
			}
			session = s
			s.Group.add(r)
			if r.Model != "" && !slices.Contains(s.Models, r.Model) {
				s.Models = append(s.Models, r.Model)
			}
			if r.Agent != "" && !slices.Contains(s.Agents, r.Agent) {
				s.Agents = append(s.Agents, r.Agent)
			}
		}
		if strings.HasPrefix(r.Kind, "tool.") {
			name, _ := r.Metadata["tool"].(string)
			level, _ := r.Metadata["level"].(string)
			k := [3]string{r.Provider, cmp.Or(name, "unknown"), cmp.Or(level, "call")}
			t := tools[k]
			if t == nil {
				t = &Tool{Provider: k[0], Tool: k[1], Level: k[2]}
				tools[k] = t
			}
			if r.Kind == "tool.started" {
				t.Started++
			} else {
				t.Completed++
			}
			if r.Status == "error" || r.Status == "failed" {
				t.Errors++
			}
			if r.ObservedBytes != nil {
				t.ObservedBytes += *r.ObservedBytes
				t.SizedEvents++
			}
		}

		q.EventQuality[r.Quality]++
		q.Kinds[r.Kind]++
		if r.Timestamp == "" {
			q.UndatedIncluded++
		}
		if r.Kind == "usage.reported" {
			switch {
			case r.Status == "quota":
				q.QuotaEvents++
			case r.Usage == nil:
				q.UsageWithoutValues++
			case r.Usage.SampleKind != "delta":
				q.CumulativeIgnored++
			}
		}
		if r.Metadata["counter_reset"] == true {
			q.CounterResets++
		}
		if v, ok := r.Metadata["unattributed_total"].(float64); ok {
			q.UnattributedTotal += int64(v)
		}
		if reason, ok := r.Metadata["agentops_content_withheld"].(string); ok {
			q.ContentWithheld[reason]++
		}
		if reason, ok := r.Metadata["content_omitted"].(string); ok {
			q.ContentWithheld[reason]++
		}
	}
	rep.ByDay, rep.ByAccount, rep.ByModel, rep.ByAgent = days.sorted(), accounts.sorted(), models.sorted(), agents.sorted()

	rep.BySession = []Session{}
	for _, s := range sessions {
		slices.Sort(s.Models)
		slices.Sort(s.Agents)
		rep.BySession = append(rep.BySession, *s)
	}
	slices.SortFunc(rep.BySession, func(a, b Session) int {
		return cmp.Or(cmp.Compare(a.First, b.First), cmp.Compare(a.SessionID, b.SessionID))
	})
	rep.Tools = []Tool{}
	for _, t := range tools {
		rep.Tools = append(rep.Tools, *t)
	}
	slices.SortFunc(rep.Tools, func(a, b Tool) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Level, b.Level), cmp.Compare(a.Tool, b.Tool))
	})
	rep.Coverage = []Coverage{}
	for _, s := range ds.Filter.SelectedSources() {
		c := Coverage{Provider: s.Provider, Account: s.Account}
		if g := sources[[2]string{s.Provider, s.Account}]; g != nil {
			c.Available, c.Events, c.Sessions, c.UsageSamples = true, g.Events, g.Sessions, g.Tokens.Samples
			c.First, c.Last = g.First, g.Last
		}
		rep.Coverage = append(rep.Coverage, c)
	}
	return rep
}
