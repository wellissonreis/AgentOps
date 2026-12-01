package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/store"
)

// Progress describes one run. The totals are the logs the importers will visit
// in this run; BytesDone grows with each file and each committed batch.
type Progress struct {
	Source     string `json:"source"` // "claude", "codex" or "report"
	FilesDone  int    `json:"files_done"`
	FilesTotal int    `json:"files_total"`
	BytesDone  int64  `json:"bytes_done"`
	BytesTotal int64  `json:"bytes_total"`
}

const progressEvery = 200 * time.Millisecond

// tracker observes the import through the store calls, so the importers and
// their results stay as they are: Cursor is asked once at the start of each
// file and Apply tells how far into it the committed lines go.
type tracker struct {
	store.Sink
	emit  func(Progress)
	p     Progress
	sizes map[string]int64 // by cursor source id
	cur   string           // file being read
	read  int64            // bytes of cur already counted
	last  time.Time
}

func newTracker(st store.Sink, cfg *config.Config, req Request, emit func(Progress)) *tracker {
	t := &tracker{Sink: st, emit: emit, sizes: map[string]int64{}}
	if req.ClaudeDir != "" {
		t.listClaude(cfg, req.ClaudeDir, req.ClaudeAccount)
	}
	if req.CodexHome != "" {
		t.listCodex(req.CodexHome)
	}
	t.p.FilesTotal = len(t.sizes)
	for _, n := range t.sizes {
		t.p.BytesTotal += n
	}
	return t
}

func (t *tracker) add(id string, d fs.DirEntry) {
	if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
		t.sizes[id] = info.Size()
	}
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// listClaude mirrors the selection of claude.Import. A difference only makes
// the totals of the bar inexact; listing errors are reported by the import.
func (t *tracker) listClaude(cfg *config.Config, dir, account string) {
	allowed := config.Source{Provider: claude.Provider, Account: account}
	var prefixes []string
	for _, p := range cfg.Projects {
		if slices.Contains(p.Sources, allowed) {
			for _, r := range p.Roots {
				prefixes = append(prefixes, nonAlnum.ReplaceAllString(r, "-"))
			}
		}
	}
	base, err := filepath.EvalSymlinks(filepath.Join(dir, "projects"))
	if err != nil {
		return
	}
	dirs, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, d := range dirs {
		if !d.IsDir() || !slices.ContainsFunc(prefixes, func(p string) bool {
			name := d.Name()
			if (len(p) >= 3 && p[1:3] == "--") || strings.HasPrefix(p, "--") {
				name, p = strings.ToLower(name), strings.ToLower(p)
			}
			return name == p || strings.HasPrefix(name, p+"-")
		}) {
			continue
		}
		root := filepath.Join(base, d.Name())
		filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if e.IsDir() {
				if rel != "." && (len(parts) > 2 || (len(parts) == 2 && parts[1] != "subagents")) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(e.Name(), ".jsonl") && (len(parts) == 1 || (len(parts) == 3 && strings.HasPrefix(e.Name(), "agent-"))) {
				t.add(claude.Provider+":"+account+":"+path, e)
			}
			return nil
		})
	}
}

func (t *tracker) listCodex(home string) {
	root, err := filepath.EvalSymlinks(filepath.Join(home, "sessions"))
	if err != nil {
		return
	}
	filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.HasPrefix(e.Name(), "rollout-") && strings.HasSuffix(e.Name(), ".jsonl") {
			t.add("codex:"+path, e)
		}
		return nil
	})
}

// count moves the byte position of the current file forward.
func (t *tracker) count(offset int64) {
	if offset = min(offset, t.sizes[t.cur]); offset > t.read {
		t.p.BytesDone += offset - t.read
		t.read = offset
	}
}

// finish closes the current file, whatever stopped its reading.
func (t *tracker) finish() {
	if t.cur == "" {
		return
	}
	t.count(t.sizes[t.cur])
	t.p.FilesDone++
	t.cur = ""
}

func (t *tracker) send(now bool) {
	if now || time.Since(t.last) >= progressEvery {
		t.emit(t.p)
		t.last = time.Now()
	}
}

// start announces a source; done closes it.
func (t *tracker) start(source string) {
	t.p.Source = source
	t.send(true)
}

func (t *tracker) done() {
	t.finish()
	t.send(true)
}

// report is the aggregation, after every file was visited or skipped.
func (t *tracker) report() {
	t.p.FilesDone, t.p.BytesDone = t.p.FilesTotal, t.p.BytesTotal
	t.start("report")
}

func (t *tracker) Cursor(ctx context.Context, sourceID string) (*store.Cursor, error) {
	t.finish()
	if _, ok := t.sizes[sourceID]; ok {
		t.cur, t.read = sourceID, 0
	}
	t.send(false)
	return t.Sink.Cursor(ctx, sourceID)
}

func (t *tracker) Apply(ctx context.Context, b store.Batch) (store.Result, error) {
	res, err := t.Sink.Apply(ctx, b)
	if err == nil && b.Next != nil && b.Next.SourceID == t.cur {
		t.count(b.Next.Offset)
		t.send(false)
	}
	return res, err
}
