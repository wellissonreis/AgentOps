package metrics

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

func sp(t *testing.T) *time.Location {
	t.Helper()
	l, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestResolvePeriod(t *testing.T) {
	// 01:30 UTC on the 26th is still the 25th in São Paulo.
	now := time.Date(2026, 11, 26, 1, 30, 0, 0, time.UTC)
	loc := sp(t)
	for _, c := range []struct{ period, from, to, wantFrom, wantTo string }{
		{"today", "", "", "2026-11-25T03:00:00Z", "2026-11-26T03:00:00Z"},
		{"yesterday", "", "", "2026-11-24T03:00:00Z", "2026-11-25T03:00:00Z"},
		{"7d", "", "", "2026-11-19T03:00:00Z", "2026-11-26T03:00:00Z"},
		{"30d", "", "", "2026-10-27T03:00:00Z", "2026-11-26T03:00:00Z"},
		{"", "2026-11-01", "2026-11-02", "2026-11-01T03:00:00Z", "2026-11-03T03:00:00Z"},
		{"all", "", "", "", ""},
	} {
		w, err := ResolvePeriod(c.period, c.from, c.to, now, loc)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if got := stamp(w.From); got != c.wantFrom {
			t.Errorf("%+v from=%s", c, got)
		}
		if got := stamp(w.To); got != c.wantTo {
			t.Errorf("%+v to=%s", c, got)
		}
	}
	for _, c := range [][3]string{{"week", "", ""}, {"today", "2026-11-01", ""}, {"", "2026-11-03", "2026-11-01"}, {"", "01/11/2026", ""}, {"", "", ""}} {
		if _, err := ResolvePeriod(c[0], c[1], c[2], now, loc); err == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func n(v int64) *int64 { return &v }

func seed(t *testing.T) (*store.Store, []config.Source) {
	t.Helper()
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sources := []config.Source{{Provider: "claude", Account: "claude2"}, {Provider: "codex", Account: "codex"}}
	cfg := &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root}, Sources: sources, ContentPolicy: "metadata"}}}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ev := func(id, provider, account, session, kind, ts string) store.Event {
		e := store.Event{Source: provider, Provider: provider, Account: account, CWD: root, SourceSessionID: session,
			NativeID: id, Kind: kind, Quality: "observed"}
		if ts != "" {
			e.Timestamp = &ts
		}
		return e
	}
	u1 := ev("u1", "claude", "claude2", "s1", "usage.reported", "2026-11-26T02:00:00Z") // 25th local
	u1.Model = "m1"
	u1.Usage = &store.Usage{InputTotal: n(100), InputUncached: n(10), CacheRead: n(80), CacheWrite: n(10), OutputTotal: n(5), RawSemantics: "x", SampleKind: "delta", Quality: "observed"}
	u2 := ev("u2", "codex", "codex", "s2", "usage.reported", "2026-11-26T12:00:00Z")
	u2.Model, u2.Agent = "m2", "worker"
	u2.Usage = &store.Usage{InputTotal: n(200), CacheRead: n(150), OutputTotal: n(20), ReasoningOutput: n(7), RawSemantics: "x", SampleKind: "delta", Quality: "observed"}
	cum := ev("c1", "codex", "codex", "s2", "usage.reported", "2026-11-26T12:01:00Z")
	cum.Usage = &store.Usage{InputTotal: n(999), RawSemantics: "x", SampleKind: "cumulative", Quality: "observed"}
	quota := ev("q1", "codex", "codex", "s2", "usage.reported", "2026-11-26T12:02:00Z")
	quota.Status = "quota"
	call := ev("t1", "codex", "codex", "s2", "tool.started", "2026-11-26T12:03:00Z")
	call.PayloadMetadata = map[string]any{"level": "call", "tool": "exec", "bytes": 40}
	item := ev("t2", "codex", "codex", "s2", "tool.completed", "2026-11-26T12:04:00Z")
	item.PayloadMetadata = map[string]any{"level": "item", "tool": "command", "output_bytes": 90}
	msg := ev("m1", "claude", "claude2", "s1", "message.user", "")
	msg.Content = &store.Content{Text: "hello"}
	if _, err := st.Apply(context.Background(), store.Batch{Events: []store.Event{u1, u2, cum, quota, call, item, msg}}); err != nil {
		t.Fatal(err)
	}
	return st, sources
}

func val(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestAggregate(t *testing.T) {
	st, sources := seed(t)
	ctx := context.Background()
	base := Filter{Project: "demo", Sources: sources, Location: sp(t)}
	load := func(f Filter) (*Dataset, Report) {
		ds, err := Load(ctx, st.DB(), f)
		if err != nil {
			t.Fatal(err)
		}
		return ds, Aggregate(ds)
	}
	_, r := load(base)
	tk := r.Totals.Tokens
	if tk.Samples != 2 || val(tk.InputTotal) != 300 || val(tk.CacheRead) != 230 || val(tk.OutputTotal) != 25 {
		t.Fatalf("totals %+v", tk)
	}
	// Unavailable stays unavailable: partial sums declare how many had a value.
	if val(tk.CacheWrite) != 10 || tk.Missing["cache_write"] != 1 || val(tk.ReasoningOutput) != 7 {
		t.Fatalf("partial %+v", tk)
	}
	if r.Quality.CumulativeIgnored != 1 || r.Quality.QuotaEvents != 1 || r.Quality.UndatedIncluded != 1 {
		t.Fatalf("quality %+v", r.Quality)
	}
	if len(r.ByDay) != 3 || r.ByDay[0].Key != "2026-11-25" || r.ByDay[1].Key != "2026-11-26" || r.ByDay[2].Key != "unknown" {
		t.Fatalf("days %+v", r.ByDay)
	}
	if len(r.BySession) != 2 || len(r.ByAccount) != 2 || len(r.ByModel) < 2 || len(r.ByAgent) != 2 {
		t.Fatalf("groups sessions=%d accounts=%d models=%d agents=%d", len(r.BySession), len(r.ByAccount), len(r.ByModel), len(r.ByAgent))
	}
	if r.Totals.ToolCalls != 1 || r.Totals.ToolItems != 1 || r.Totals.ObservedBytes != 40+90+5 {
		t.Fatalf("tools %+v", r.Totals)
	}

	f := base
	f.Window = Window{From: time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC)}
	ds, r := load(f)
	if val(r.Totals.Tokens.InputTotal) != 200 || ds.UndatedExcluded != 1 {
		t.Fatalf("window %+v undated=%d", r.Totals.Tokens, ds.UndatedExcluded)
	}
	f = base
	f.Account = "claude2"
	if _, r = load(f); val(r.Totals.Tokens.InputTotal) != 100 || r.Totals.Events != 2 {
		t.Fatalf("account %+v", r.Totals)
	}
	f = base
	f.Session = "s2"
	if _, r = load(f); val(r.Totals.Tokens.InputTotal) != 200 {
		t.Fatalf("session %+v", r.Totals)
	}
	// A source removed from the allowlist is not read; one without data is a gap.
	f = base
	f.Sources = []config.Source{{Provider: "claude", Account: "claude2"}, {Provider: "claude", Account: "other"}}
	_, r = load(f)
	if r.Totals.Events != 2 || len(r.Coverage) != 2 || r.Coverage[1].Available {
		t.Fatalf("coverage %+v %+v", r.Totals, r.Coverage)
	}
	f = base
	f.Project = "nothing"
	if _, r = load(f); r.Totals.Events != 0 || r.Totals.Tokens.InputTotal != nil {
		t.Fatalf("empty %+v", r.Totals)
	}
}
