package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/privacy"
)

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

// Cursor returns the stored cursor, or nil if there is none.
func (s *Store) Cursor(ctx context.Context, sourceID string) (*Cursor, error) {
	return readCursor(ctx, s.db, sourceID)
}

func readCursor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, sourceID string) (*Cursor, error) {
	c := Cursor{SourceID: sourceID}
	err := q.QueryRowContext(ctx, `SELECT c.file_identity, c.byte_offset, c.fingerprint, c.parser_version, COALESCE(s.state,'')
		FROM cursors c LEFT JOIN cursor_state s ON s.source_id=c.source_id AND s.byte_offset=c.byte_offset
		AND s.fingerprint=c.fingerprint WHERE c.source_id=?`, sourceID).
		Scan(&c.FileIdentity, &c.Offset, &c.Fingerprint, &c.ParserVersion, &c.State)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Apply persists events and cursor in a single transaction.
func (s *Store) Apply(ctx context.Context, b Batch) (Result, error) {
	var res Result
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	if b.Next != nil {
		if b.Next.SourceID == "" || b.Next.Offset < 0 || (b.Prev != nil && b.Prev.SourceID != b.Next.SourceID) {
			return res, errors.New("invalid cursor")
		}
		cur, err := readCursor(ctx, tx, b.Next.SourceID)
		if err != nil {
			return res, err
		}
		if (cur == nil) != (b.Prev == nil) || (cur != nil && *cur != *b.Prev) {
			return res, ErrCursorConflict
		}
	}

	now := time.Now().UTC().Format(timeLayout)
	stored := int64(-1) // content bytes in the database, read on first use
	for i := range b.Events {
		inserted, withheld, err := s.insert(ctx, tx, b.Events[i], now, &stored)
		if err != nil {
			return Result{}, fmt.Errorf("event %d: %w", i, err)
		}
		if withheld {
			res.Withheld++
		}
		if inserted {
			res.Inserted++
		} else {
			res.Duplicates++
		}
	}

	if c := b.Next; c != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO cursors VALUES (?,?,?,?,?,?)
			ON CONFLICT(source_id) DO UPDATE SET file_identity=excluded.file_identity, byte_offset=excluded.byte_offset,
			fingerprint=excluded.fingerprint, parser_version=excluded.parser_version, updated_at=excluded.updated_at`,
			c.SourceID, c.FileIdentity, c.Offset, c.Fingerprint, c.ParserVersion, now); err != nil {
			return Result{}, err
		}
		if err := writeState(ctx, tx, c); err != nil {
			return Result{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return res, nil
}

func writeState(ctx context.Context, tx *sql.Tx, c *Cursor) error {
	if c.State == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM cursor_state WHERE source_id=?`, c.SourceID)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO cursor_state VALUES (?,?,?,?)`,
		c.SourceID, c.Offset, c.Fingerprint, c.State)
	return err
}

// Persistable reports whether none of the values looks like a secret, so that
// they may be kept in a cursor state as they are.
func (s *Store) Persistable(values ...string) bool {
	return !slices.ContainsFunc(values, s.san.HasSecret)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidEvent}, args...)...)
}

// validate checks the event and returns the normalized timestamp. Messages
// never echo field values.
func validate(e *Event) (ts any, err error) {
	if e.Source == "" || e.NativeID == "" {
		return nil, invalid("source and native_id are required")
	}
	if !KnownKind(e.Kind) {
		return nil, invalid("unknown kind")
	}
	if e.Quality != "" && !slices.Contains(qualities, e.Quality) {
		return nil, invalid("unknown quality")
	}
	for _, v := range []string{e.Source, e.SourceVersion, e.SourceSessionID, e.NativeID, e.TaskID, e.AttemptID,
		e.CorrelationID, e.ParentID, e.Agent, e.Model, e.ReasoningEffort, e.Status} {
		if len(v) > maxFieldBytes {
			return nil, invalid("field longer than %d bytes", maxFieldBytes)
		}
	}
	if e.Timestamp != nil {
		t, err := time.Parse(time.RFC3339Nano, *e.Timestamp)
		if err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
			return nil, invalid("timestamp is not RFC 3339")
		}
		ts = t.UTC().Format(timeLayout)
	}
	if e.PayloadMetadata != nil {
		for k, v := range e.PayloadMetadata {
			switch x := v.(type) {
			case nil, bool, float64, int, int64, json.Number:
			case string:
				if len(x) > maxFieldBytes {
					return nil, invalid("metadata string too long")
				}
			default:
				return nil, invalid("metadata must be flat scalars")
			}
			if len(k) > maxFieldBytes {
				return nil, invalid("metadata key too long")
			}
		}
		if raw, err := json.Marshal(e.PayloadMetadata); err != nil || len(raw) > maxMetadataBytes {
			return nil, invalid("metadata too large or not encodable")
		}
	}
	if u := e.Usage; u != nil {
		if e.Kind != "usage.reported" {
			return nil, invalid("usage is only allowed on usage.reported")
		}
		if u.RawSemantics == "" || len(u.RawSemantics) > maxFieldBytes ||
			(u.SampleKind != "delta" && u.SampleKind != "cumulative") || !slices.Contains(qualities, u.Quality) {
			return nil, invalid("usage needs raw_semantics, sample_kind and quality")
		}
		for _, n := range []*int64{u.InputTotal, u.InputUncached, u.CacheRead, u.CacheWrite, u.OutputTotal, u.ReasoningOutput} {
			if n != nil && *n < 0 {
				return nil, invalid("negative token count")
			}
		}
	}
	return ts, nil
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// sanitize rewrites the event copy so that no later statement sees a raw value.
// Identifiers that look like secrets reject the event: rewriting them would
// break deduplication and hashing them would keep a guessable trace.
func (s *Store) sanitize(e *Event) (map[string]any, error) {
	for _, id := range []string{e.Source, e.SourceVersion, e.SourceSessionID, e.NativeID,
		e.TaskID, e.AttemptID, e.CorrelationID, e.ParentID} {
		if s.san.HasSecret(id) {
			return nil, invalid("identifier looks like a secret")
		}
	}
	for _, f := range []*string{&e.Agent, &e.Model, &e.ReasoningEffort, &e.Status} {
		*f = s.san.String(*f)
	}
	if e.Usage != nil {
		u := *e.Usage
		u.RawSemantics = s.san.String(u.RawSemantics)
		e.Usage = &u
	}
	meta := map[string]any{}
	for k, v := range e.PayloadMetadata {
		meta[s.san.String(k)] = s.san.Field(k, v)
	}
	return meta, nil
}

// sanitizeContent returns the storable form of the content, or the reason why
// none of it may be stored.
func (s *Store) sanitizeContent(p config.Project, e *Event) (privacy.Result, string) {
	var none privacy.Result
	if p.ContentPolicy != config.PolicyContent {
		return none, "policy"
	}
	if path := e.Content.Path; path != "" {
		if privacy.SensitivePath(path) {
			return none, "auth_file"
		}
		if !filepath.IsAbs(path) {
			path = e.CWD + string(filepath.Separator) + path // not Join: ".." must be rejected
		}
		resolved, err := config.Canonical(path)
		if err != nil || !p.Contains(resolved) {
			return none, "outside_root"
		}
		if privacy.SensitivePath(resolved) { // symlink to an auth file
			return none, "auth_file"
		}
	}
	r, err := s.san.Sanitize(e.Content.Text, s.limits.MaxContentBytes)
	if err != nil {
		return none, "blocked"
	}
	return r, ""
}

func (s *Store) insert(ctx context.Context, tx *sql.Tx, ev Event, now string, stored *int64) (inserted, withheld bool, err error) {
	e := &ev // a copy: the caller's event is never modified
	// Authorization comes first: nothing is derived from an unauthorized event.
	p, err := s.authz.Authorize(e.CWD, e.Provider, e.Account)
	if err != nil {
		return false, false, err
	}
	if e.Project != "" && e.Project != p.Slug {
		return false, false, invalid("declared project does not match cwd")
	}
	ts, err := validate(e)
	if err != nil {
		return false, false, err
	}
	metadata, err := s.sanitize(e)
	if err != nil {
		return false, false, err
	}

	var projectID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO projects (slug, content_policy) VALUES (?,?)
		ON CONFLICT(slug) DO UPDATE SET content_policy=excluded.content_policy RETURNING id`,
		p.Slug, p.ContentPolicy).Scan(&projectID); err != nil {
		return false, false, err
	}

	id := EventID(e.Source, e.Account, e.NativeID)
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE event_id=?)`, id).Scan(&exists); err != nil || exists {
		return false, false, err
	}

	var contentID any
	var content privacy.Result
	var reason string
	if e.Content != nil {
		content, reason = s.sanitizeContent(p, e)
		if reason == "" {
			if *stored < 0 {
				if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(CAST(text AS BLOB))),0) FROM contents`).Scan(stored); err != nil {
					return false, false, err
				}
			}
			if *stored+int64(len(content.Text)) > s.limits.MaxStoredContentBytes {
				reason = "storage_limit"
			}
		}
		if reason == "" {
			// truncated holds the number of omitted bytes; 0 means complete.
			if _, err := tx.ExecContext(ctx, `INSERT INTO contents VALUES (?,?,?,?,?,?,?,?)`, id, content.Text,
				content.OriginalSize, content.SanitizedSize, content.SHA256, content.Omitted,
				null(strings.Join(content.Flags, ",")), p.ContentPolicy); err != nil {
				return false, false, err
			}
			*stored += int64(len(content.Text))
			contentID = id
		} else {
			metadata[metaWithheld] = reason
			metadata[metaBytes] = len(e.Content.Text)
		}
	}
	var meta any
	if e.PayloadMetadata != nil || len(metadata) > 0 {
		raw, err := json.Marshal(metadata)
		if err != nil {
			return false, false, err
		}
		meta = string(raw)
	}

	quality := e.Quality
	if quality == "" {
		quality = "unknown"
	}

	var sessionID any
	if e.SourceSessionID != "" {
		sid := hash("session", p.Slug, e.Provider, e.Account, e.SourceSessionID)
		sessionID = sid
		// Session bounds come only from observed timestamps.
		var bound any
		if quality == "observed" {
			bound = ts
		}
		// Scalar MIN/MAX return NULL if any argument is NULL, hence COALESCE.
		if _, err := tx.ExecContext(ctx, `INSERT INTO sessions VALUES (?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
			model=COALESCE(model, excluded.model),
			agent=COALESCE(agent, excluded.agent),
			reasoning_effort=COALESCE(reasoning_effort, excluded.reasoning_effort),
			started_at=COALESCE(MIN(started_at, excluded.started_at), started_at, excluded.started_at),
			ended_at=COALESCE(MAX(ended_at, excluded.ended_at), ended_at, excluded.ended_at)`,
			sid, projectID, e.SourceSessionID, e.Provider, e.Account, null(e.Model), null(e.Agent),
			null(e.ReasoningEffort), bound, bound, e.Source); err != nil {
			return false, false, err
		}
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO events (event_id, source, source_version, native_id, native_offset,
		project_id, provider, account, session_id, task_id, attempt_id, correlation_id, parent_id, agent, model,
		kind, ts, ingested_at, status, payload_metadata, content_id, quality) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, e.Source, null(e.SourceVersion), e.NativeID, e.NativeOffset, projectID, e.Provider, e.Account, sessionID,
		null(e.TaskID), null(e.AttemptID), null(e.CorrelationID), null(e.ParentID), null(e.Agent), null(e.Model),
		e.Kind, ts, now, null(e.Status), meta, contentID, quality); err != nil {
		return false, false, err
	}

	if u := e.Usage; u != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage VALUES (?,?,?,?,?,?,?,?,?,?)`, id,
			u.InputTotal, u.InputUncached, u.CacheRead, u.CacheWrite, u.OutputTotal, u.ReasoningOutput,
			u.RawSemantics, u.SampleKind, u.Quality); err != nil {
			return false, false, err
		}
	}
	return true, reason != "", nil
}
