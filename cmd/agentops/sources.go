package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/store"
)

// claudeSource resolves the known Claude accounts. No other account is ever
// guessed.
func claudeSource(account string) (claude.Source, error) {
	src, err := claude.DefaultSource()
	if err != nil || account == src.Account {
		return src, err
	}
	if account != "claude" {
		return claude.Source{}, fmt.Errorf("no known configuration directory for account %q", account)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return claude.Source{}, err
	}
	return claude.Source{ConfigDir: filepath.Join(home, ".claude"), Account: account}, nil
}

// importSources reads every allowed provider/account once. Only the claude,
// claude2 and Codex directories are known; --claude-dir (claude2 only) and
// --codex-home override them. A failing source does not stop the others.
func importSources(ctx context.Context, stdout, stderr io.Writer, cfg *config.Config, st *store.Store, claudeDir, codexHome string) int {
	var sources []config.Source
	for _, p := range cfg.Projects {
		for _, s := range p.Sources {
			if !slices.Contains(sources, s) {
				sources = append(sources, s)
			}
		}
	}
	code := 0
	for _, s := range sources {
		name := s.Provider + "/" + s.Account
		var err error
		switch s.Provider {
		case claude.Provider:
			var src claude.Source
			if src, err = claudeSource(s.Account); err != nil {
				break
			}
			if claudeDir != "" && s.Account == "claude2" {
				src.ConfigDir = claudeDir
			}
			var sum claude.Summary
			sum, err = claude.Import(ctx, st, cfg, src)
			fmt.Fprintf(stdout, "%s: files=%d unchanged=%d inserted=%d duplicates=%d withheld=%d corrupt=%d oversized=%d unauthorized=%d rejected=%d skipped_files=%d\n",
				name, sum.Files, sum.Unchanged, sum.Inserted, sum.Duplicates, sum.Withheld, sum.Corrupt, sum.Oversized,
				sum.Unauthorized, sum.Rejected, sum.SkippedFiles)
		case "codex":
			var sum codex.Summary
			sum, err = codex.Import(ctx, st, codex.Options{Home: codexHome, Account: s.Account, Authorizer: cfg})
			fmt.Fprintf(stdout, "%s: files=%d unauthorized=%d failed=%d inserted=%d duplicates=%d withheld=%d corrupt=%d unknown=%d out_of_scope=%d resets=%d gaps=%d\n",
				name, sum.Files, sum.Unauthorized, sum.Failed, sum.Inserted, sum.Duplicates, sum.Withheld, sum.Corrupt,
				sum.Unknown, sum.OutOfScope, sum.Resets, sum.Gaps)
		default:
			err = fmt.Errorf("no adapter for this provider")
		}
		if err != nil {
			fmt.Fprintf(stderr, "error: import %s: %v\n", name, err)
			code = 1
		}
	}
	return code
}
