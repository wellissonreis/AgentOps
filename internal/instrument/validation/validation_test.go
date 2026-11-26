package validation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

func setup(t *testing.T, policy string) (*store.Store, *config.Config, Spec) {
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root},
		ContentPolicy: policy, Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}}}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, cfg, Spec{Task: "AO-99", Attempt: "1", CWD: root, Provider: "claude", Account: "claude2"}
}

func completed(t *testing.T, st *store.Store, run string) (status string, meta map[string]any, content string) {
	t.Helper()
	var raw string
	err := st.DB().QueryRow(`SELECT e.status, e.payload_metadata, COALESCE(c.text,'') FROM events e
		LEFT JOIN contents c ON c.id=e.content_id WHERE e.kind='validation.completed'
		AND json_extract(e.payload_metadata,'$.run')=?`, run).Scan(&status, &raw, &content)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		t.Fatal(err)
	}
	var started int
	st.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE kind='validation.started' AND task_id='AO-99'
		AND correlation_id='AO-99/1' AND json_extract(payload_metadata,'$.run')=?`, run).Scan(&started)
	if started != 1 {
		t.Fatal("uncorrelated start", started)
	}
	return status, meta, content
}

func TestOutcomes(t *testing.T) {
	st, cfg, base := setup(t, config.PolicyContent)
	const secret = "hunter2SuperSecret"
	for name, c := range map[string]struct {
		script, status, reason string
		exit                   int
		timeout                time.Duration
	}{
		"ok":        {"echo fine", "passed", "", 0, 0},
		"fail":      {"echo password=" + secret + "; echo boom >&2; exit 3", "failed", "exit_code", 3, 0},
		"timeout":   {"echo slow; sleep 30", "timeout", "timeout", 124, 200 * time.Millisecond},
		"signalled": {"kill -INT $$", "unknown", "interrupted", 130, 0},
	} {
		s := base
		s.Name, s.Timeout, s.Command = name, c.timeout, []string{"sh", "-c", c.script}
		var live bytes.Buffer
		s.Output = &live
		r, err := Run(context.Background(), st, cfg, s)
		if err != nil || r.Status != c.status || r.Reason != c.reason || r.ExitCode != c.exit || r.Duration > 20*time.Second {
			t.Fatal(name, r, err)
		}
		status, meta, content := completed(t, st, r.Run)
		if status != c.status || meta["exit_code"] != float64(c.exit) || meta["check"] != name || meta["duration_ms"] == nil {
			t.Fatal(name, status, meta)
		}
		raw, _ := json.Marshal(meta)
		if strings.Contains(r.Summary+content+string(raw), secret) {
			t.Fatal(name, "secret persisted")
		}
		if name == "fail" && (!strings.Contains(content, "boom") || !strings.Contains(content, "REDACTED")) {
			t.Fatal(content)
		}
		if name == "ok" && (content != "" || r.Summary != "") {
			t.Fatal("success output stored")
		}
	}
}

func TestCancelNotStartedAndLimits(t *testing.T) {
	st, cfg, s := setup(t, config.PolicyMetadata)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	s.Command = []string{"sh", "-c", "sleep 30 & wait"}
	r, err := Run(ctx, st, cfg, s)
	if err != nil || r.Status != "unknown" || r.Reason != "interrupted" || r.Duration > 20*time.Second {
		t.Fatal(r, err)
	}
	completed(t, st, r.Run)

	s.Command = []string{"/nonexistent/tool"}
	if r, err = Run(context.Background(), st, cfg, s); err != nil || r.Reason != "start_error" || r.ExitCode != 127 {
		t.Fatal(r, err)
	}

	s.Command = []string{"sh", "-c", "i=0; while [ $i -lt 20000 ]; do echo line $i padding padding; i=$((i+1)); done; exit 1"}
	if r, err = Run(context.Background(), st, cfg, s); err != nil || r.OutputBytes < 400000 ||
		len(r.Summary) > summaryBytes || !strings.Contains(r.Summary, "line 19999") {
		t.Fatal(r.OutputBytes, len(r.Summary), err)
	}
	if _, _, content := completed(t, st, r.Run); content != "" {
		t.Fatal("content stored under metadata policy")
	}

	// Unauthorized: the command must not run.
	marker := filepath.Join(s.CWD, "ran")
	s.Account, s.Command = "other", []string{"touch", marker}
	if _, err := Run(context.Background(), st, cfg, s); !errors.Is(err, config.ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("unauthorized command ran")
	}
}

func TestMainRunsOnceWithRevision(t *testing.T) {
	_, cfg, s := setup(t, config.PolicyMetadata)
	dir := t.TempDir()
	cfgPath, db := filepath.Join(dir, "c.json"), filepath.Join(dir, "m.db")
	raw, _ := json.Marshal(cfg)
	os.WriteFile(cfgPath, raw, 0o600)
	if out, err := execGit(s.CWD, "init", "-q"); err != nil {
		t.Fatal(err, out)
	}
	var out, errOut bytes.Buffer
	code := Main(context.Background(), []string{"run", "--config", cfgPath, "--db", db, "--task", "AO-99",
		"--cwd", s.CWD, "--provider", "claude", "--account", "claude2", "--",
		"sh", "-c", "echo x >>count; exit 7"}, &out, &errOut)
	n, _ := os.ReadFile(filepath.Join(s.CWD, "count"))
	if code != 7 || string(n) != "x\n" || !strings.Contains(errOut.String(), "state_changed=true") {
		t.Fatal(code, string(n), errOut.String())
	}
}

func execGit(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return string(out), err
}
