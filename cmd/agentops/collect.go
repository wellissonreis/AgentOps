package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"agentops/internal/collect"
	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/store"
)

// runCollect runs the foreground collection loop. Nothing is installed: it
// stops with the process (SIGINT or SIGTERM).
func runCollect(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("collect", flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	claudeDir := fl.String("claude-dir", "", "claude2 configuration directory")
	codexHome := fl.String("codex-home", "", "Codex home")
	interval := fl.Duration("interval", 5*time.Second, "polling interval")
	maxBackoff := fl.Duration("max-backoff", 5*time.Minute, "longest delay after failures")
	healthPath := fl.String("health", "", "health file (default <database>.collect-health.json)")
	once := fl.Bool("once", false, "poll once and exit")
	status := fl.Bool("status", false, "print the health file and exit")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() > 0 || *interval <= 0 || *maxBackoff <= 0 {
		fmt.Fprintln(stderr, "usage: agentops collect [--interval D] [--once|--status] (collect -h)")
		return 2
	}
	fail := func(what string, err error) int {
		fmt.Fprintf(stderr, "error: %s: %v\n", what, err)
		return 1
	}
	var err error
	if *cfgPath == "" {
		if *cfgPath, err = config.DefaultPath(); err != nil {
			return fail("config", err)
		}
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fail("config", err)
	}
	if *dbPath == "" {
		*dbPath = cfg.Database
	}
	if *dbPath == "" {
		if *dbPath, err = config.DefaultDatabase(); err != nil {
			return fail("database", err)
		}
	}
	if *healthPath == "" {
		*healthPath = *dbPath + ".collect-health.json"
	}
	if *status {
		return collectStatus(stdout, stderr, *healthPath)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(ctx, *dbPath, cfg)
	if err != nil {
		return fail("database", err)
	}
	defer st.Close()
	sources, err := collectSources(st, cfg, *claudeDir, *codexHome)
	if err != nil {
		return fail("sources", err)
	}

	// Only changes of a source are logged, so an idle loop stays silent.
	seen := map[string][2]int{}
	report := func(h collect.Health) {
		for _, s := range h.Sources {
			now := [2]int{s.Imports, s.Errors}
			if seen[s.Name] == now {
				continue
			}
			seen[s.Name] = now
			fmt.Fprintf(stdout, "%s %s: state=%s files=%d inserted=%d duplicates=%d errors=%d lag=%.0fs\n",
				h.Updated.Format(time.RFC3339), s.Name, s.State, s.Files, s.Totals["inserted"], s.Totals["duplicates"],
				s.Errors, s.LagSeconds)
			if s.LastError != "" {
				fmt.Fprintf(stderr, "error: collect %s: %s\n", s.Name, s.LastError)
			}
		}
	}
	c := collect.New(sources, collect.Options{Interval: *interval, MaxBackoff: *maxBackoff,
		HealthPath: *healthPath, OnPoll: report})
	if !*once {
		if err := c.Run(ctx); err != nil {
			return fail("collect", err)
		}
		return 0
	}
	h := c.Poll(ctx)
	report(h)
	if err := c.Stop(); err != nil {
		return fail("health", err)
	}
	if slices.ContainsFunc(h.Sources, func(s collect.SourceHealth) bool { return s.State != "ok" }) {
		return 1
	}
	return 0
}

// collectSources follows the same provider/accounts as import: only claude2 and
// the Codex home are known and no other account is guessed.
func collectSources(st *store.Store, cfg *config.Config, claudeDir, codexHome string) ([]collect.Source, error) {
	var allowed []config.Source
	for _, p := range cfg.Projects {
		for _, s := range p.Sources {
			if !slices.Contains(allowed, s) {
				allowed = append(allowed, s)
			}
		}
	}
	var out []collect.Source
	for _, s := range allowed {
		switch s.Provider {
		case claude.Provider:
			src, err := claude.DefaultSource()
			if err != nil {
				return nil, err
			}
			if s.Account != src.Account {
				return nil, fmt.Errorf("claude/%s: only account %s is supported", s.Account, src.Account)
			}
			if claudeDir != "" {
				src.ConfigDir = claudeDir
			}
			out = append(out, collect.ClaudeSource(st, cfg, src))
		case "codex":
			home := codexHome
			if home == "" {
				var err error
				if home, err = codex.Home(); err != nil {
					return nil, err
				}
			}
			out = append(out, collect.CodexSource(st, cfg, home, s.Account))
		default:
			return nil, fmt.Errorf("%s/%s: no adapter for this provider", s.Provider, s.Account)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no sources configured")
	}
	return out, nil
}

// collectStatus exits 1 when a source is failing or the heartbeat of a running
// collector is stale (killed or stuck).
func collectStatus(stdout, stderr io.Writer, path string) int {
	h, err := collect.ReadHealth(path)
	if err != nil {
		fmt.Fprintln(stderr, "error: status:", err)
		return 1
	}
	b, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		fmt.Fprintln(stderr, "error: status:", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	stale := max(time.Duration(3*h.IntervalSeconds*float64(time.Second)), 30*time.Second)
	if h.State == "running" && time.Since(h.Updated) > stale {
		fmt.Fprintln(stderr, "warning: stale heartbeat: the collector is not running or is stuck in a long import")
		return 1
	}
	if slices.ContainsFunc(h.Sources, func(s collect.SourceHealth) bool { return s.State == "error" }) {
		return 1
	}
	return 0
}
