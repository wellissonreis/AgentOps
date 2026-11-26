// Command agentops is the local collector CLI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"agentops/internal/config"
	"agentops/internal/instrument/validation"
	"agentops/internal/store"
)

var version = "0.1.0-dev"

const usageText = `usage:
  agentops doctor [--config FILE] [--db FILE]
  agentops import [--config FILE] [--db FILE] [--claude-dir DIR] [--codex-home DIR]
  agentops import [--config FILE] [--db FILE] EVENTS.jsonl
  agentops export [--config FILE] [--db FILE] [--period today|yesterday|7d|30d|all] [--out DIR] ... (export -h)
  agentops event emit|observe|check|timeline ... (event -h)
  agentops collect ... (collect -h)
  agentops validation run|git ... (validation)
  agentops serve [--config FILE] [--db FILE] [--addr 127.0.0.1:8787] [--web web/dist] [--alerts FILE]
  agentops purge [--config FILE] [--db FILE] (--retain | --session ID | --project SLUG) [--yes]
`

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "event" {
		return runEvent(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "serve" {
		return runServe(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "purge" {
		return runPurge(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "collect" {
		return runCollect(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "validation" {
		// An interrupted command is still recorded.
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		return validation.Main(ctx, args[1:], stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "doctor" && args[0] != "import" && args[0] != "export") {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	fl := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	var claudeDir, codexHome string
	var x exportFlags
	switch args[0] {
	case "import":
		fl.StringVar(&claudeDir, "claude-dir", "", "claude2 configuration directory")
		fl.StringVar(&codexHome, "codex-home", "", "Codex home")
	case "export":
		x.register(fl)
	}
	if err := fl.Parse(args[1:]); err != nil {
		return 2
	}
	maxArgs := 0
	if args[0] == "import" {
		maxArgs = 1
	}
	if fl.NArg() > maxArgs {
		fmt.Fprint(stderr, usageText)
		return 2
	}

	var err error
	if *cfgPath == "" {
		if *cfgPath, err = config.DefaultPath(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}
	cfg, cfgErr := config.Load(*cfgPath)
	if *dbPath == "" && cfg != nil {
		*dbPath = cfg.Database
	}
	if *dbPath == "" {
		if *dbPath, err = config.DefaultDatabase(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}

	if args[0] == "doctor" {
		return doctor(ctx, stdout, *cfgPath, *dbPath, cfg, cfgErr)
	}
	if cfgErr != nil {
		fmt.Fprintln(stderr, "error: config:", cfgErr)
		return 1
	}
	if args[0] == "export" {
		// Export never creates a database.
		if _, err := os.Stat(*dbPath); err != nil {
			fmt.Fprintln(stderr, "error: database:", err)
			return 1
		}
	}
	st, err := store.Open(ctx, *dbPath, cfg)
	if err != nil {
		fmt.Fprintln(stderr, "error: database:", err)
		return 1
	}
	defer st.Close()
	if args[0] == "export" {
		return runExport(ctx, stdout, stderr, cfg, st, x)
	}
	if fl.NArg() == 0 {
		return importSources(ctx, stdout, stderr, cfg, st, claudeDir, codexHome)
	}
	sum, err := importFile(ctx, st, fl.Arg(0))
	// Printed on failure too: earlier batches remain committed.
	fmt.Fprintf(stdout, "inserted=%d duplicates=%d skipped_corrupt=%d skipped_unknown_kind=%d offset=%d\n",
		sum.Inserted, sum.Duplicates, sum.Corrupt, sum.UnknownKind, sum.Offset)
	if err != nil {
		fmt.Fprintln(stderr, "error: import:", err)
		return 1
	}
	return 0
}

// doctor is read-only and prints only versions, paths, labels and counts.
func doctor(ctx context.Context, w io.Writer, cfgPath, dbPath string, cfg *config.Config, cfgErr error) int {
	code := 0
	fmt.Fprintf(w, "agentops %s (%s %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(w, "config: %s\n", cfgPath)
	switch {
	case errors.Is(cfgErr, fs.ErrNotExist):
		fmt.Fprintln(w, "  status: missing")
		code = 1
	case cfgErr != nil:
		fmt.Fprintf(w, "  status: invalid: %v\n", cfgErr)
		code = 1
	default:
		fmt.Fprintln(w, "  status: ok")
		for _, p := range cfg.Projects {
			fmt.Fprintf(w, "  project %s (content_policy=%s)\n", p.Slug, p.ContentPolicy)
			for _, r := range p.Roots {
				state := "ok"
				if fi, err := os.Stat(r); err != nil || !fi.IsDir() {
					state = "unavailable"
				}
				fmt.Fprintf(w, "    root %s: %s\n", r, state)
			}
			for _, s := range p.Sources {
				fmt.Fprintf(w, "    source %s/%s\n", s.Provider, s.Account)
			}
		}
	}
	fmt.Fprintf(w, "database: %s\n", dbPath)
	st, err := store.Inspect(ctx, dbPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintln(w, "  status: not initialized (created on first import)")
	case err != nil:
		fmt.Fprintf(w, "  status: error: %v\n", err)
		code = 1
	default:
		state := "ok"
		if st.SchemaVersion < st.Latest {
			state = "migration pending"
		} else if st.SchemaVersion > st.Latest {
			state, code = "newer than this binary", 1
		}
		fmt.Fprintf(w, "  status: %s (schema %d/%d, sqlite %s)\n", state, st.SchemaVersion, st.Latest, st.SQLiteVersion)
		fmt.Fprintf(w, "  events=%d sessions=%d cursors=%d\n", st.Events, st.Sessions, st.Cursor)
	}
	return code
}
