package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

type env struct {
	st         *store.Store
	cfg        *config.Config
	home, root string
}

func setup(t *testing.T, fixtures ...string) env {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := env{home: filepath.Join(dir, "codex"), root: filepath.Join(dir, "project")}
	sessions := filepath.Join(e.home, "sessions", "2026", "11", "20")
	for _, d := range []string{sessions, e.root} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range fixtures {
		b, err := os.ReadFile(filepath.Join("../../../testdata/codex", name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(sessions, "rollout-"+name), strings.ReplaceAll(string(b), "{{ROOT}}", e.root))
	}
	e.cfg = &config.Config{Projects: []config.Project{{Slug: "game", Roots: []string{e.root},
		Sources: []config.Source{{Provider: "codex", Account: "local"}}, ContentPolicy: config.PolicyContent}}}
	e.st, err = store.Open(context.Background(), filepath.Join(dir, "db.sqlite"), e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.st.Close() })
	return e
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e env) run(t *testing.T) Summary {
	t.Helper()
	s, err := Import(context.Background(), e.st, Options{Home: e.home, Account: "local", Authorizer: e.cfg})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// query returns the rows as "a|b" lines.
func (e env) query(t *testing.T, q string) string {
	t.Helper()
	rows, err := e.st.DB().Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

func (e env) check(t *testing.T, q, want string) {
	t.Helper()
	if got := e.query(t, q); got != want {
		t.Errorf("%s\n got: %q\nwant: %q", q, got, want)
	}
}

const sums = `SELECT concat_ws('|', count(*), sum(input_total), sum(input_uncached), sum(cache_read),
	sum(output_total), sum(reasoning_output)) FROM usage`

func TestImport(t *testing.T) {
	e := setup(t, "main.jsonl", "outside.jsonl")
	s := e.run(t)
	if s.Files != 2 || s.Unauthorized != 1 || s.Corrupt != 2 || s.Unknown != 0 || s.OutOfScope != 1 ||
		s.Resets != 1 || s.Gaps != 1 || s.Duplicates != 1 {
		t.Errorf("summary %+v", s)
	}
	// resp_1 once; input includes cached, output includes reasoning.
	e.check(t, sums, "3|160|110|50|27|6")
	e.check(t, `SELECT source_session_id FROM sessions`, "s-main")
	e.check(t, `SELECT concat_ws('|', kind, count(*)) FROM events GROUP BY kind ORDER BY kind`,
		"message.agent|2\nmessage.user|1\nsession.compacted|1\nsession.started|1\ntool.completed|9\ntool.started|5\nusage.reported|4")
	e.check(t, `SELECT concat_ws('|', model, json_extract(payload_metadata,'$.primary_used_percent')) FROM events WHERE status='quota'`, "model-a|10")
	e.check(t, `SELECT model FROM events WHERE kind='message.agent' ORDER BY ts`, "model-a\nmodel-b")

	all := e.query(t, `SELECT text FROM contents`) + e.query(t, `SELECT COALESCE(payload_metadata,'') FROM events`)
	for _, bad := range []string{"hunter2value", "SYNTHETIC-"} {
		if strings.Contains(all, bad) {
			t.Errorf("stored %q", bad)
		}
	}
	for _, good := range []string{"fix the bug", "notes body", "memory result", "done"} {
		if !strings.Contains(all, good) {
			t.Errorf("missing %q", good)
		}
	}

	again := e.run(t)
	if again.Inserted != 0 || again.Duplicates != 0 {
		t.Errorf("second run %+v", again)
	}
	// Losing the cursors reimports everything without duplicating.
	if _, err := e.st.DB().Exec(`DELETE FROM cursors`); err != nil {
		t.Fatal(err)
	}
	if again = e.run(t); again.Inserted != 0 || again.Duplicates != s.Inserted+s.Duplicates {
		t.Errorf("replay %+v", again)
	}
	e.check(t, sums, "3|160|110|50|27|6")
}

func TestCumulativeFallback(t *testing.T) {
	e := setup(t, "cumulative.jsonl")
	if s := e.run(t); s.Resets != 1 || s.Gaps != 0 {
		t.Errorf("summary %+v", s)
	}
	// 100+60, then a reset to 30, then 15.
	e.check(t, sums, "4|205|130|75|36|8")
	e.check(t, `SELECT count(*) FROM events WHERE status='quota'`, "2")
}

func TestNoUsage(t *testing.T) {
	e := setup(t, "nousage.jsonl")
	e.run(t)
	e.check(t, `SELECT count(*) FROM usage`, "0")
	e.check(t, `SELECT count(*) FROM events`, "2")
}

// An import cut at any line, even inside one, must end like a whole import.
func TestIncremental(t *testing.T) {
	for _, name := range []string{"main.jsonl", "cumulative.jsonl"} {
		whole := setup(t, name)
		whole.run(t)
		const q = `SELECT concat_ws('|', native_id, kind, model, status) FROM events ORDER BY native_id`
		want, wantSums := whole.query(t, q), whole.query(t, sums)

		e := setup(t, name)
		path := filepath.Join(e.home, "sessions", "2026", "11", "20", "rollout-"+name)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// The first run already has the optional record types in view.
		lines := strings.SplitAfter(string(b), "\n")
		from := 2
		if name == "main.jsonl" {
			for i, l := range lines {
				if strings.Contains(l, `"compacted"`) {
					from = i + 1
				}
			}
		}
		for i := from; i < len(lines); i++ {
			// Same inode, appended content.
			write(t, path, strings.Join(lines[:i], "")+lines[i][:len(lines[i])/2])
			e.run(t)
		}
		write(t, path, string(b))
		e.run(t)
		e.check(t, q, want)
		e.check(t, sums, wantSums)
	}
}

// The shared reference fixture and its expected totals.
func TestReferenceFixture(t *testing.T) {
	e := setup(t, "rollout-synthetic.jsonl")
	e.cfg.Projects[0].Roots = []string{"/home/example/repos/demo-game"}
	raw, err := os.ReadFile("../../../testdata/expected-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Codex map[string]int `json:"codex"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	w := file.Codex
	s := e.run(t)
	if s.Corrupt != w["corrupt_lines"] || s.Unknown != 0 || s.Gaps != 0 {
		t.Errorf("summary %+v", s)
	}
	e.check(t, sums, fmt.Sprintf("%d|%d|%d|%d|%d|%d", w["responses"], w["input_total"], w["input_uncached"],
		w["cache_read"], w["output_total"], w["reasoning_output"]))
}
