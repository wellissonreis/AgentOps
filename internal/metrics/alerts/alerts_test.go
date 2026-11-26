package alerts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
	"agentops/internal/store"
)

type sample struct {
	Name       string     `json:"name"`
	Thresholds Thresholds `json:"thresholds"`
	Events     []struct {
		S        string `json:"s"`
		Provider string `json:"provider"`
		Kind     string `json:"kind"`
		In       *int64 `json:"in"`
		Tool     string `json:"tool"`
		SHA      string `json:"sha"`
		Path     string `json:"path"`
		N        int    `json:"n"`
	} `json:"events"`
	Tasks []struct {
		ID       string `json:"task_id"`
		WaitMS   *int64 `json:"wait_ms"`
		WaitOpen int    `json:"wait_open"`
		Blocked  int    `json:"blocked"`
		Attempts int    `json:"attempts"`
	} `json:"tasks"`
	Accounts []SourceCount     `json:"accounts"`
	Expected []string          `json:"expected"`
	Alerts   []string          `json:"alerts"`
	Status   map[string]string `json:"status"`
}

func (s sample) input() Input {
	in := Input{Accounts: s.Accounts, Expected: s.Expected}
	for _, e := range s.Events {
		for range max(1, e.N) {
			id := "e" + strconv.Itoa(len(in.Events))
			r := metrics.Row{EventID: id, Kind: e.Kind, SessionID: e.S, SourceSessionID: e.S, Provider: e.Provider,
				Metadata: map[string]any{}}
			if e.In != nil {
				zero := int64(0)
				r.Usage = &store.Usage{InputTotal: e.In, OutputTotal: &zero, SampleKind: "delta"}
			}
			if e.Tool != "" {
				r.Metadata["tool"] = e.Tool
			}
			if e.Path != "" {
				r.Metadata["read_path"] = e.Path
			}
			in.Events = append(in.Events, ctxdiag.Event{Row: r, SHA256: e.SHA, Complete: e.SHA != ""})
		}
	}
	for _, t := range s.Tasks {
		task := metrics.Task{ID: t.ID, Attempts: make([]metrics.Attempt, t.Attempts), Phases: map[string]metrics.Phase{}}
		if t.WaitMS != nil || t.WaitOpen > 0 {
			task.Phases["waiting"] = metrics.Phase{WallMS: t.WaitMS, Incomplete: t.WaitOpen}
		}
		for i := range t.Blocked {
			task.Timeline = append(task.Timeline, metrics.Step{EventID: "b" + strconv.Itoa(i), Kind: "worker.blocked"})
		}
		in.Tasks = append(in.Tasks, task)
	}
	return in
}

// TestLabelled is the evaluation: every expected alert (recall 1) and no other
// (precision 1) on the synthetic samples.
func TestLabelled(t *testing.T) {
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []sample `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		got := []string{}
		status := map[string]string{}
		for _, r := range Evaluate(c.input(), c.Thresholds).Rules {
			status[r.Rule] = r.Status
			for _, a := range r.Alerts {
				got = append(got, r.Rule+":"+a.Subject)
				if a.Evidence == "" || a.Denominator <= 0 || a.Value < a.Limit {
					t.Errorf("%s: alert without evidence, denominator or limit: %+v", c.Name, a)
				}
			}
		}
		slices.Sort(got)
		slices.Sort(c.Alerts)
		if !slices.Equal(got, c.Alerts) {
			t.Errorf("%s: alerts=%v want %v", c.Name, got, c.Alerts)
		}
		for rule, want := range c.Status {
			if status[rule] != want {
				t.Errorf("%s: %s=%s want %s", c.Name, rule, status[rule], want)
			}
		}
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	for body, ok := range map[string]bool{
		`{}`: true, `{"wait_minutes":5,"disabled":["blocked"]}`: true, `{"wait":5}`: false, `{"reads":1}`: false,
		`{"blocks":-1}`: false, `{"disabled":["x"]}`: false, `{}{}`: false,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); (err == nil) != ok {
			t.Errorf("%s: %v", body, err)
		}
	}
}
