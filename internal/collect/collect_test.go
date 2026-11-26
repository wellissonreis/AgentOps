package collect

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/store"
)

type env struct {
	t     *testing.T
	tmp   string
	root  string
	file  string // claude transcript
	conf  string
	cfg   *config.Config
	st    *store.Store
	lines []string // fixture lines, newline included
	now   time.Time
}

func setup(t *testing.T) *env {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, tmp: tmp, root: filepath.Join(tmp, "demo-game"), conf: filepath.Join(tmp, "conf"),
		now: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
	dir := filepath.Join(e.conf, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(e.root, "-"))
	e.file = filepath.Join(dir, "s1.jsonl")
	for _, d := range []string{dir, e.root} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.cfg = &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{e.root},
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}, ContentPolicy: config.PolicyContent}}}
	b, err := os.ReadFile("../../testdata/claude/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	e.lines = strings.SplitAfter(strings.ReplaceAll(string(b), "/home/example/repos/demo-game", e.root), "\n")
	if e.lines[len(e.lines)-1] == "" {
		e.lines = e.lines[:len(e.lines)-1]
	}
	e.st = e.open("a.db")
	return e
}

func (e *env) open(name string) *store.Store {
	e.t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(e.tmp, "db", name), e.cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { st.Close() })
	return st
}

func (e *env) collector(st *store.Store, extra ...Source) *Collector {
	src := ClaudeSource(st, e.cfg, claude.Source{ConfigDir: e.conf, Account: "claude2"})
	return New(append([]Source{src}, extra...), Options{Interval: time.Second, MaxBackoff: 8 * time.Second,
		HealthPath: filepath.Join(e.tmp, "health.json"), Now: func() time.Time { return e.now }})
}

func (e *env) write(data string) {
	e.t.Helper()
	if err := os.WriteFile(e.file, []byte(data), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) append(data string) {
	e.t.Helper()
	f, err := os.OpenFile(e.file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(data); err != nil {
		e.t.Fatal(err)
	}
}

func ids(t *testing.T, st *store.Store) string {
	t.Helper()
	var s string
	if err := st.DB().QueryRow(`SELECT COALESCE(group_concat(event_id), '') FROM
		(SELECT event_id FROM events ORDER BY event_id)`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// reference is what a single import of the complete fixture stores.
func (e *env) reference() string {
	e.t.Helper()
	e.write(strings.Join(e.lines, ""))
	st := e.open("reference.db")
	if _, err := claude.Import(context.Background(), st, e.cfg, claude.Source{ConfigDir: e.conf, Account: "claude2"}); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Remove(e.file); err != nil {
		e.t.Fatal(err)
	}
	return ids(e.t, st)
}

func poll(t *testing.T, c *Collector) SourceHealth {
	t.Helper()
	return c.Poll(context.Background()).Sources[0]
}

func TestAppendPartialLinesAndIdle(t *testing.T) {
	e := setup(t)
	want := e.reference()
	c := e.collector(e.st)
	poll(t, c)
	for i, line := range e.lines {
		before := ids(t, e.st)
		e.append(line[:len(line)/2])
		poll(t, c)
		if got := ids(t, e.st); got != before {
			t.Fatalf("line %d: partial line produced events", i)
		}
		e.append(line[len(line)/2:])
		poll(t, c)
		runs := poll(t, c).Imports
		if again := poll(t, c).Imports; again != runs {
			t.Fatalf("line %d: unchanged source was imported again", i)
		}
	}
	h := poll(t, c)
	if got := ids(t, e.st); got != want {
		t.Fatalf("incremental differs from full import:\n%s\n%s", got, want)
	}
	if h.State != "ok" || h.LagSeconds != 0 || h.Files != 1 || h.Bytes == 0 || h.Totals["duplicates"] != 0 || h.Totals["inserted"] == 0 {
		t.Fatalf("health %+v", h)
	}
}

func TestRestartReplayTruncationRotation(t *testing.T) {
	e := setup(t)
	want := e.reference()
	e.write(strings.Join(e.lines, ""))
	poll(t, e.collector(e.st))
	check := func(step string, h SourceHealth) {
		t.Helper()
		if h.State != "ok" || ids(t, e.st) != want {
			t.Fatalf("%s: %+v", step, h)
		}
	}
	check("initial", poll(t, e.collector(e.st)))

	h := poll(t, e.collector(e.st)) // restart
	check("restart", h)
	if h.Totals["inserted"] != 0 {
		t.Fatalf("restart inserted %+v", h)
	}

	c := e.collector(e.st)
	poll(t, c)
	e.write(e.lines[0]) // truncation
	check("truncated", poll(t, c))
	e.append(strings.Join(e.lines[1:], ""))
	check("rewritten", poll(t, c))

	// rotation: another inode takes the same name
	tmp := e.file + ".new"
	if err := os.WriteFile(tmp, []byte(strings.Join(e.lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, e.file); err != nil {
		t.Fatal(err)
	}
	before := poll(t, c)
	check("rotated", before)

	// replay of everything: cursors lost
	if _, err := e.st.DB().Exec(`DELETE FROM cursors`); err != nil {
		t.Fatal(err)
	}
	h = poll(t, e.collector(e.st))
	check("replay", h)
	if h.Totals["inserted"] != 0 || h.Totals["duplicates"] == 0 {
		t.Fatalf("replay %+v", h)
	}
}

func TestInterruptedImportResumes(t *testing.T) {
	e := setup(t)
	want := e.reference()
	e.write(strings.Join(e.lines, ""))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := e.collector(e.st)
	if h := c.Poll(ctx).Sources[0]; h.Failures != 0 { // shutdown is not a failure
		t.Fatalf("health %+v", h)
	}
	poll(t, c)
	if ids(t, e.st) != want {
		t.Fatal("events differ after resume")
	}
}

func TestUnavailableSourceBacksOffAndRecovers(t *testing.T) {
	e := setup(t)
	fail := true
	calls := 0
	flaky := Source{Name: "flaky",
		Scan: func() (Snapshot, error) { return Snapshot{Signature: "x", Files: 1}, nil },
		Import: func(context.Context) (Report, error) {
			calls++
			if fail {
				return Report{}, errors.New("boom")
			}
			return Report{}, nil
		}}
	e.write(strings.Join(e.lines, ""))
	c := e.collector(e.st, flaky)
	var at []int
	for s := range 40 {
		n := calls
		h := c.Poll(context.Background())
		if calls != n {
			at = append(at, s)
		}
		if h.Sources[0].State != "ok" {
			t.Fatalf("healthy source affected: %+v", h.Sources[0])
		}
		e.now = e.now.Add(time.Second)
	}
	// Delays double from the interval up to the maximum.
	if got, _ := json.Marshal(at); string(got) != "[0,1,3,7,15,23,31,39]" {
		t.Fatalf("attempts at %s", got)
	}
	h := c.Health().Sources[1]
	if h.State != "error" || h.LastError != "boom" || h.Failures != 8 || h.LagSeconds != 40 {
		t.Fatalf("health %+v", h)
	}
	fail = false
	e.now = e.now.Add(time.Minute)
	h = c.Poll(context.Background()).Sources[1]
	if h.State != "ok" || h.Failures != 0 || h.LastError != "" || h.LagSeconds != 0 {
		t.Fatalf("recovered %+v", h)
	}
}

func TestMissingDirectory(t *testing.T) {
	e := setup(t)
	if err := os.Rename(e.conf, e.conf+".gone"); err != nil {
		t.Fatal(err)
	}
	c := e.collector(e.st)
	if h := poll(t, c); h.State != "error" || h.LastError == "" {
		t.Fatalf("health %+v", h)
	}
	if err := os.Rename(e.conf+".gone", e.conf); err != nil {
		t.Fatal(err)
	}
	e.write(strings.Join(e.lines, ""))
	e.now = e.now.Add(time.Minute)
	if h := poll(t, c); h.State != "ok" || h.Totals["inserted"] == 0 {
		t.Fatalf("health %+v", h)
	}
}

func TestCodexScanCountsOnlyRollouts(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "11", "20")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	src := CodexSource(nil, nil, home, "codex")
	empty, err := src.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rollout-a.jsonl", "other.jsonl", "auth.json"} {
		if err := os.WriteFile(filepath.Join(day, name), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := src.Scan()
	if err != nil || got.Files != 1 || got.Bytes != 3 || got.Signature == empty.Signature {
		t.Fatalf("snapshot %+v %v", got, err)
	}
}

func TestRunStopsGracefully(t *testing.T) {
	e := setup(t)
	e.write(strings.Join(e.lines, ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	health := filepath.Join(e.tmp, "health.json")
	polls := 0
	c := New([]Source{ClaudeSource(e.st, e.cfg, claude.Source{ConfigDir: e.conf, Account: "claude2"})},
		Options{Interval: time.Millisecond, HealthPath: health, OnPoll: func(Health) {
			if polls++; polls == 3 {
				cancel()
			}
		}})
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
	h, err := ReadHealth(health)
	if err != nil || h.State != "stopped" || h.Sources[0].Totals["inserted"] == 0 {
		t.Fatalf("health %+v %v", h, err)
	}
	if fi, err := os.Stat(health); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal("health file must be owner-only", err)
	}
}
