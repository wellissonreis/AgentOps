package ctxdiag

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agentops/internal/collect/memory"
	"agentops/internal/config"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

type allow struct{ root string }

func (a allow) Authorize(string, string, string) (config.Project, error) {
	return config.Project{Slug: "p", Roots: []string{a.root}, ContentPolicy: config.PolicyContent}, nil
}

// load stores synthetic events and reads them back.
func load(t *testing.T) []Event {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"), allow{root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var events []store.Event
	add := func(kind, call, tool, ts, text string, meta map[string]any) {
		m := map[string]any{"tool": tool}
		for k, v := range meta {
			m[k] = v
		}
		e := store.Event{Source: "claude", Provider: "claude", Account: "a", CWD: root, SourceSessionID: "s1",
			NativeID: string(rune('A' + len(events))), Kind: kind, CorrelationID: call, PayloadMetadata: m, Quality: "observed"}
		if ts != "" {
			ts = "2026-01-01T00:00:" + ts + "Z"
			e.Timestamp = &ts
		}
		if text != "" {
			e.Content = &store.Content{Text: text}
		}
		events = append(events, e)
	}
	tool := func(call, name, start, end, in, out string) {
		add("tool.started", call, name, start, in, nil)
		add("tool.completed", call, name, end, out, nil)
	}
	const q = "mcp__ai-memory__memory_query"
	tool("q1", q, "01", "02", `{"query":"x"}`, `{"hits":[{"id":"pg1"},{"id":"pg2"}]}`)
	tool("q2", q, "03", "", `{"query":"x"}`, `{"hits":[{"id":"pg1"},{"id":"pg2"}]}`) // no end time
	tool("q3", q, "04", "05", `{"query":"y"}`, `plain text without ids`)
	add("tool.started", "w1", "mcp__ai-memory__memory_write_page", "06", `{"path":"n.md"}`, nil) // no result
	read := `{"file_path":"` + root + `/f.go"}`
	tool("r1", "Read", "10", "11", read, "version one")
	tool("r2", "Read", "12", "13", read, "version one")
	add("session.compacted", "", "", "14", "", map[string]any{"pre_tokens": 900, "post_tokens": 100})
	tool("r3", "Read", "15", "16", read, "version two") // file changed
	tool("r4", "Read", "17", "18", read, "")            // no version
	tool("r5", "Read", "19", "20", `{"file_path":"`+root+`/f.go","offset":5}`, "another range")
	if _, err := s.Apply(ctx, store.Batch{Events: events}); err != nil {
		t.Fatal(err)
	}
	out, err := Load(ctx, s.DB(), metrics.Filter{Project: "p", Sources: []config.Source{{Provider: "claude", Account: "a"}}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnalyze(t *testing.T) {
	mem := &memory.Report{Status: memory.OK, Sessions: []memory.Session{{SourceSessionID: "s1", MemoryToolIDs: []string{"q1", "other"}}}}
	d := Analyze(load(t), mem, []memory.Injection{{SourceSessionID: "s1", Bytes: 10}, {SourceSessionID: "unselected"}})

	if len(d.MemoryCalls) != 4 || d.DBOnlyCalls != 1 || !d.MemoryCalls[0].InMemoryDB || d.MemoryCalls[1].InMemoryDB {
		t.Fatalf("correlation: %+v", d)
	}
	q1, q2, q3, w1 := d.MemoryCalls[0], d.MemoryCalls[1], d.MemoryCalls[2], d.MemoryCalls[3]
	if q1.LatencyMS == nil || *q1.LatencyMS != 1000 || len(q1.ResultIDs) != 2 || q1.ResponseBytes == nil || q1.Change {
		t.Errorf("q1: %+v", q1)
	}
	if q2.LatencyMS != nil || q3.ResultIDs != nil || !w1.Change || w1.ResponseBytes != nil || w1.LatencyMS != nil {
		t.Errorf("missing data: %+v %+v %+v", q2, q3, w1)
	}
	if len(d.MemoryRepeats) != 1 || d.MemoryRepeats[0].Response != "same" || len(d.MemoryRepeats[0].CallIDs) != 2 {
		t.Errorf("repeats: %+v", d.MemoryRepeats)
	}
	var classes []string
	for _, r := range d.Rereads {
		c := r.Class
		if r.AfterCompaction {
			c += "+compaction"
		}
		classes = append(classes, c)
	}
	if got := strings.Join(classes, " "); got != "same_content different_content+compaction potential" {
		t.Errorf("rereads: %s", got)
	}
	if len(d.Compactions) != 1 || *d.Compactions[0].PreTokens != 900 || len(d.Duplicates) != 2 || len(d.Injections) != 1 {
		t.Errorf("compactions %+v duplicates %+v injections %+v", d.Compactions, d.Duplicates, d.Injections)
	}
	b, _ := json.Marshal(d)
	if d.ResponseTokens != nil || !strings.Contains(string(b), `"response_tokens":null`) || strings.Contains(string(b), "version one") {
		t.Errorf("tokens or content: %s", b)
	}
}

func TestAnalyzeWithoutIntegration(t *testing.T) {
	events := load(t)
	for _, mem := range []*memory.Report{nil, {Status: memory.Unavailable}} {
		d := Analyze(events, mem, nil)
		if d.MemoryDB != memory.Unavailable || len(d.MemoryCalls) != 4 || len(d.Rereads) != 3 {
			t.Fatalf("%+v", d)
		}
		status := map[string]string{}
		for _, s := range d.Sources {
			status[s.Name] = s.Status
		}
		for _, n := range []string{"memory_db", "memory_injections", "internal_context"} {
			if status[n] != "unavailable" {
				t.Errorf("%s: %s", n, status[n])
			}
		}
	}
}
