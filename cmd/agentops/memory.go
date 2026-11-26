package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"agentops/internal/collect/memory"
	"agentops/internal/config"
	"agentops/internal/export"
	"agentops/internal/ingest/claude"
)

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// collectMemory gathers the opt-in AI-Memory evidence of the exported project:
// the database read-only and the injections found in claude transcripts. It is
// only used when the claude/claude2 source is allowed and selected.
func collectMemory(ctx context.Context, o *export.Options, db, claudeDir string) error {
	if db == "" && claudeDir == "" {
		return nil
	}
	i := slices.IndexFunc(o.Config.Projects, func(p config.Project) bool { return p.Slug == o.Project })
	if i < 0 {
		return nil // the export itself reports the unknown project
	}
	p := o.Config.Projects[i]
	src, err := claude.DefaultSource()
	if err != nil {
		return err
	}
	allowed := slices.Contains(p.Sources, config.Source{Provider: claude.Provider, Account: src.Account}) &&
		(o.Provider == "" || o.Provider == claude.Provider) && (o.Account == "" || o.Account == src.Account)
	if !allowed {
		return errors.New("AI-Memory evidence needs the claude/claude2 source in the selection")
	}
	if db != "" {
		// Roots are separate projects of AI-Memory; unknown ones are skipped.
		merged := memory.Report{Status: memory.Unavailable}
		for _, root := range p.Roots {
			r := memory.ReadStore(ctx, db, root)
			if r.Status != memory.OK {
				if merged.Status != memory.OK {
					merged.Reason = r.Reason
				}
				continue
			}
			merged.Status, merged.Reason, merged.SchemaVersion = memory.OK, "", r.SchemaVersion
			merged.Sessions = append(merged.Sessions, r.Sessions...)
		}
		o.Memory = &merged
	}
	if claudeDir != "" {
		injections, skipped, err := scanInjections(claudeDir, p.Roots)
		if err != nil {
			return fmt.Errorf("injections: %w", err)
		}
		o.Injections = injections
		if skipped > 0 {
			fmt.Fprintf(os.Stderr, "warning: %d unreadable transcript lines skipped\n", skipped)
		}
	}
	return nil
}

// scanInjections reads the transcripts (and subagents) of the directories that
// claude names after the roots. Links are not followed and the cwd of every
// record is checked again.
func scanInjections(claudeDir string, roots []string) ([]memory.Injection, int, error) {
	base := filepath.Join(claudeDir, "projects")
	dirs, err := os.ReadDir(base)
	if err != nil {
		return nil, 0, err
	}
	out := []memory.Injection{}
	seen := map[string]bool{}
	skipped := 0
	for _, root := range roots {
		name := nonAlnum.ReplaceAllString(root, "-")
		for _, d := range dirs {
			if !d.IsDir() || d.Name() != name && !strings.HasPrefix(d.Name(), name+"-") {
				continue
			}
			err := filepath.WalkDir(filepath.Join(base, d.Name()), func(path string, e fs.DirEntry, err error) error {
				if err != nil || !e.Type().IsRegular() || filepath.Ext(path) != ".jsonl" {
					return err
				}
				f, err := os.Open(path)
				if err != nil {
					return err
				}
				defer f.Close()
				found, bad, err := memory.ScanInjections(f, root)
				skipped += bad
				for _, in := range found {
					if !seen[in.NativeID] {
						seen[in.NativeID] = true
						out = append(out, in)
					}
				}
				return err
			})
			if err != nil {
				return nil, skipped, err
			}
		}
	}
	slices.SortFunc(out, func(a, b memory.Injection) int {
		if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
			return c
		}
		return strings.Compare(a.NativeID, b.NativeID)
	})
	return out, skipped, nil
}
