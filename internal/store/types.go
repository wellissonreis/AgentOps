// Package store persists normalized events. The rules (authorization,
// validation, sanitization and deduplication) are shared by every backend: the
// SQLite one (not built for js) and Memory.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentops/internal/config"
)

// timeLayout is fixed width so that text comparison equals time comparison.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// Authorizer decides which project, if any, may receive an event.
type Authorizer interface {
	Authorize(cwd, provider, account string) (config.Project, error)
}

// Sink is what an importer needs from a backend.
type Sink interface {
	// Cursor returns the stored cursor, or nil if there is none.
	Cursor(ctx context.Context, sourceID string) (*Cursor, error)
	// Apply persists events and cursor atomically.
	Apply(ctx context.Context, b Batch) (Result, error)
	// Persistable reports whether none of the values looks like a secret.
	Persistable(values ...string) bool
}

// Errors returned by Apply. A failed Apply persists nothing.
var (
	ErrInvalidEvent   = errors.New("invalid event")
	ErrCursorConflict = errors.New("cursor changed since it was read")
)

var kinds = strings.Fields(`message.user message.agent message.briefing message.handoff
	tool.started tool.completed usage.reported session.started session.compacted session.closed
	task.created task.classified planning.started planning.completed worker.dispatched worker.started
	worker.completed worker.blocked worker.failed validation.started validation.completed
	review.started review.completed human.intervention task.reopened task.accepted task.failed
	memory.retrieved memory.changed git.commit git.change tmux.observed`)

var qualities = []string{"observed", "derived", "estimated", "unknown"}

// KnownKind reports whether kind is part of the event contract.
func KnownKind(kind string) bool { return slices.Contains(kinds, kind) }

// Content is text to be sanitized. Path declares the file it was read from, so
// that authentication and unauthorized files are excluded.
type Content struct {
	Text string `json:"text"`
	Path string `json:"path"`
}

// Metadata keys added when content is not stored.
const (
	metaWithheld = "agentops_content_withheld"
	metaBytes    = "agentops_content_bytes"
)

const (
	maxFieldBytes    = 256
	maxMetadataBytes = 4096
)

// Usage is a token sample. Nil means unavailable, never zero.
type Usage struct {
	InputTotal      *int64 `json:"input_total"`
	InputUncached   *int64 `json:"input_uncached"`
	CacheRead       *int64 `json:"cache_read"`
	CacheWrite      *int64 `json:"cache_write"`
	OutputTotal     *int64 `json:"output_total"`
	ReasoningOutput *int64 `json:"reasoning_output"`
	RawSemantics    string `json:"raw_semantics"`
	SampleKind      string `json:"sample_kind"`
	Quality         string `json:"quality"`
}

// Event is a normalized event. Empty strings are stored as NULL. CWD is used
// only for authorization and is not persisted. Every string is sanitized, and
// Content is stored only under the "content" policy.
type Event struct {
	Source          string `json:"source"`
	SourceVersion   string `json:"source_version"`
	Provider        string `json:"provider"`
	Account         string `json:"account"`
	CWD             string `json:"cwd"`
	Project         string `json:"project"` // optional; must match the authorized one
	SourceSessionID string `json:"source_session_id"`
	// NativeID must be stable and unique within source+account; it is the
	// deduplication key.
	NativeID        string  `json:"native_id"`
	NativeOffset    *int64  `json:"native_offset"`
	TaskID          string  `json:"task_id"`
	AttemptID       string  `json:"attempt_id"`
	CorrelationID   string  `json:"correlation_id"`
	ParentID        string  `json:"parent_id"`
	Agent           string  `json:"agent"`
	Model           string  `json:"model"`
	ReasoningEffort string  `json:"reasoning_effort"`
	Kind            string  `json:"kind"`
	Timestamp       *string `json:"timestamp"` // RFC 3339
	Status          string  `json:"status"`
	Quality         string  `json:"quality"` // defaults to unknown
	// PayloadMetadata is a flat object of scalars.
	PayloadMetadata map[string]any `json:"payload_metadata"`
	Usage           *Usage         `json:"usage"`
	Content         *Content       `json:"content"`
}

// EventID is the stable identifier of an event.
func EventID(source, account, nativeID string) string {
	return hash("event", source, account, nativeID)
}

// Cursor is the read checkpoint of one source file.
type Cursor struct {
	SourceID      string
	FileIdentity  string
	Offset        int64
	Fingerprint   string
	ParserVersion string
	// State is the parser state at Offset, so that the next read starts there.
	// Empty means none: the reader must rebuild it from the start of the file.
	State string
}

// Batch is applied atomically. When Next is set, Prev must be the cursor read
// before producing the events (nil if there was none).
type Batch struct {
	Events     []Event
	Prev, Next *Cursor
}

// Result counts the outcome of a committed batch. Withheld counts contents of
// inserted events that were not stored.
type Result struct{ Inserted, Duplicates, Withheld int }

// hash is the SHA-256 of the length-prefixed parts, so that part boundaries
// cannot be confused.
func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}
