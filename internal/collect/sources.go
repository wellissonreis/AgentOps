package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/store"
)

type scanner struct {
	h    interface{ Write([]byte) (int, error) }
	snap Snapshot
}

// walk adds the regular files accepted by name. Symlinks are not followed.
func (s *scanner) walk(root string, accept func(name string) bool) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !accept(d.Name()) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		var dev, ino uint64
		if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
			dev, ino = uint64(sys.Dev), sys.Ino
		}
		fmt.Fprintf(s.h, "%q %d %d %d %d\n", path, dev, ino, fi.Size(), fi.ModTime().UnixNano())
		s.snap.Files++
		s.snap.Bytes += fi.Size()
		return nil
	})
}

func scan(f func(*scanner) error) (Snapshot, error) {
	h := sha256.New()
	s := &scanner{h: h}
	if err := f(s); err != nil {
		return Snapshot{}, err
	}
	s.snap.Signature = hex.EncodeToString(h.Sum(nil))
	return s.snap, nil
}

// nonAlnum is how Claude Code encodes a path into a project directory name.
var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ClaudeSource follows only the project directories of the allowed roots.
func ClaudeSource(st *store.Store, cfg *config.Config, src claude.Source) Source {
	allowed := config.Source{Provider: claude.Provider, Account: src.Account}
	var prefixes []string
	for _, p := range cfg.Projects {
		if slices.Contains(p.Sources, allowed) {
			for _, r := range p.Roots {
				prefixes = append(prefixes, nonAlnum.ReplaceAllString(r, "-"))
			}
		}
	}
	return Source{
		Name: claude.Provider + "/" + src.Account,
		Scan: func() (Snapshot, error) {
			return scan(func(s *scanner) error {
				base, err := filepath.EvalSymlinks(filepath.Join(src.ConfigDir, "projects"))
				if err != nil {
					return err
				}
				dirs, err := os.ReadDir(base)
				if err != nil {
					return err
				}
				for _, d := range dirs {
					if !d.IsDir() || !slices.ContainsFunc(prefixes, func(p string) bool {
						return d.Name() == p || strings.HasPrefix(d.Name(), p+"-")
					}) {
						continue
					}
					if err := s.walk(filepath.Join(base, d.Name()), func(n string) bool {
						return strings.HasSuffix(n, ".jsonl")
					}); err != nil {
						return err
					}
				}
				return nil
			})
		},
		Import: func(ctx context.Context) (Report, error) {
			s, err := claude.Import(ctx, st, cfg, src)
			return Report{
				Totals: map[string]int{"inserted": s.Inserted, "duplicates": s.Duplicates, "withheld": s.Withheld,
					"corrupt": s.Corrupt, "oversized": s.Oversized, "unauthorized_lines": s.Unauthorized, "rejected": s.Rejected},
				Coverage: map[string]int{"files": s.Files, "unchanged": s.Unchanged, "skipped_files": s.SkippedFiles},
			}, err
		},
	}
}

// CodexSource follows the rollout files. Which of them belong to an authorized
// project is decided by the importer.
func CodexSource(st *store.Store, authz store.Authorizer, home, account string) Source {
	return Source{
		Name: "codex/" + account,
		Scan: func() (Snapshot, error) {
			return scan(func(s *scanner) error {
				root, err := filepath.EvalSymlinks(filepath.Join(home, "sessions"))
				if err != nil {
					return err
				}
				return s.walk(root, func(n string) bool {
					return strings.HasPrefix(n, "rollout-") && strings.HasSuffix(n, ".jsonl")
				})
			})
		},
		Import: func(ctx context.Context) (Report, error) {
			s, err := codex.Import(ctx, st, codex.Options{Home: home, Account: account, Authorizer: authz})
			return Report{
				Totals: map[string]int{"inserted": s.Inserted, "duplicates": s.Duplicates, "withheld": s.Withheld,
					"corrupt": s.Corrupt, "unknown": s.Unknown, "out_of_scope": s.OutOfScope, "resets": s.Resets, "gaps": s.Gaps},
				Coverage: map[string]int{"files": s.Files, "unauthorized_files": s.Unauthorized, "failed_files": s.Failed},
			}, err
		},
	}
}
