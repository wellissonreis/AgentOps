package metrics

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

func TestCompareLabelled(t *testing.T) {
	b, err := os.ReadFile("testdata/compare.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Name          string                    `json:"name"`
			By            string                    `json:"by"`
			MinN          int                       `json:"min_n"`
			Tasks         [][]any                   `json:"tasks"`
			Comparable    []string                  `json:"comparable"`
			ExcludedScope int                       `json:"excluded_scope"`
			Warnings      []string                  `json:"warnings"`
			Rows          map[string]map[string]any `json:"rows"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	number := func(v any) *int64 {
		if x, ok := v.(float64); ok {
			n := int64(x)
			return &n
		}
		return nil
	}
	value := func(p *int64) any {
		if p == nil {
			return nil
		}
		return float64(*p)
	}
	for _, c := range f.Cases {
		var tasks []Task
		for _, x := range c.Tasks {
			task := Task{Strategy: x[0].(string), Complexity: x[1].(string), InCohort: x[2].(bool),
				CycleMS: number(x[4]), ScopeChanged: x[6].(bool)}
			for range int(x[3].(float64)) {
				task.Attempts = append(task.Attempts, Attempt{})
			}
			task.Reworked = len(task.Attempts) > 1
			if v := number(x[5]); v != nil {
				task.Tokens = Tokens{Samples: 1, InputTotal: v}
			}
			tasks = append(tasks, task)
		}
		got, err := Compare(tasks, c.By, c.MinN)
		if err != nil {
			t.Fatal(err)
		}
		codes := []string{}
		for _, w := range got.Warnings {
			codes = append(codes, w.Code)
		}
		slices.Sort(codes)
		slices.Sort(c.Warnings)
		if !slices.Equal(codes, c.Warnings) || !slices.Equal(got.Comparable, c.Comparable) || got.ExcludedScope != c.ExcludedScope {
			t.Errorf("%s: warnings=%v comparable=%v excluded=%d", c.Name, codes, got.Comparable, got.ExcludedScope)
		}
		for key, want := range c.Rows {
			i := slices.IndexFunc(got.Rows, func(r CompareRow) bool { return r.Complexity+"/"+r.Key == key })
			if i < 0 {
				t.Errorf("%s: no row %s", c.Name, key)
				continue
			}
			r := got.Rows[i]
			var mean any
			if r.InputTokens.Mean != nil {
				mean = *r.InputTokens.Mean
			}
			have := map[string]any{"accepted": float64(r.Accepted), "cycle_p50": value(r.CycleMS.Median), "input_mean": mean,
				"with_usage": float64(r.WithUsage), "rework": []any{float64(r.Rework.Count), float64(r.Rework.Of)}}
			for name, v := range want {
				a, _ := json.Marshal(have[name])
				w, _ := json.Marshal(v)
				if string(a) != string(w) {
					t.Errorf("%s: %s %s=%s want %s", c.Name, key, name, a, w)
				}
			}
		}
	}
	if _, err := Compare(nil, "agent", 0); err == nil {
		t.Error("unknown dimension accepted")
	}
}

func TestIntervalAndPreviousWindow(t *testing.T) {
	if w := wilson(ratio(0, 0)); w.Low != nil || w.Rate != nil {
		t.Error("interval without denominator:", w)
	}
	w := wilson(ratio(3, 3))
	if math.Abs(*w.Low-0.4385) > 0.001 || *w.High != 1 {
		t.Error("wilson 3/3:", *w.Low, *w.High)
	}
	loc := time.UTC
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, loc)
	cur, err := ResolvePeriod("7d", "", "", now, loc)
	if err != nil {
		t.Fatal(err)
	}
	prev, ok := PreviousWindow(cur, loc)
	if !ok || !prev.To.Equal(cur.From) || prev.To.Sub(prev.From) != 7*24*time.Hour {
		t.Error("previous:", prev, ok)
	}
	if _, ok := PreviousWindow(Window{}, loc); ok {
		t.Error("open window has no previous")
	}
	c := ComparePeriods(&Dataset{Filter: Filter{Window: cur}}, &Dataset{Filter: Filter{Window: prev}}, TaskReport{}, TaskReport{}, now)
	codes := []string{}
	for _, w := range c.Warnings {
		codes = append(codes, w.Code)
	}
	if !slices.Equal(codes, []string{"missing_period", "partial_period", "no_deliveries"}) || c.Current.Tokens.InputTotal != nil {
		t.Error("empty periods:", codes)
	}
}
