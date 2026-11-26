package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"
	_ "time/tzdata" // timezones without a system database

	"agentops/internal/config"
	"agentops/internal/export"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

type exportFlags struct {
	project, provider, account, session string
	period, from, to, timezone          string
	out, split, confirm                 string
	forensic                            bool
	memoryDB, claudeDir                 string
	limits                              export.Limits
}

func (x *exportFlags) register(fl *flag.FlagSet) {
	fl.StringVar(&x.project, "project", "", "project slug (optional with a single project)")
	fl.StringVar(&x.provider, "provider", "", "only this provider")
	fl.StringVar(&x.account, "account", "", "only this account label")
	fl.StringVar(&x.session, "session", "", "only this session id")
	fl.StringVar(&x.period, "period", "", "today (default), yesterday, 7d, 30d or all")
	fl.StringVar(&x.from, "from", "", "first day, YYYY-MM-DD")
	fl.StringVar(&x.to, "to", "", "last day (inclusive), YYYY-MM-DD")
	fl.StringVar(&x.timezone, "timezone", "America/Sao_Paulo", "timezone of days and periods")
	fl.StringVar(&x.out, "out", ".", "output directory")
	fl.StringVar(&x.split, "split", "", "one package per: day or session")
	fl.BoolVar(&x.forensic, "forensic", false, "include sanitized content (preview, then --confirm)")
	fl.StringVar(&x.memoryDB, "ai-memory-db", "", "AI-Memory SQLite file, read-only (forensic, opt-in)")
	fl.StringVar(&x.claudeDir, "claude-dir", "", "claude2 directory to measure AI-Memory injections (forensic, opt-in)")
	fl.StringVar(&x.confirm, "confirm", "", "token printed by the forensic preview")
	fl.IntVar(&x.limits.MaxEvents, "max-events", 0, "records per JSONL file (default 500000)")
	fl.Int64Var(&x.limits.MaxBytes, "max-bytes", 0, "uncompressed bytes per JSONL file (default 256 MiB)")
	fl.IntVar(&x.limits.MaxContentBytes, "max-content-bytes", 0, "bytes per content (default 64 KiB)")
}

// runExport returns 3 when a forensic export only printed its preview.
func runExport(ctx context.Context, stdout, stderr io.Writer, cfg *config.Config, st *store.Store, x exportFlags) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "error: export:", err)
		return 1
	}
	if x.project == "" {
		if len(cfg.Projects) != 1 {
			return fail(errors.New("--project is required"))
		}
		x.project = cfg.Projects[0].Slug
	}
	loc, err := time.LoadLocation(x.timezone)
	if err != nil {
		return fail(err)
	}
	label := x.period
	if x.from != "" || x.to != "" {
		label = x.from + "_" + x.to
	} else if label == "" {
		x.period, label = "today", "today"
	}
	now := time.Now()
	window, err := metrics.ResolvePeriod(x.period, x.from, x.to, now, loc)
	if err != nil {
		return fail(err)
	}
	o := export.Options{Config: cfg, DB: st.DB(), Project: x.project, Provider: x.provider, Account: x.account,
		Session: x.session, PeriodLabel: label, Window: window, Location: loc, Forensic: x.forensic, Confirm: x.confirm,
		Split: x.split, OutDir: x.out, Limits: x.limits, Now: now, Version: version}
	if x.forensic {
		if err := collectMemory(ctx, &o, x.memoryDB, x.claudeDir); err != nil {
			return fail(err)
		}
		p, err := export.MakePreview(ctx, o)
		if err != nil {
			return fail(err)
		}
		printPreview(stdout, p)
		if x.confirm != p.Token {
			fmt.Fprintf(stdout, "nothing written. Review the preview, then repeat the command with: --confirm %s\n", p.Token)
			return 3
		}
	}
	results, err := export.Write(ctx, o)
	for _, r := range results {
		fmt.Fprintf(stdout, "wrote %s bytes=%d events=%d sessions=%d omitted=%v\n",
			r.Path, r.Size, r.Manifest.Events, r.Manifest.Sessions, r.Manifest.Omitted)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

func printPreview(w io.Writer, p export.Preview) {
	fmt.Fprintf(w, "forensic preview: packages=%d events=%d sessions=%d first=%s last=%s\n",
		len(p.Packages), p.Events, p.Sessions, p.First, p.Last)
	fmt.Fprintf(w, "  sanitized contents=%d bytes=%d (uncompressed)\n", p.Contents, p.ContentBytes)
	fmt.Fprintf(w, "  instrumented tasks=%d instruction snapshots=%d memory injections=%d\n", p.Tasks, p.Instructions, p.Injections)
	for title, m := range map[string]map[string]int{"redactions": p.RedactionFlags, "withheld": p.Withheld} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			fmt.Fprintf(w, "  %s %s=%d\n", title, k, m[k])
		}
	}
	fmt.Fprintln(w, "  WARNING: prompts, responses and tool output are included; sanitization does not guarantee anonymization.")
}
