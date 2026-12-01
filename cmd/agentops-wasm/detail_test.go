//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agentops/internal/config"
)

// sum adds one column of the request tuples; nil values are skipped.
func sum(d *Detail, column int) (n int64) {
	for _, r := range d.Requests {
		if v := r[column].(*int64); v != nil {
			n += *v
		}
	}
	return n
}

// The page recomputes totals from the detail: they must be those of the report,
// under the reading rules, and the detail must carry no text.
func TestDetail(t *testing.T) {
	d := newDirs(t)
	files, req := d.fixtures(t), d.request(config.PolicyMetadata)
	r := runNative(t, []step{{Files: files, Request: req}})[0]
	detail, report := r.Detail, r.Reports["demo"]
	if detail == nil || len(detail.Requests) != report.Totals.Tokens.Samples {
		t.Fatalf("requests do not match the samples %d: %+v", report.Totals.Tokens.Samples, detail)
	}
	for column, want := range map[int]*int64{4: report.Totals.Tokens.InputTotal, 5: report.Totals.Tokens.InputUncached,
		6: report.Totals.Tokens.CacheRead, 7: report.Totals.Tokens.CacheWrite, 8: report.Totals.Tokens.OutputTotal,
		9: report.Totals.Tokens.ReasoningOutput} {
		if got := sum(detail, column); want == nil || got != *want {
			t.Errorf("column %d: %d, report %v", column, got, want)
		}
	}
	kinds := map[int]int{}
	for _, e := range detail.Events {
		kinds[e[2].(int)]++
	}
	for _, k := range []int{evPrompt, evToolCall, evCompaction} {
		if kinds[k] == 0 {
			t.Errorf("no event of kind %d: %v", k, kinds)
		}
	}
	providers := map[string]bool{}
	for _, s := range detail.Sessions {
		providers[s.Provider] = true
		if s.Dir != d.root {
			t.Errorf("session %s: dir %q", s.ID, s.Dir)
		}
		if s.ID == "00000000-0000-4000-8000-00000000c001" && (s.Branch != "main" || s.Version != "2.1.332") {
			t.Errorf("claude metadata: %+v", s)
		}
	}
	if !providers["claude"] || !providers["codex"] {
		t.Fatalf("providers: %v", providers)
	}
	b, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"SYNTHETIC", "<synthetic>", "echo", apiKey, password} {
		if bytes.Contains(b, []byte(text)) {
			t.Errorf("detail holds %q: %s", text, b[max(0, strings.Index(string(b), text)-80):][:160])
		}
	}

	// A reload keeps the directories, which the records do not carry.
	var s session
	req.IncludeEvents = false
	first, err := s.run(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.save()
	if err != nil {
		t.Fatal(err)
	}
	s = session{}
	if err := s.load(state); err != nil {
		t.Fatal(err)
	}
	again, err := s.run(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := json.Marshal(first.Detail)
	y, _ := json.Marshal(again.Detail)
	if string(x) != string(y) {
		t.Errorf("detail changed after reload\n%s\n%s", x, y)
	}
}

// The reading rules the page relies on: one usage per Claude message.id and none
// for <synthetic>; Codex usage records when present, else the deltas of the
// cumulative counter without repetitions; Codex input includes the cached part.
func TestReadingRules(t *testing.T) {
	d := newDirs(t)
	line := func(format string, args ...any) string { return fmt.Sprintf(format, args...) + "\n" }
	assistant := func(uuid, id, model string) string {
		return line(`{"type":"assistant","uuid":%q,"sessionId":"c","timestamp":"2026-01-01T10:00:00Z","cwd":%q,"message":{"id":%q,"model":%q,"content":[],"usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":3,"output_tokens":4}}}`,
			uuid, d.root, id, model)
	}
	meta := func(id string) string {
		return line(`{"timestamp":"2026-01-01T10:00:00Z","type":"session_meta","payload":{"id":%q,"cwd":%q}}`, id, d.root)
	}
	counts := func(input, cached int) string {
		return fmt.Sprintf(`{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":1,"total_tokens":%d}`, input, cached, input+1)
	}
	count := func(second, input, cached int) string {
		return line(`{"timestamp":"2026-01-01T10:00:%02dZ","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":%s,"last_token_usage":%s}}}`,
			second, counts(input, cached), counts(input, cached))
	}
	record := line(`{"timestamp":"2026-01-01T10:00:09Z","type":"token_usage_record","payload":{"response_id":"r1","usage":%s}}`, counts(1000, 800))
	sessions := filepath.Join(d.codex, "sessions", "2026", "01", "01")
	project := filepath.Join(d.claude, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(d.root, "-"))
	for name, text := range map[string]string{
		filepath.Join(project, "c.jsonl"):                assistant("u1", "m1", "x") + assistant("u2", "m1", "x") + assistant("u3", "m2", "<synthetic>"),
		filepath.Join(sessions, "rollout-records.jsonl"): meta("rec") + count(1, 500, 100) + record + record,
		filepath.Join(sessions, "rollout-counts.jsonl"):  meta("cum") + count(1, 100, 40) + count(2, 100, 40) + count(3, 250, 90),
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var s session
	r, err := s.run(context.Background(), d.request(config.PolicyMetadata), nil)
	if err != nil || len(r.Errors) != 0 {
		t.Fatal(err, r.Errors)
	}
	got := map[string][]string{}
	for _, q := range r.Detail.Requests {
		id := r.Detail.Sessions[q[0].(int)].ID
		// input total, uncached, cache read
		got[id] = append(got[id], fmt.Sprint(*q[4].(*int64), *q[5].(*int64), *q[6].(*int64)))
	}
	want := map[string][]string{"c": {"6 1 3"}, "rec": {"1000 200 800"}, "cum": {"100 60 40", "150 100 50"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("requests %v, want %v", got, want)
	}
}
