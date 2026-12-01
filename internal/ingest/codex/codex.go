// Package codex imports Codex CLI rollout files
// (<home>/sessions/YYYY/MM/DD/rollout-*.jsonl) into the store. Files are only
// read; nothing else under the Codex home is opened.
//
// Sources, one per concept, so that nothing is counted twice:
//   - messages: event_msg/item_completed UserMessage and AgentMessage;
//   - tool calls: response_item (function|custom_tool)_call and _output
//     (payload_metadata level="call");
//   - shell commands and file changes inside a call: item_completed
//     CommandExecution and FileChange (level="item");
//   - usage: token_usage_record (delta per response). Files without it fall
//     back to deltas of the cumulative token_count;
//   - quota: token_count.rate_limits, as usage.reported without a usage row.
//
// Reasoning, base instructions, developer messages and world state are never
// read into events.
//
// Content: command output is stored at the item level only, where the files it
// read are known. The output of a call that ran commands is withheld, because
// it repeats that text without saying where it came from.
//
// The compaction records (compacted, context_compacted) were absent from the
// observed sample; their handling follows the expected format and is
// unverified.
package codex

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
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"agentops/internal/store"
)

const (
	source        = "codex-rollout"
	provider      = "codex"
	parserVersion = "codex-1"
	batchLines    = 500
	maxLine       = 16 << 20 // observed lines exceed 1 MiB
	readSize      = 1 << 20
	window        = 4096
)

// Options selects what to import. Authorizer must be the one of the store.
type Options struct {
	Home       string // Codex home; empty means $CODEX_HOME or ~/.codex
	Account    string // local account label, as in the project sources
	Authorizer store.Authorizer
}

// Summary counts one run. Corrupt, Unknown, OutOfScope, Resets and Gaps refer
// to lines read in this run only.
type Summary struct {
	Files        int // rollout files found
	Unauthorized int // files outside the allowlist or without session metadata
	Failed       int // files that stopped with an error

	Inserted, Duplicates, Withheld int

	Corrupt    int // unreadable lines
	Unknown    int // record types this parser does not know
	OutOfScope int // records of an authorized file produced in an unauthorized cwd
	Resets     int // cumulative counters that went backwards
	Gaps       int // usage that could not be attributed to a sample
}

// Home returns the effective Codex home.
func Home() (string, error) {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return filepath.Abs(h)
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".codex"), nil
}

// wrapReader is replaced by tests to count the bytes read from a source.
var wrapReader = func(f io.ReaderAt) io.ReaderAt { return f }

// Import reads every rollout from its stored cursor. A failing file does not
// stop the others; the errors are joined.
func Import(ctx context.Context, st store.Sink, o Options) (Summary, error) {
	var sum Summary
	if o.Authorizer == nil || o.Account == "" {
		return sum, errors.New("codex: authorizer and account are required")
	}
	if o.Home == "" {
		h, err := Home()
		if err != nil {
			return sum, err
		}
		o.Home = h
	}
	root, err := filepath.EvalSymlinks(filepath.Join(o.Home, "sessions"))
	if err != nil {
		return sum, fmt.Errorf("codex sessions: %w", err)
	}
	o.Authorizer = store.CachedAuthorizer(o.Authorizer) // for this run only
	var errs []error
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Symlinks are not regular entries: nothing can escape the root.
		if !d.Type().IsRegular() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		sum.Files++
		if err := importFile(ctx, st, o, path, &sum); err != nil {
			sum.Failed++
			errs = append(errs, fmt.Errorf("%s: %w", d.Name(), err))
		}
		return nil
	})
	return sum, errors.Join(append(errs, err)...)
}

func importFile(ctx context.Context, st store.Sink, o Options, path string, sum *Summary) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("file identity unavailable")
	}
	data := wrapReader(f)
	identity := fmt.Sprintf("%d:%d", sys.Dev, sys.Ino)
	// Only what exists now is read; a live file is continued in the next run.
	size := fi.Size()

	sourceID := "codex:" + path
	prev, err := st.Cursor(ctx, sourceID)
	if err != nil {
		return err
	}
	var done int64 // lines before it were already emitted
	var saved string
	if prev != nil && prev.FileIdentity == identity && prev.ParserVersion == parserVersion && prev.Offset <= size {
		fp, err := fingerprint(data, prev.Offset)
		if err != nil {
			return err
		}
		if fp == prev.Fingerprint {
			done, saved = prev.Offset, prev.State
		}
	}

	// With a saved state reading starts at the cursor. Without it the lines
	// before the cursor are replayed to rebuild the state.
	p := &parser{o: o, sum: sum}
	var start int64
	if p.restore(saved) {
		if !p.authorized(p.m.CWD) {
			sum.Unauthorized++
			return nil
		}
		start = done
	} else {
		// The session metadata is the first record and decides the scope.
		first, _, err := readLine(bufio.NewReader(io.NewSectionReader(data, 0, size)))
		if err != nil && err != io.EOF {
			return err
		}
		if !p.open(first) {
			sum.Unauthorized++
			return nil
		}
	}
	if done == size {
		return nil
	}
	// A large buffer: under js every read crosses into the host.
	bufSize := int(min(max(size-start, window), readSize))
	records, compacted, err := scan(bufio.NewReaderSize(io.NewSectionReader(data, start, size-start), bufSize))
	if err != nil {
		return err
	}
	p.hasRecords, p.hasCompacted = p.hasRecords || records, p.hasCompacted || compacted

	r := bufio.NewReaderSize(io.NewSectionReader(data, start, size-start), bufSize)
	offset := start
	var lines int
	flush := func() error {
		if lines == 0 {
			return nil
		}
		fp, err := fingerprint(data, offset)
		if err != nil {
			return err
		}
		next := &store.Cursor{SourceID: sourceID, FileIdentity: identity, Offset: offset, Fingerprint: fp, ParserVersion: parserVersion, State: p.save(st)}
		res, err := st.Apply(ctx, store.Batch{Events: p.events, Prev: prev, Next: next})
		if err != nil {
			return err
		}
		sum.Inserted += res.Inserted
		sum.Duplicates += res.Duplicates
		sum.Withheld += res.Withheld
		prev, p.events, lines = next, p.events[:0], 0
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
		p.emit = start >= done
		p.line(line, start)
		if p.emit {
			if lines++; lines >= batchLines {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}

// scan reports which optional record types the lines hold, which decides the
// canonical source of usage and of compactions.
func scan(br *bufio.Reader) (records, compacted bool, err error) {
	for {
		line, _, err := readLine(br)
		if err == io.EOF {
			return records, compacted, nil
		}
		if err != nil {
			return false, false, err
		}
		hasRec := bytes.Contains(line, []byte(`"token_usage_record"`))
		hasComp := bytes.Contains(line, []byte(`"compacted"`))
		if !hasRec && !hasComp {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &head) == nil {
			records = records || head.Type == "token_usage_record"
			compacted = compacted || head.Type == "compacted"
		}
	}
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
