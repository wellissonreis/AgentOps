package validation

import (
	"context"
	"flag"
	"fmt"
	"io"

	"agentops/internal/config"
	"agentops/internal/instrument/git"
	"agentops/internal/store"
)

const usage = `usage:
  validation run --task T --cwd DIR --provider P --account A [--attempt N] [--agent NAME] [--name LABEL]
                 [--timeout 10m] -- COMMAND [ARGS...]
  validation git --cwd DIR --provider P --account A [--task T] [--range A..B] [--max N]
common: [--config FILE] [--db FILE]
exit: the command's code; 124 timeout; 125 wrapper or recording failure; 127 not started; 130 interrupted
`

const exitWrapper = 125

// Main is the command line of the package and returns the process exit code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "run" && args[0] != "git") {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var s Spec
	var o git.Options
	var cwd, provider, account, task string
	fl := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	fl.StringVar(&cwd, "cwd", "", "working directory")
	fl.StringVar(&provider, "provider", "", "provider")
	fl.StringVar(&account, "account", "", "account")
	fl.StringVar(&task, "task", "", "task id")
	if args[0] == "run" {
		fl.StringVar(&s.Attempt, "attempt", "", "attempt")
		fl.StringVar(&s.Agent, "agent", "", "agent")
		fl.StringVar(&s.Name, "name", "", "check label")
		fl.DurationVar(&s.Timeout, "timeout", 0, "time limit")
	} else {
		fl.StringVar(&o.Range, "range", "", "revision range")
		fl.IntVar(&o.Max, "max", 50, "maximum commits")
	}
	if err := fl.Parse(args[1:]); err != nil {
		return 2
	}
	if (args[0] == "run") == (fl.NArg() == 0) {
		fmt.Fprint(stderr, usage)
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "error:", err)
		return exitWrapper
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
	// Rejections happen before the database is created.
	if _, err := cfg.Authorize(cwd, provider, account); err != nil {
		return fail(err)
	}
	st, err := store.Open(ctx, *dbPath, cfg)
	if err != nil {
		return fail(fmt.Errorf("database: %w", err))
	}
	defer st.Close()

	if args[0] == "git" {
		o.CWD, o.Provider, o.Account, o.Task = cwd, provider, account, task
		r, err := git.Collect(ctx, st, cfg, o)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "commits=%d worktree_changes=%d inserted=%d duplicates=%d\n",
			r.Commits, r.WorktreeChanges, r.Inserted, r.Duplicates)
		return 0
	}
	s.CWD, s.Provider, s.Account, s.Task, s.Command, s.Output = cwd, provider, account, task, fl.Args(), stdout
	r, err := Run(ctx, st, cfg, s)
	if r.Status != "" {
		fmt.Fprintf(stderr, "validation run=%s status=%s exit=%d duration_ms=%d revision=%s state=%s state_changed=%t\n",
			r.Run, r.Status, r.ExitCode, r.Duration.Milliseconds(), r.Revision, r.State, r.StateChanged)
	}
	if err != nil {
		return fail(err)
	}
	return r.ExitCode
}
