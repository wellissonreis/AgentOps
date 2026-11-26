package main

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
	"os"
	"path/filepath"
	"syscall"

	"agentops/internal/store"
)

// parserVersion changes when the normalized JSONL parsing changes; the file is
// then read again and deduplication absorbs the repetition.
const parserVersion = "normalized-1"

const (
	batchSize = 500
	maxLine   = 1 << 20
	window    = 4096
)

type summary struct {
	Inserted, Duplicates, Corrupt, UnknownKind int
	Offset                                     int64 // committed offset
}

// importFile reads normalized events (one JSON object per line) from the stored
// cursor onwards. Each batch commits together with its cursor.
func importFile(ctx context.Context, st *store.Store, path string) (summary, error) {
	var sum summary
	path, err := filepath.Abs(path)
	if err != nil {
		return sum, err
	}
	// Check the type before opening: opening a FIFO would block.
	fi, err := os.Stat(path)
	if err != nil {
		return sum, err
	}
	if !fi.Mode().IsRegular() {
		return sum, errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	if fi, err = f.Stat(); err != nil {
		return sum, err
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return sum, errors.New("file identity unavailable")
	}
	identity := fmt.Sprintf("%d:%d", sys.Dev, sys.Ino)
	sourceID := "jsonl:" + path

	prev, err := st.Cursor(ctx, sourceID)
	if err != nil {
		return sum, err
	}
	var offset int64
	if prev != nil && prev.FileIdentity == identity && prev.ParserVersion == parserVersion && prev.Offset <= fi.Size() {
		fp, err := fingerprint(f, prev.Offset)
		if err != nil {
			return sum, err
		}
		if fp == prev.Fingerprint {
			offset = prev.Offset
		}
	}
	sum.Offset = offset
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return sum, err
	}

	r := bufio.NewReader(f)
	var events []store.Event
	var corrupt, unknown, lines int
	flush := func() error {
		if lines == 0 {
			return nil
		}
		fp, err := fingerprint(f, offset)
		if err != nil {
			return err
		}
		next := &store.Cursor{SourceID: sourceID, FileIdentity: identity, Offset: offset, Fingerprint: fp, ParserVersion: parserVersion}
		res, err := st.Apply(ctx, store.Batch{Events: events, Prev: prev, Next: next})
		if err != nil {
			return fmt.Errorf("batch starting at byte %d: %w", sum.Offset, err)
		}
		sum.Inserted += res.Inserted
		sum.Duplicates += res.Duplicates
		sum.Corrupt += corrupt
		sum.UnknownKind += unknown
		sum.Offset = offset
		prev, events, corrupt, unknown, lines = next, events[:0], 0, 0, 0
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		line, n, err := readLine(r)
		if err == io.EOF { // an unterminated tail is left for the next run
			return sum, flush()
		}
		if err != nil {
			return sum, err
		}
		start := offset
		offset += n
		lines++
		trimmed := bytes.TrimSpace(line)
		switch {
		case line == nil || (len(trimmed) > 0 && !json.Valid(trimmed)):
			corrupt++ // oversized, NUL bytes or broken JSON
		case len(trimmed) > 0:
			e, err := decode(trimmed)
			if err != nil {
				return sum, fmt.Errorf("line at byte %d: %w", start, err)
			}
			if e.Kind != "" && !store.KnownKind(e.Kind) {
				unknown++
				break
			}
			if e.NativeOffset == nil {
				e.NativeOffset = &start
			}
			if e.NativeID == "" {
				h := sha256.Sum256(trimmed)
				e.NativeID = fmt.Sprintf("line:%d:%s", start, hex.EncodeToString(h[:]))
			}
			events = append(events, e)
		}
		if lines >= batchSize {
			if err := flush(); err != nil {
				return sum, err
			}
		}
	}
}

// decode rejects unknown fields so that content cannot slip in unnoticed. The
// error never includes the line itself.
func decode(line []byte) (store.Event, error) {
	var e store.Event
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return e, fmt.Errorf("%w: not a normalized event (unknown field or wrong type)", store.ErrInvalidEvent)
	}
	return e, nil
}

// readLine returns the next newline-terminated line and its length. The slice
// is nil when the line exceeds maxLine. io.EOF means no complete line is left.
func readLine(r *bufio.Reader) ([]byte, int64, error) {
	line := []byte{}
	var n int64
	for {
		chunk, err := r.ReadSlice('\n')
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
