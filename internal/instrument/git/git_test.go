package git

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

func sh(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (context.Context, string, *config.Config, *store.Store) {
	ctx := context.Background()
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root},
		ContentPolicy: config.PolicyMetadata, Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}}}
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return ctx, root, cfg, st
}

func count(t *testing.T, db *sql.DB, where string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT COUNT(*) FROM events WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCollect(t *testing.T) {
	ctx, root, cfg, st := setup(t)
	sh(t, root, "init", "-q")
	write(t, filepath.Join(root, "a.txt"), "1")
	sh(t, root, "add", ".")
	sh(t, root, "commit", "-qm", "AO-1 subject is not evidence")
	write(t, filepath.Join(root, "b c.txt"), "2")
	sh(t, root, "add", ".")
	sh(t, root, "commit", "-qm", "second", "-m", "Ficha: AO-2")
	write(t, filepath.Join(root, "d.txt"), "3")
	sh(t, root, "add", ".")
	sh(t, root, "commit", "-qm", "ambiguous", "-m", "Ficha: AO-2\nAgentOps-Task: AO-3")
	// Simultaneous staged, unstaged and untracked changes.
	write(t, filepath.Join(root, "a.txt"), "changed")
	write(t, filepath.Join(root, "staged.txt"), "s")
	sh(t, root, "add", "staged.txt")
	write(t, filepath.Join(root, "new.txt"), "n")

	index, _ := os.ReadFile(filepath.Join(root, ".git", "index"))
	o := Options{CWD: root, Provider: "claude", Account: "claude2"}
	r, err := Collect(ctx, st, cfg, o)
	if err != nil || r.Commits != 3 || r.WorktreeChanges != 3 || r.Inserted != 9 {
		t.Fatal(r, err)
	}
	if after, _ := os.ReadFile(filepath.Join(root, ".git", "index")); string(after) != string(index) {
		t.Error("index was modified")
	}
	for where, want := range map[string]int{
		`kind='git.commit' AND task_id IS NULL`:      2,
		`kind='git.commit' AND task_id='AO-2'`:       1,
		`kind='git.change' AND task_id='AO-2'`:       1,
		`task_id='AO-1' OR task_id='AO-3'`:           0,
		`payload_metadata LIKE '%"path":"b c.txt"%'`: 1,
	} {
		if n := count(t, st.DB(), where); n != want {
			t.Errorf("%s: %d, want %d", where, n, want)
		}
	}
	if r, err = Collect(ctx, st, cfg, o); err != nil || r.Inserted != 0 || r.Duplicates != 9 {
		t.Fatal(r, err)
	}

	// Content edits of an already dirty file change the state.
	s1, _ := Snapshot(ctx, root)
	write(t, filepath.Join(root, "a.txt"), "changed again")
	s2, _ := Snapshot(ctx, root)
	if s1.Revision != s2.Revision || s1.Fingerprint == s2.Fingerprint {
		t.Error("fingerprint did not follow content")
	}
	// Explicit task attributes worktree changes, not the default history.
	o.Task = "AO-9"
	if _, err := Collect(ctx, st, cfg, o); err != nil {
		t.Fatal(err)
	}
	if count(t, st.DB(), `task_id='AO-9' AND kind='git.commit'`) != 0 || count(t, st.DB(), `task_id='AO-9'`) != 3 {
		t.Error("explicit association leaked or missing")
	}
	o.Range = "--output=" + filepath.Join(root, "x")
	if _, err := Collect(ctx, st, cfg, o); err == nil {
		t.Error("option accepted as range")
	}
}

func TestRepositoryRootMustBeAuthorized(t *testing.T) {
	ctx, root, cfg, st := setup(t)
	if _, err := Collect(ctx, st, cfg, Options{CWD: root, Provider: "claude", Account: "claude2"}); !errors.Is(err, ErrNotRepository) {
		t.Fatal(err)
	}
	sh(t, root, "init", "-q")
	sub := filepath.Join(root, "sub")
	os.Mkdir(sub, 0o700)
	cfg.Projects[0].Roots = []string{sub}
	if _, err := Collect(ctx, st, cfg, Options{CWD: sub, Provider: "claude", Account: "claude2"}); !errors.Is(err, config.ErrUnauthorized) {
		t.Fatal(err)
	}
}
