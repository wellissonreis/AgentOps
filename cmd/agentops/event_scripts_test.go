package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestEventScripts simulates fichas on a private tmux server with fake runners:
// no LLM and no user session is involved.
func TestEventScripts(t *testing.T) {
	for _, tool := range []string{"tmux", "bash", "flock"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool, "not available")
		}
	}
	e := newEnv(t)
	// Short path: unix socket names are limited.
	sock, err := os.MkdirTemp("/tmp", "aot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sock) })
	bin, fakes, state := filepath.Join(sock, "agentops"), filepath.Join(sock, "bin"), filepath.Join(sock, "state")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	os.Mkdir(fakes, 0o700)
	// "claude" must never run; the fake claude2 just stays alive.
	for name, body := range map[string]string{"claude2": "exec sleep 300", "claude": "touch " + sock + "/forbidden", "codex": "exec sleep 300"} {
		if err := os.WriteFile(filepath.Join(fakes, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// newEnv authorizes codex only; add claude2.
	cfg, _ := os.ReadFile(e.cfg)
	cfg = []byte(strings.Replace(string(cfg), `"sources":[`, `"sources":[{"account":"claude2","provider":"claude"},`, 1))
	if err := os.WriteFile(e.cfg, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", sock)
	t.Setenv("TMUX", "")
	os.Unsetenv("TMUX")
	t.Setenv("PATH", fakes+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGENTOPS_BIN", bin)
	t.Setenv("AGENTOPS_CONFIG", e.cfg)
	t.Setenv("AGENTOPS_DB", e.db)
	t.Setenv("AGENTOPS_STATE_DIR", state)
	t.Setenv("AGENTOPS_TMUX_SESSIONS", "ok")
	t.Setenv("AGENTOPS_TASK", "")

	tm := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", append([]string{"-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(args, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	tm("new-session", "-d", "-s", "ok", "-c", e.root, "sleep 300")
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() }) // private server
	tm("new-session", "-d", "-s", "other", "-c", e.root, "sleep 300")

	script := func(want int, contains, name string, args ...string) string {
		t.Helper()
		out, err := exec.Command("../../scripts/agentops-"+name+".sh", args...).CombinedOutput()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != want || !strings.Contains(string(out), contains) {
			t.Fatalf("%s %v: code=%d out=%s, want %d %q", name, args, code, out, want, contains)
		}
		return string(out)
	}
	launch := func(task, runner, session string, want int, contains string, extra ...string) string {
		t.Helper()
		out := script(want, contains, "launch", append([]string{"--task", task, "--attempt", "1", "--agent", "w-" + task,
			"--runner", runner, "--model", "m", "--tmux-session", session, "--cwd", e.root}, extra...)...)
		pane, _, _ := strings.Cut(strings.TrimPrefix(out, "pane="), " ")
		return pane
	}
	report := filepath.Join(sock, "report.md")
	os.WriteFile(report, []byte("DONE\n"), 0o600)
	finish := func(want int, task, status string) {
		t.Helper()
		script(want, "", "finish", "--task", task, "--attempt", "1", "--status", status, "--report", report)
	}
	wait := func(want int, contains, task, timeout string) {
		t.Helper()
		script(want, contains, "wait", "--task", task, "--attempt", "1", "--timeout", timeout)
	}

	launch("no", "claude", "other", 3, "allowlist")
	launch("no", "claude", "ok", 2, "bypass", "--", "--dangerously-skip-permissions")

	// Coexisting workers, one per runner.
	launch("a", "claude", "ok", 0, "pane=%")
	pane := launch("b", "codex", "ok", 0, "pane=%")
	launch("a", "claude", "ok", 1, "already launched")
	if got := tm("list-panes", "-t", "=ok:worker", "-F", "#{pane_start_command}"); !strings.Contains(got, "claude2") {
		t.Fatal(got)
	}

	// Signal before the wait.
	finish(0, "a", "completed")
	finish(0, "a", "completed") // duplicate
	finish(1, "a", "failed")    // conflicting
	wait(0, "state=completed", "a", "5")

	// Timeout with a live pane, then signal during the wait.
	wait(12, "state=timeout", "b", "1")
	done := make(chan error, 1)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		done <- exec.Command("../../scripts/agentops-finish.sh", "--task", "b", "--attempt", "1",
			"--status", "blocked", "--report", report).Run()
	}()
	wait(10, "state=blocked", "b", "20")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	tm("kill-pane", "-t", pane)
	wait(10, "state=blocked", "b", "5") // the recorded outcome outlives the pane

	// Pane closed without a report.
	tm("kill-pane", "-t", launch("c", "claude", "ok", 0, "pane=%"))
	wait(13, "state=pane_gone", "c", "20")

	// A foreign pane is rejected even from an allowed session.
	foreign := tm("list-panes", "-t", "=other:", "-F", "#{pane_id}")
	code, out := e.event("observe", "--config", e.cfg, "--db", e.db, "--task", "x", "--attempt", "1", "--agent", "w",
		"--cwd", e.root, "--provider", "codex", "--account", "codex", "--tmux-session", "ok", "--pane", foreign)
	if code != exitUnauthorized {
		t.Fatal(code, out)
	}

	for task, want := range map[string][]string{
		"a": {"worker.dispatched", "worker.completed"},
		"b": {"worker.dispatched", "status=wait_timeout", "worker.blocked status=blocked"},
		"c": {"worker.dispatched", "status=pane_gone"},
	} {
		_, out := e.event("timeline", "--config", e.cfg, "--db", e.db, "--project", "demo", "--task", task)
		if strings.Count(out, "\n") != len(want) {
			t.Fatal(task, out)
		}
		rest := out
		for _, w := range want {
			var found bool
			if _, rest, found = strings.Cut(rest, w); !found {
				t.Fatal(task, w, out)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(sock, "forbidden")); err == nil {
		t.Fatal("claude was invoked")
	}
}
