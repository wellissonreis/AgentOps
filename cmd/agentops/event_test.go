package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func (e env) event(args ...string) (int, string) {
	var out bytes.Buffer
	code := run(context.Background(), append([]string{"event"}, args...), &out, &out)
	return code, out.String()
}

func TestEventCLI(t *testing.T) {
	e := newEnv(t)
	t.Setenv("AGENTOPS_TMUX_SESSIONS", "")
	args := func(action string, extra ...string) []string {
		return append([]string{action, "--config", e.cfg, "--db", e.db, "--cwd", e.root, "--provider", "codex",
			"--account", "codex", "--task", "T-1"}, extra...)
	}
	expect := func(code int, want string, a []string) {
		t.Helper()
		got, out := e.event(a...)
		if got != code || !strings.Contains(out, want) {
			t.Fatalf("%v: code=%d out=%q, want %d %q", a, got, out, code, want)
		}
	}
	expect(2, "usage", nil)
	expect(2, "invalid", args("emit", "--kind", "bogus"))
	expect(2, "invalid", args("emit", "--kind", "worker.started"))
	expect(3, "not authorized", args("emit", "--kind", "task.created", "--cwd", t.TempDir()))
	expect(3, "allowlist", args("observe", "--attempt", "1", "--agent", "a", "--tmux-session", "x", "--pane", "%1"))
	if _, err := os.Stat(e.db); err == nil {
		t.Fatal("rejected events must not create the database")
	}
	expect(0, "duplicate=false", args("emit", "--kind", "task.created"))
	expect(0, "duplicate=true", args("emit", "--kind", "task.created"))
	expect(0, "duplicate=false", args("emit", "--kind", "human.intervention", "--key", "1"))
	expect(0, "duplicate=false", args("emit", "--kind", "task.accepted"))
	code, out := e.event("timeline", "--config", e.cfg, "--db", e.db, "--project", "demo", "--task", "T-1")
	if code != 0 || strings.Count(out, "\n") != 3 || !strings.Contains(out, "task.accepted") {
		t.Fatal(code, out)
	}
}
