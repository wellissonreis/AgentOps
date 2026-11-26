package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentops/internal/collect/tmux"
	"agentops/internal/config"
	"agentops/internal/instrument"
	"agentops/internal/store"
)

const eventUsage = `usage:
  agentops event emit --kind K --task T --cwd DIR --provider P --account A [--attempt N] [--agent NAME] ... (emit -h)
  agentops event observe --task T --attempt N --agent NAME --cwd DIR --provider P --account A --tmux-session S --pane %N
                         [--allow-session S]... [--wait-timeout] [--no-record]
  agentops event check --cwd DIR --provider P --account A [--tmux-session S [--allow-session S]...]
  agentops event timeline --task T --project SLUG
common: [--config FILE] [--db FILE]; allowed tmux sessions also come from AGENTOPS_TMUX_SESSIONS (comma separated)
`

// Exit codes: 1 failure, 2 usage or invalid record, 3 not authorized.
const exitUnauthorized = 3

type optInt struct{ v **int64 }

func (o optInt) String() string { return "" }
func (o optInt) Set(s string) error {
	n, err := strconv.ParseInt(s, 10, 64)
	if err == nil {
		*o.v = &n
	}
	return err
}

func runEvent(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || !slices.Contains([]string{"emit", "observe", "check", "timeline"}, args[0]) {
		fmt.Fprint(stderr, eventUsage)
		return 2
	}
	action := args[0]
	fl := flag.NewFlagSet("event "+action, flag.ContinueOnError)
	fl.SetOutput(stderr)
	var r instrument.Record
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	project := fl.String("project", "", "project slug (timeline)")
	var sessions []string
	for _, s := range strings.Split(os.Getenv("AGENTOPS_TMUX_SESSIONS"), ",") {
		if s != "" {
			sessions = append(sessions, s)
		}
	}
	fl.Func("allow-session", "tmux session that may be observed (repeatable)", func(s string) error {
		sessions = append(sessions, s)
		return nil
	})
	waitTimeout := fl.Bool("wait-timeout", false, "record that a wait expired (observe)")
	noRecord := fl.Bool("no-record", false, "only print the pane state (observe)")
	for name, p := range map[string]*string{
		"kind": &r.Kind, "task": &r.Task, "attempt": &r.Attempt, "agent": &r.Agent, "cwd": &r.CWD,
		"provider": &r.Provider, "account": &r.Account, "source-session": &r.SourceSession, "model": &r.Model,
		"effort": &r.Effort, "pane": &r.Pane, "tmux-session": &r.TmuxSession, "status": &r.Status, "key": &r.Key,
		"time": &r.Time, "complexity": &r.Complexity, "strategy": &r.Strategy, "cause": &r.Cause, "reason": &r.Reason,
	} {
		fl.StringVar(p, name, "", name)
	}
	fl.StringVar(&r.Origin, "origin", "manual", "manual or script")
	fl.Var(optInt{&r.ExitCode}, "exit-code", "exit code")
	fl.Var(optInt{&r.ReportBytes}, "report-bytes", "size of the durable report")
	if err := fl.Parse(args[1:]); err != nil || fl.NArg() > 0 {
		return 2
	}

	fail := func(err error) int {
		fmt.Fprintln(stderr, "error:", err)
		switch {
		case errors.Is(err, config.ErrUnauthorized), errors.Is(err, tmux.ErrUnauthorized):
			return exitUnauthorized
		case errors.Is(err, instrument.ErrInvalid), errors.Is(err, store.ErrInvalidEvent):
			return 2
		}
		return 1
	}
	var err error
	if *cfgPath == "" {
		if *cfgPath, err = config.DefaultPath(); err != nil {
			return fail(err)
		}
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fail(fmt.Errorf("config: %w", err))
	}
	if *dbPath == "" {
		*dbPath = cfg.Database
	}
	if *dbPath == "" {
		if *dbPath, err = config.DefaultDatabase(); err != nil {
			return fail(err)
		}
	}

	switch action {
	case "check":
		p, err := cfg.Authorize(r.CWD, r.Provider, r.Account)
		if err != nil {
			return fail(err)
		}
		if r.TmuxSession != "" && !slices.Contains(sessions, r.TmuxSession) {
			return fail(fmt.Errorf("%w: session is not in the allowlist", tmux.ErrUnauthorized))
		}
		fmt.Fprintf(stdout, "project=%s\n", p.Slug)
		return 0
	case "observe":
		p, err := cfg.Authorize(r.CWD, r.Provider, r.Account)
		if err != nil {
			return fail(err)
		}
		tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		s, err := tmux.Inspect(tctx, tmux.Exec, sessions, r.TmuxSession, r.Pane)
		if err != nil {
			return fail(err)
		}
		// A live pane must itself be working inside the same project.
		if s.Status == tmux.Alive {
			q, err := cfg.Authorize(s.CWD, r.Provider, r.Account)
			if err != nil {
				return fail(err)
			}
			if q.Slug != p.Slug {
				return fail(fmt.Errorf("%w: pane belongs to another project", config.ErrUnauthorized))
			}
		}
		if *noRecord {
			fmt.Fprintf(stdout, "pane=%s\n", s.Status)
			return 0
		}
		r.Kind, r.Origin, r.Status, r.ExitCode = instrument.KindObserved, "tmux", s.Status, s.ExitStatus
		if *waitTimeout {
			r.Status, r.PaneState = "wait_timeout", strings.TrimPrefix(s.Status, "pane_")
			if r.Key == "" { // each expiry is its own occurrence
				r.Key = strconv.FormatInt(time.Now().UnixNano(), 10)
			}
		}
	}

	if action == "timeline" {
		i := slices.IndexFunc(cfg.Projects, func(p config.Project) bool { return p.Slug == *project })
		if i < 0 || r.Task == "" {
			fmt.Fprint(stderr, eventUsage)
			return 2
		}
		// Reading never creates a database.
		if _, err := os.Stat(*dbPath); err != nil {
			return fail(fmt.Errorf("database: %w", err))
		}
	} else {
		// Rejections happen before the database is created.
		p, err := cfg.Authorize(r.CWD, r.Provider, r.Account)
		if err != nil {
			return fail(err)
		}
		if _, err := r.Event(p.Slug, time.Now()); err != nil {
			return fail(err)
		}
	}
	st, err := store.Open(ctx, *dbPath, cfg)
	if err != nil {
		return fail(fmt.Errorf("database: %w", err))
	}
	defer st.Close()

	if action == "timeline" {
		i := slices.IndexFunc(cfg.Projects, func(p config.Project) bool { return p.Slug == *project })
		entries, err := instrument.Timeline(ctx, st, cfg.Projects[i], r.Task)
		if err != nil {
			return fail(err)
		}
		for _, e := range entries {
			fmt.Fprintf(stdout, "%s %s status=%s attempt=%s agent=%s id=%s\n",
				e.Time, e.Kind, e.Status, e.Attempt, e.Agent, e.EventID)
		}
		return 0
	}
	id, duplicate, err := instrument.Emit(ctx, st, cfg, r)
	if err != nil {
		return fail(err)
	}
	fmt.Fprintf(stdout, "kind=%s status=%s duplicate=%t id=%s\n", r.Kind, r.Status, duplicate, id)
	return 0
}
