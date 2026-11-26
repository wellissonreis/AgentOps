package metrics

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"agentops/internal/store"
)

type wantTask struct {
	State       string `json:"state"`
	Attempts    int    `json:"attempts"`
	Reworked    bool   `json:"reworked"`
	ReworkCause string `json:"rework_cause"`
}

type fixture struct {
	Timezone   string `json:"timezone"`
	Thresholds struct {
		Precision float64 `json:"precision_min"`
		Recall    float64 `json:"recall_min"`
	} `json:"thresholds"`
	Events []struct {
		ID      string         `json:"id"`
		Kind    string         `json:"kind"`
		TS      string         `json:"ts"`
		Task    string         `json:"task"`
		Attempt string         `json:"attempt"`
		Session string         `json:"session"`
		Status  string         `json:"status"`
		Meta    map[string]any `json:"meta"`
		Usage   []int64        `json:"usage"`
		Expect  *string        `json:"expect"`
	} `json:"events"`
	Expected struct {
		Tasks        map[string]json.RawMessage `json:"tasks"`
		Accepted     int                        `json:"accepted"`
		Lead, Cycle  Percentiles
		FirstTry     [2]int         `json:"first_try"`
		Rework       [2]int         `json:"rework"`
		ReworkCauses map[string]int `json:"rework_causes"`
		Parallel     struct {
			Max     int   `json:"max"`
			Wall    int64 `json:"wall_ms"`
			Sum     int64 `json:"sum_ms"`
			Overlap int64 `json:"overlap_ms"`
			Open    int   `json:"open"`
		} `json:"parallel"`
		PerAccept struct {
			Input     float64 `json:"input_total"`
			Output    float64 `json:"output_total"`
			WithUsage int     `json:"accepted_with_usage"`
		} `json:"tokens_per_accept"`
		AttributedInput   int64 `json:"attributed_input"`
		UnattributedInput int64 `json:"unattributed_input"`
		Interventions     int   `json:"interventions"`
		Days              map[string]struct {
			Accepted   int   `json:"accepted"`
			Reopened   int   `json:"reopened"`
			Attributed int64 `json:"attributed_input"`
		} `json:"days"`
		NoAcceptDay string `json:"no_accept_day"`
	} `json:"expected"`
}

func loadFixture(t *testing.T) (fixture, []Row, *time.Location) {
	t.Helper()
	b, err := os.ReadFile("../../testdata/correlation/fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(f.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Row
	for _, e := range f.Events {
		r := Row{EventID: e.ID, Kind: e.Kind, Timestamp: e.TS, TaskID: e.Task, AttemptID: e.Attempt, SessionID: e.Session,
			SourceSessionID: e.Session, Status: e.Status, Metadata: e.Meta, Quality: "observed", Provider: "claude", Account: "claude2"}
		if e.Usage != nil {
			r.Usage = &store.Usage{InputTotal: &e.Usage[0], OutputTotal: &e.Usage[1], SampleKind: "delta"}
		}
		rows = append(rows, r)
	}
	return f, rows, loc
}

func TestCorrelationPrecision(t *testing.T) {
	f, rows, loc := loadFixture(t)
	links := AnalyzeTasks(rows, rows, loc).Links
	var assigned, correct, positives int
	for _, e := range f.Events {
		if e.Expect == nil {
			continue
		}
		got := links[e.ID].Task
		if a := links[e.ID].Attempt; a != "" {
			got += "/" + a
		}
		if *e.Expect != "" {
			positives++
		}
		if got != "" {
			assigned++
			if got == *e.Expect {
				correct++
			}
		}
		if got != *e.Expect {
			t.Logf("%s: got %q want %q (%s)", e.ID, got, *e.Expect, links[e.ID].Reason)
		}
	}
	precision, recall := float64(correct)/float64(max(assigned, 1)), float64(correct)/float64(positives)
	t.Logf("labeled=%d assigned=%d correct=%d precision=%.3f recall=%.3f", positives, assigned, correct, precision, recall)
	if precision < f.Thresholds.Precision || recall < f.Thresholds.Recall {
		t.Fatalf("below threshold: precision=%.3f recall=%.3f", precision, recall)
	}
}

func ms(p *int64) any {
	if p == nil {
		return nil
	}
	return float64(*p)
}

func TestTaskMetrics(t *testing.T) {
	f, rows, loc := loadFixture(t)
	rep := AnalyzeTasks(rows, rows, loc)
	w := f.Expected
	if len(rep.Tasks) != len(w.Tasks) {
		t.Fatalf("tasks=%d", len(rep.Tasks))
	}
	for _, task := range rep.Tasks {
		var want wantTask
		var raw map[string]any
		if err := json.Unmarshal(w.Tasks[task.ID], &want); err != nil {
			t.Fatal(task.ID, err)
		}
		_ = json.Unmarshal(w.Tasks[task.ID], &raw)
		got := wantTask{task.State, len(task.Attempts), task.Reworked, task.ReworkCause}
		if got != want {
			t.Errorf("%s: %+v want %+v", task.ID, got, want)
		}
		values := map[string]any{"lead_ms": ms(task.LeadMS), "cycle_ms": ms(task.CycleMS), "wall_ms": ms(task.WallMS),
			"execution_ms": ms(task.Phases["execution"].WallMS), "waiting_ms": ms(task.Phases["waiting"].WallMS),
			"validation_ms": ms(task.Phases["validation"].WallMS), "input_total": ms(task.Tokens.InputTotal)}
		for k, v := range values {
			if wanted, ok := raw[k]; ok && wanted != v {
				t.Errorf("%s %s=%v want %v", task.ID, k, v, wanted)
			}
		}
	}
	s := rep.Summary
	check := func(name string, got, want any) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if string(a) != string(b) {
			t.Errorf("%s=%s want %s", name, a, b)
		}
	}
	check("accepted", s.Accepted, w.Accepted)
	check("lead", s.Lead, w.Lead)
	check("cycle", s.Cycle, w.Cycle)
	check("first_try", [2]int{s.FirstTry.Count, s.FirstTry.Of}, w.FirstTry)
	check("rework", [2]int{s.Rework.Count, s.Rework.Of}, w.Rework)
	check("causes", s.ReworkCauses, w.ReworkCauses)
	p := s.Parallelism
	check("parallel", []int64{int64(p.MaxConcurrent), *p.WallMS, *p.SumMS, *p.OverlapMS, int64(p.Incomplete)},
		[]int64{int64(w.Parallel.Max), w.Parallel.Wall, w.Parallel.Sum, w.Parallel.Overlap, int64(w.Parallel.Open)})
	a := s.TokensPerAccept
	if a.InputTotal == nil || math.Abs(*a.InputTotal-w.PerAccept.Input) > 1e-6 || math.Abs(*a.OutputTotal-w.PerAccept.Output) > 1e-6 ||
		a.AcceptedWithUsage != w.PerAccept.WithUsage {
		t.Errorf("tokens per accept %+v", a)
	}
	check("attributed", *s.AttributedTokens.InputTotal, w.AttributedInput)
	check("unattributed", *s.UnattributedTokens.InputTotal, w.UnattributedInput)
	check("interventions", s.Interventions, w.Interventions)
	days := map[string]TaskDay{}
	for _, d := range rep.Days {
		days[d.Day] = d
	}
	for day, want := range w.Days {
		d := days[day]
		check(day, []int64{int64(d.Accepted), int64(d.Reopened), *d.AttributedTokens.InputTotal},
			[]int64{int64(want.Accepted), int64(want.Reopened), want.Attributed})
	}
}

// A selection without accepted deliveries must not turn absence into zero.
func TestNoAcceptedDelivery(t *testing.T) {
	f, rows, loc := loadFixture(t)
	var selected []Row
	for _, r := range rows {
		if Day(r.Timestamp, loc) == f.Expected.NoAcceptDay {
			selected = append(selected, r)
		}
	}
	rep := AnalyzeTasks(rows, selected, loc)
	s := rep.Summary
	if len(rep.Tasks) != 2 || s.Accepted != 0 || s.Lead.N != 0 || s.Lead.P50 != nil || s.FirstTry.Rate != nil ||
		s.TokensPerAccept.InputTotal != nil || s.TokensPerAccept.OutputTotal != nil {
		t.Fatalf("%d %+v", len(rep.Tasks), s)
	}
	b, err := json.Marshal(s.TokensPerAccept)
	if err != nil || !strings.Contains(string(b), `"input_total":null`) {
		t.Fatal(string(b), err)
	}
	empty := AnalyzeTasks(nil, nil, loc)
	if empty.Available || empty.Summary.Rework.Rate != nil || empty.Summary.Parallelism.WallMS != nil ||
		empty.Summary.AttributedTokens.InputTotal != nil {
		t.Fatalf("empty %+v", empty.Summary)
	}
}
