// Package claude imports Claude Code transcripts (JSONL) into the store.
//
// Only <config dir>/projects/<encoded root>/<session>.jsonl and
// <session>/subagents/agent-*.jsonl of explicitly given sources are opened.
// Reasoning blocks, hook output, system prompt snapshots, cost-state totals and
// the tool-results directory are not collected.
package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"agentops/internal/config"
	"agentops/internal/privacy"
	"agentops/internal/store"
)

const (
	// Provider is the allowlist provider label of this adapter.
	Provider = "claude"

	sourceName    = "claude-code"
	parserVersion = "claude-1"
	semantics     = "claude:input_tokens+cache_creation+cache_read are disjoint;output includes thinking;per message.id"
	batchSize     = 500
	maxLine       = 8 << 20
	readSize      = 1 << 20
	window        = 4096
	maxField      = 256
)

// Source is one Claude Code configuration directory and its local account
// label. There is no discovery: only listed sources are read.
type Source struct {
	ConfigDir string
	Account   string
}

// DefaultSource is the claude2 configuration, the only one enabled by default.
func DefaultSource() (Source, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Source{}, err
	}
	return Source{ConfigDir: filepath.Join(home, ".claude-conta2"), Account: "claude2"}, nil
}

// Summary counts one import run.
type Summary struct {
	Files, Unchanged       int
	Inserted, Duplicates   int
	Withheld               int
	Corrupt, Oversized     int
	Unauthorized, Rejected int // lines outside the allowlist; events unusable
	SkippedFiles           int
}

// wrapReader is replaced by tests to count the bytes read from a source.
var wrapReader = func(f io.ReaderAt) io.ReaderAt { return f }

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// Import reads the transcripts of the projects that allow this source's account.
func Import(ctx context.Context, st store.Sink, cfg *config.Config, src Source) (Summary, error) {
	var sum Summary
	allowed := config.Source{Provider: Provider, Account: src.Account}
	var prefixes []string
	for _, p := range cfg.Projects {
		if slices.Contains(p.Sources, allowed) {
			for _, r := range p.Roots {
				prefixes = append(prefixes, nonAlnum.ReplaceAllString(r, "-"))
			}
		}
	}
	if len(prefixes) == 0 {
		return sum, fmt.Errorf("%w: no project allows %s account %q", config.ErrUnauthorized, Provider, src.Account)
	}
	base, err := filepath.EvalSymlinks(filepath.Join(src.ConfigDir, "projects"))
	if err != nil {
		return sum, err
	}
	dirs, err := os.ReadDir(base)
	if err != nil {
		return sum, err
	}
	authz := store.CachedAuthorizer(cfg) // for this run only
	for _, d := range dirs {
		// The encoded name only selects candidates; each line's cwd authorizes.
		if !d.IsDir() || !slices.ContainsFunc(prefixes, func(p string) bool {
			name := d.Name()
			// Encoded drive and UNC paths came from a case-insensitive filesystem.
			if (len(p) >= 3 && p[1:3] == "--") || strings.HasPrefix(p, "--") {
				name, p = strings.ToLower(name), strings.ToLower(p)
			}
			return name == p || strings.HasPrefix(name, p+"-")
		}) {
			continue
		}
		files, err := transcripts(filepath.Join(base, d.Name()), &sum)
		if err != nil {
			return sum, err
		}
		for _, path := range files {
			if err := importFile(ctx, st, authz, src, path, &sum); err != nil {
				return sum, fmt.Errorf("%s: %w", filepath.Base(path), err)
			}
		}
	}
	return sum, nil
}

// transcripts lists the regular transcript files of a project directory.
// Symlinks are never followed.
func transcripts(dir string, sum *Summary) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			// <session>/ and <session>/subagents/ only.
			if rel != "." && (len(parts) > 2 || (len(parts) == 2 && parts[1] != "subagents")) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".jsonl") ||
			!(len(parts) == 1 || (len(parts) == 3 && strings.HasPrefix(name, "agent-"))) {
			return nil
		}
		if !d.Type().IsRegular() || privacy.SensitivePath(path) {
			sum.SkippedFiles++
			return nil
		}
		out = append(out, path)
		return nil
	})
	return out, err
}

func importFile(ctx context.Context, st store.Sink, authz store.Authorizer, src Source, path string, sum *Summary) error {
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	sum.Files++
	data := wrapReader(f)
	identity := fmt.Sprintf("%d:%d", sys.Dev, sys.Ino)
	sourceID := Provider + ":" + src.Account + ":" + path

	prev, err := st.Cursor(ctx, sourceID)
	if err != nil {
		return err
	}
	var done int64 // bytes already committed
	var saved string
	if prev != nil && prev.FileIdentity == identity && prev.ParserVersion == parserVersion && prev.Offset <= fi.Size() {
		fp, err := fingerprint(data, prev.Offset)
		if err != nil {
			return err
		}
		if fp == prev.Fingerprint {
			done, saved = prev.Offset, prev.State
		}
	}
	if done == fi.Size() {
		sum.Unchanged++
		return nil
	}

	// With a saved state only the new bytes are read. Without it the whole file
	// is parsed so that tool results find the call (and file path) that precedes
	// the cursor; only new lines are emitted.
	p := &parser{account: src.Account, tools: map[string]tool{}, usage: map[string]bool{}}
	var offset int64
	if p.restore(saved) {
		offset = done
	}
	// A large buffer: under js every read crosses into the host.
	r := bufio.NewReaderSize(io.NewSectionReader(data, offset, math.MaxInt64-offset), int(min(max(fi.Size()-offset, window), readSize)))
	var events []store.Event
	flush := func() error {
		if offset <= done {
			return nil
		}
		fp, err := fingerprint(data, offset)
		if err != nil {
			return err
		}
		next := &store.Cursor{SourceID: sourceID, FileIdentity: identity, Offset: offset, Fingerprint: fp, ParserVersion: parserVersion, State: p.save(st)}
		res, err := st.Apply(ctx, store.Batch{Events: events, Prev: prev, Next: next})
		if err != nil {
			return err
		}
		sum.Inserted += res.Inserted
		sum.Duplicates += res.Duplicates
		sum.Withheld += res.Withheld
		prev, done, events = next, offset, events[:0]
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, n, err := readLine(r)
		if err == io.EOF { // an unterminated tail is left for the next run
			return flush()
		}
		if err != nil {
			return err
		}
		start := offset
		offset += n
		fresh := start >= done
		trimmed := bytes.TrimSpace(line)
		if line == nil {
			if fresh {
				sum.Oversized++
			}
		} else if len(trimmed) > 0 {
			var rec record
			if json.Unmarshal(trimmed, &rec) != nil {
				if fresh {
					sum.Corrupt++
				}
				continue
			}
			evs := p.parse(&rec)
			if fresh && len(evs) > 0 {
				// Every event of a line shares its cwd.
				if _, err := authz.Authorize(rec.CWD, Provider, src.Account); err != nil {
					sum.Unauthorized++
				} else {
					for _, e := range evs {
						if !usable(&e) {
							sum.Rejected++
							continue
						}
						e.NativeOffset = &start
						events = append(events, e)
					}
				}
			}
		}
		if len(events) >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
}

var secretCheck, _ = privacy.New(nil)

// usable drops events the store would reject, so one bad line cannot block the
// rest of the file.
func usable(e *store.Event) bool {
	if e.Timestamp != nil && !validTime(*e.Timestamp) {
		e.Timestamp, e.Quality = nil, "unknown"
	}
	for _, v := range []string{e.SourceVersion, e.SourceSessionID, e.NativeID, e.CorrelationID, e.ParentID} {
		if len(v) > maxField || secretCheck.HasSecret(v) {
			return false
		}
	}
	for _, v := range []*string{&e.Agent, &e.Model, &e.ReasoningEffort, &e.Status} {
		*v = clip(*v)
	}
	for k, v := range e.PayloadMetadata {
		if s, ok := v.(string); ok {
			e.PayloadMetadata[k] = clip(s)
		}
	}
	return e.NativeID != ""
}

func clip(s string) string {
	if len(s) <= maxField {
		return s
	}
	return strings.ToValidUTF8(s[:maxField], "")
}

// readLine returns the next newline-terminated line and its length. The slice
// is nil when the line exceeds maxLine. It may point into the reader's buffer:
// it is valid only until the next call. io.EOF means no complete line is left.
func readLine(r *bufio.Reader) ([]byte, int64, error) {
	chunk, err := r.ReadSlice('\n')
	if err != bufio.ErrBufferFull && len(chunk) > 0 && len(chunk) <= maxLine {
		return chunk, int64(len(chunk)), err // the whole line, without a copy
	}
	line := []byte{}
	var n int64
	for {
		n += int64(len(chunk))
		if line != nil {
			if len(line)+len(chunk) > maxLine {
				line = nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err != bufio.ErrBufferFull {
			return line, n, err
		}
		chunk, err = r.ReadSlice('\n')
	}
}

// fingerprint hashes the first and last window of the consumed prefix.
func fingerprint(f io.ReaderAt, offset int64) (string, error) {
	h := sha256.New()
	size := min(offset, window)
	for _, start := range []int64{0, offset - size} {
		if _, err := io.Copy(h, io.NewSectionReader(f, start, size)); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
