package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

// All data here is a labelled fixture in a temporary database.
func TestPurge(t *testing.T) {
	ctx := context.Background()
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := &config.Config{Database: filepath.Join(dir, "a.db"), Projects: []config.Project{{Slug: "FIXTURE",
		Roots: []string{root}, ContentPolicy: "content", Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}}}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	call := func(want int, args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(ctx, append([]string{"purge", "--config", cfgPath}, args...), &out, &errOut); code != want {
			t.Fatalf("%v: exit %d want %d: %s%s", args, code, want, out.String(), errOut.String())
		}
		return out.String() + errOut.String()
	}
	call(1, "--retain") // never creates a database
	if _, err := os.Stat(cfg.Database); err == nil {
		t.Fatal("database created")
	}

	st, err := store.Open(ctx, cfg.Database, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var events []store.Event
	for _, e := range [][3]string{{"old", "s-old", "2000-01-01T00:00:00Z"}, {"a", "s1", "2999-01-01T00:00:00Z"},
		{"b", "s2", "2999-01-02T00:00:00Z"}} {
		ts := e[2]
		events = append(events, store.Event{CWD: root, Provider: "claude", Account: "claude2", Source: "claude", Quality: "observed",
			NativeID: e[0], SourceSessionID: e[1], Kind: "message.user", Timestamp: &ts, Content: &store.Content{Text: "text " + e[0]}})
	}
	if _, err := st.Apply(ctx, store.Batch{Events: events}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	total := func() (n int) {
		t.Helper()
		db, err := readOnly(ctx, cfg.Database)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	call(2)
	call(2, "--retain", "--session", "s1")
	for _, args := range [][]string{{"--retain"}, {"--session", "s1"}, {"--project", "FIXTURE"}} {
		if out := call(3, args...); !strings.Contains(out, "nothing deleted") || total() != 3 {
			t.Fatal(args, out, total())
		}
	}
	call(1, "--session", "absent", "--yes")
	call(1, "--project", "absent", "--yes")
	if out := call(0, "--retain", "--yes"); !strings.Contains(out, "deleted events=1 contents=1 sessions=1") || total() != 2 {
		t.Fatal(out, total())
	}
	if out := call(0, "--session", "s1", "--yes"); total() != 1 {
		t.Fatal(out, total())
	}
	if out := call(0, "--project", "FIXTURE", "--yes"); total() != 0 {
		t.Fatal(out, total())
	}
}
