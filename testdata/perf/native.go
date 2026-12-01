// Command native is the reference of the measurement harness: it imports the
// same copy with the SQLite store of the local tool, in a temporary database,
// and prints the report. usage: go run ./testdata/perf <data dir> [content policy]
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	data := args[0]
	raw, err := os.ReadFile(filepath.Join(data, "request.json"))
	if err != nil {
		return err
	}
	var c config.Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if len(args) > 1 {
		c.Projects[0].ContentPolicy = args[1]
	}
	cfg, err := config.New(c)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "agentops-perf-db-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	st, err := store.Open(ctx, filepath.Join(dir, "perf.db"), cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if _, err := claude.Import(ctx, st, cfg, claude.Source{ConfigDir: filepath.Join(data, "claude"), Account: "claude2"}); err != nil {
		return err
	}
	if _, err := codex.Import(ctx, st, codex.Options{Home: filepath.Join(data, "codex"), Account: "codex", Authorizer: cfg}); err != nil {
		return err
	}
	p := cfg.Projects[0]
	ds, err := metrics.Load(ctx, st.DB(), metrics.Filter{Project: p.Slug, Sources: p.Sources})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(metrics.Aggregate(ds))
}
