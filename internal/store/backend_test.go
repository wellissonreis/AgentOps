package store_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

// The memory store must keep exactly what the SQLite store keeps, as seen by
// the metrics and in the stored contents.
func TestMemoryMatchesSQLite(t *testing.T) {
	for name, c := range map[string]struct {
		policy string
		limits config.Privacy
	}{
		"metadata":      {config.PolicyMetadata, config.Privacy{}},
		"content":       {config.PolicyContent, config.Privacy{}},
		"content limit": {config.PolicyContent, config.Privacy{MaxContentBytes: 40, MaxStoredContentBytes: 120}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root, claudeDir, codexHome := filepath.Join(base, "demo-game"), filepath.Join(base, "claude"), filepath.Join(base, "codex")
			sources := []config.Source{{Provider: "claude", Account: "claude2"}, {Provider: "codex", Account: "codex"}}
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.New(config.Config{Privacy: c.limits,
				Projects: []config.Project{{Slug: "demo", Roots: []string{root}, Sources: sources, ContentPolicy: c.policy}}})
			if err != nil {
				t.Fatal(err)
			}
			put := func(path, fixture string) {
				b, err := os.ReadFile(filepath.Join("..", "..", "testdata", fixture))
				if err != nil {
					t.Fatal(err)
				}
				text := strings.NewReplacer("/home/example/repos/demo-game", root, "{{ROOT}}", root).Replace(string(b))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			project := filepath.Join(claudeDir, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(root, "-"))
			put(filepath.Join(project, "s1.jsonl"), "claude/session.jsonl")
			put(filepath.Join(project, "s1", "subagents", "agent-a.jsonl"), "claude/subagent.jsonl")
			for _, n := range []string{"main", "cumulative", "nousage", "outside", "rollout-synthetic"} {
				put(filepath.Join(codexHome, "sessions", "rollout-"+n+".jsonl"), "codex/"+n+".jsonl")
			}

			db, err := store.Open(ctx, filepath.Join(base, "db", "a.db"), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mem, err := store.NewMemory(cfg)
			if err != nil {
				t.Fatal(err)
			}
			run := func(sink store.Sink) (claude.Summary, codex.Summary) {
				cs, err := claude.Import(ctx, sink, cfg, claude.Source{ConfigDir: claudeDir, Account: "claude2"})
				if err != nil {
					t.Fatal(err)
				}
				xs, err := codex.Import(ctx, sink, codex.Options{Home: codexHome, Account: "codex", Authorizer: cfg})
				if err != nil {
					t.Fatal(err)
				}
				return cs, xs
			}
			dc, dx := run(db)
			mc, mx := run(mem)
			if dc != mc || dx != mx {
				t.Errorf("summaries differ\nsqlite: %+v %+v\nmemory: %+v %+v", dc, dx, mc, mx)
			}
			if again, x := run(mem); again.Inserted+x.Inserted != 0 {
				t.Errorf("reimport inserted %d+%d", again.Inserted, x.Inserted)
			}

			records := mem.Records()
			all := metrics.Filter{Project: "demo", Sources: sources}
			window, session, one := all, all, all
			window.Window = metrics.Window{From: time.Date(2026, 1, 1, 12, 0, 3, 0, time.UTC), To: time.Date(2026, 11, 20, 10, 0, 5, 0, time.UTC)}
			session.Session = "s-cum"
			one.Provider = "codex"
			for label, f := range map[string]metrics.Filter{"all": all, "window": window, "session": session, "provider": one} {
				want, err := metrics.Load(ctx, db.DB(), f)
				if err != nil {
					t.Fatal(err)
				}
				got, err := metrics.FromRecords(records, f)
				if err != nil {
					t.Fatal(err)
				}
				if len(want.Rows) == 0 || len(got.Rows) != len(want.Rows) || got.UndatedExcluded != want.UndatedExcluded {
					t.Fatalf("%s: rows %d/%d undated %d/%d", label, len(got.Rows), len(want.Rows), got.UndatedExcluded, want.UndatedExcluded)
				}
				for i := range want.Rows {
					want.Rows[i].IngestedAt, got.Rows[i].IngestedAt = "", ""
					if !reflect.DeepEqual(want.Rows[i], got.Rows[i]) {
						a, _ := json.Marshal(want.Rows[i])
						b, _ := json.Marshal(got.Rows[i])
						t.Fatalf("%s: row %d\nsqlite: %s\nmemory: %s", label, i, a, b)
					}
				}
			}

			var stored, kept []string
			rows, err := db.DB().Query(`SELECT id || '|' || sha256 || '|' || original_size || '|' ||
				COALESCE(redaction_flags,'') || '|' || text FROM contents`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var s string
				if err := rows.Scan(&s); err != nil {
					t.Fatal(err)
				}
				stored = append(stored, s)
			}
			for _, r := range records {
				if v := r.Content; v != nil {
					kept = append(kept, strings.Join([]string{r.EventID, v.SHA256, strconv.Itoa(v.OriginalSize),
						strings.Join(v.Flags, ","), v.Text}, "|"))
				}
			}
			slices.Sort(stored)
			slices.Sort(kept)
			if !slices.Equal(stored, kept) {
				t.Errorf("contents differ: sqlite %d, memory %d", len(stored), len(kept))
			}
			if (len(kept) > 0) != (c.policy == config.PolicyContent) {
				t.Errorf("contents kept: %d under %s", len(kept), c.policy)
			}
		})
	}
}
