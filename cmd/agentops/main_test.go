package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type env struct {
	t                   *testing.T
	root, cfg, db, file string
}

func newEnv(t *testing.T) env {
	t.Helper()
	dir := t.TempDir()
	e := env{t, t.TempDir(), filepath.Join(dir, "c.json"), filepath.Join(dir, "a.db"), filepath.Join(dir, "e.jsonl")}
	b, err := json.Marshal(map[string]any{"projects": []any{map[string]any{"slug": "demo", "roots": []string{e.root},
		"sources": []any{map[string]string{"provider": "codex", "account": "codex"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e env) line(id, cwd, kind string) string {
	return `{"source":"codex","provider":"codex","account":"codex","cwd":"` + cwd +
		`","native_id":"` + id + `","kind":"` + kind + `"}` + "\n"
}

func (e env) append(s string) {
	e.t.Helper()
	f, err := os.OpenFile(e.file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) run(cmd string, args ...string) (int, string) {
	var out bytes.Buffer
	code := run(context.Background(), append([]string{cmd, "--config", e.cfg, "--db", e.db}, args...), &out, &out)
	return code, out.String()
}

func (e env) expect(code int, want string) {
	e.t.Helper()
	got, out := e.run("import", e.file)
	if got != code || !strings.Contains(out, want) {
		e.t.Fatalf("code=%d out=%q, want %d %q", got, out, code, want)
	}
}

func TestImportIncremental(t *testing.T) {
	e := newEnv(t)
	tail := e.line("c", e.root, "message.agent")
	e.append(e.line("a", e.root, "message.user") + "\x00\x00\x00\n" + e.line("z", e.root, "future.kind") +
		strings.Repeat("x", maxLine+1) + "\n" + e.line("", e.root, "message.user") + tail[:10])
	e.expect(0, "inserted=2 duplicates=0 skipped_corrupt=2 skipped_unknown_kind=1")
	e.expect(0, "inserted=0 duplicates=0 skipped_corrupt=0")
	e.append(tail[10:])
	e.expect(0, "inserted=1 duplicates=0")

	// Rewritten in place (same inode): read again from the start, no new copies.
	if err := os.WriteFile(e.file, []byte(tail+e.line("a", e.root, "message.user")), 0o600); err != nil {
		t.Fatal(err)
	}
	e.expect(0, "inserted=0 duplicates=2")
}

func TestImportRejectsAndResumes(t *testing.T) {
	e := newEnv(t)
	var b strings.Builder
	for i := range batchSize {
		b.WriteString(e.line("n"+strings.Repeat("i", i%200)+string(rune('A'+i/200)), e.root, "message.user"))
	}
	good := b.String()
	e.append(good + e.line("bad", "/somewhere/else", "message.user"))
	e.expect(1, "inserted=500")
	_, out := e.run("doctor")
	if !strings.Contains(out, "events=500 sessions=0 cursors=1") {
		t.Fatal(out)
	}
	// The cursor stayed at the last committed batch.
	if err := os.Truncate(e.file, int64(len(good))); err != nil {
		t.Fatal(err)
	}
	e.expect(0, "inserted=0 duplicates=0")

	e.append(`{"source":"codex","content":"SECRET-VALUE"}` + "\n")
	code, out := e.run("import", e.file)
	if code != 1 || strings.Contains(out, "SECRET-VALUE") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestDoctor(t *testing.T) {
	e := newEnv(t)
	code, out := e.run("doctor")
	for _, want := range []string{"agentops " + version, e.cfg, e.db, e.root, "not initialized", "source codex/codex"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("code=%d missing %q in %s", code, want, out)
		}
	}
	if _, err := os.Stat(e.db); !os.IsNotExist(err) {
		t.Fatal("doctor created the database")
	}
	if err := os.WriteFile(e.cfg, []byte(`{"api_key":"SECRET-VALUE"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := e.run("doctor"); code != 1 || !strings.Contains(out, "invalid") || strings.Contains(out, "SECRET-VALUE") {
		t.Fatalf("%d %s", code, out)
	}
}
