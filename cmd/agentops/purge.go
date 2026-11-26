package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

const purgeUsage = "usage: agentops purge [--config FILE] [--db FILE] (--retain | --session ID | --project SLUG) [--yes]"

// storedLayout matches the timestamps written by the store.
const storedLayout = "2006-01-02T15:04:05.000000000Z"

// resolveSession accepts the internal or the source session id.
func resolveSession(ctx context.Context, db *sql.DB, id string) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM sessions WHERE id=? OR source_session_id=?`, id, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", err
		}
		found = append(found, s)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return "", errors.New("session not found")
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("session id is ambiguous; use an internal id: %v", found)
}

// runPurge deletes data from the database. Without --yes it only reads and
// prints what would be affected (exit code 3).
func runPurge(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("purge", flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	retain := fl.Bool("retain", false, "apply the configured retention (all projects)")
	session := fl.String("session", "", "delete one session (internal or source id)")
	project := fl.String("project", "", "delete everything of a project")
	yes := fl.Bool("yes", false, "delete; without it nothing changes")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	selected := 0
	for _, on := range []bool{*retain, *session != "", *project != ""} {
		if on {
			selected++
		}
	}
	if fl.NArg() > 0 || selected != 1 {
		fmt.Fprintln(stderr, purgeUsage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintln(stderr, "error: purge:", err)
		return 1
	}
	var err error
	if *cfgPath == "" {
		if *cfgPath, err = config.DefaultPath(); err != nil {
			return failed(err)
		}
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return failed(fmt.Errorf("config: %w", err))
	}
	if *dbPath == "" {
		*dbPath = cfg.Database
	}
	if *dbPath == "" {
		if *dbPath, err = config.DefaultDatabase(); err != nil {
			return failed(err)
		}
	}
	// Purge never creates a database.
	if _, err := os.Stat(*dbPath); err != nil {
		return failed(fmt.Errorf("database: %w", err))
	}
	ro, err := readOnly(ctx, *dbPath)
	if err != nil {
		return failed(fmt.Errorf("database: %w", err))
	}
	defer ro.Close()
	now := time.Now()
	count := func(label, query string, a ...any) error {
		var n int64
		if err := ro.QueryRowContext(ctx, query, a...).Scan(&n); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "  %s=%d\n", label, n)
		return nil
	}
	id := *session
	var preview error
	switch {
	case *retain:
		p := cfg.PrivacySettings()
		cutoff := func(days int) string { return now.UTC().AddDate(0, 0, -days).Format(storedLayout) }
		fmt.Fprintf(stdout, "retention: content %d days, metadata %d days (all projects)\n", p.ContentRetentionDays, p.MetadataRetentionDays)
		preview = errors.Join(
			count("events_expired", `SELECT COUNT(*) FROM events WHERE COALESCE(ts, ingested_at) < ?`, cutoff(p.MetadataRetentionDays)),
			count("events_losing_content", `SELECT COUNT(*) FROM events WHERE content_id IS NOT NULL AND COALESCE(ts, ingested_at) < ?`,
				cutoff(p.ContentRetentionDays)))
	case *session != "":
		if id, err = resolveSession(ctx, ro, *session); err != nil {
			return failed(err)
		}
		fmt.Fprintln(stdout, "session:", id)
		preview = count("events", `SELECT COUNT(*) FROM events WHERE session_id=?`, id)
	default:
		var n int
		if err := ro.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug=?`, *project).Scan(&n); err != nil {
			return failed(err)
		}
		if n == 0 {
			return failed(errors.New("project not found in the database"))
		}
		fmt.Fprintln(stdout, "project:", *project)
		const of = `(SELECT id FROM projects WHERE slug=?)`
		preview = errors.Join(count("events", `SELECT COUNT(*) FROM events WHERE project_id=`+of, *project),
			count("sessions", `SELECT COUNT(*) FROM sessions WHERE project_id=`+of, *project))
	}
	if preview != nil {
		return failed(preview)
	}
	if !*yes {
		fmt.Fprintln(stdout, "nothing deleted. Back up if needed, then repeat the command with --yes")
		return 3
	}
	// The compaction needs the database for itself.
	if err := ro.Close(); err != nil {
		return failed(err)
	}
	st, err := store.Open(ctx, *dbPath, cfg)
	if err != nil {
		return failed(fmt.Errorf("database: %w", err))
	}
	defer st.Close()
	var p store.Purged
	switch {
	case *retain:
		p, err = st.Retain(ctx, now)
	case *session != "":
		p, err = st.PurgeSession(ctx, id)
	default:
		p, err = st.PurgeProject(ctx, *project)
	}
	if err == nil || errors.Is(err, store.ErrResidue) {
		fmt.Fprintf(stdout, "deleted events=%d contents=%d sessions=%d projects=%d\n", p.Events, p.Contents, p.Sessions, p.Projects)
		fmt.Fprintln(stdout, "exported ZIPs, backups and source logs are not removed")
	}
	if errors.Is(err, store.ErrResidue) {
		return failed(fmt.Errorf("%w; stop serve/import and run the same command again", err))
	}
	if err != nil {
		return failed(err)
	}
	return 0
}
