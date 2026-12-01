package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"agentops/internal/privacy"
)

// Record is an event as persisted: sanitized, with CWD dropped. Empty strings
// mean absent.
type Record struct {
	EventID         string `json:"event_id"`
	Project         string `json:"project"`
	Provider        string `json:"provider"`
	Account         string `json:"account"`
	Source          string `json:"source"`
	SourceVersion   string `json:"source_version,omitempty"`
	NativeID        string `json:"native_id"`
	NativeOffset    *int64 `json:"native_offset,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	SourceSessionID string `json:"source_session_id,omitempty"`
	TaskID          string `json:"task_id,omitempty"`
	AttemptID       string `json:"attempt_id,omitempty"`
	CorrelationID   string `json:"correlation_id,omitempty"`
	ParentID        string `json:"parent_id,omitempty"`
	Agent           string `json:"agent,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"` // of the session
	Kind            string `json:"kind"`
	Timestamp       string `json:"ts,omitempty"`
	IngestedAt      string `json:"-"`
	Status          string `json:"status,omitempty"`
	Quality         string `json:"quality"`
	Metadata        string `json:"metadata,omitempty"` // JSON object
	Usage           *Usage `json:"usage,omitempty"`
	// Content is the sanitized text, only under the "content" policy.
	Content *privacy.Result `json:"content,omitempty"`
}

// Memory is a backend without any file or database, with the same rules as the
// SQLite Store. It keeps nothing after the process ends.
type Memory struct {
	rules
	mu           sync.Mutex
	events       []Record
	index        map[string]int    // event id to its place; nil until needed
	unsorted     bool              // events were appended since the last sort
	efforts      map[string]string // session id to its first reasoning effort
	cursors      map[string]Cursor
	contentBytes int64
	version      uint64
}

var _ Sink = (*Memory)(nil)

// NewMemory returns an empty store; every write is checked against authz.
func NewMemory(authz Authorizer) (*Memory, error) {
	r, err := newRules(authz)
	if err != nil {
		return nil, err
	}
	return &Memory{rules: r, efforts: map[string]string{}, cursors: map[string]Cursor{}}, nil
}

// Cursor returns the stored cursor, or nil if there is none.
func (m *Memory) Cursor(_ context.Context, sourceID string) (*Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.cursors[sourceID]; ok {
		return &c, nil
	}
	return nil, nil
}

// Apply persists events and cursor, or nothing.
func (m *Memory) Apply(ctx context.Context, b Batch) (Result, error) {
	var res Result
	if err := ctx.Err(); err != nil {
		return res, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if b.Next != nil {
		if b.Next.SourceID == "" || b.Next.Offset < 0 || (b.Prev != nil && b.Prev.SourceID != b.Next.SourceID) {
			return res, errors.New("invalid cursor")
		}
		cur, ok := m.cursors[b.Next.SourceID]
		if ok != (b.Prev != nil) || (ok && cur != *b.Prev) {
			return res, ErrCursorConflict
		}
	}

	m.buildIndex()
	rules := m.rules
	rules.authz = CachedAuthorizer(m.authz) // for this batch only

	// Staged, so that a failing event leaves the store untouched.
	events, efforts := map[string]Record{}, map[string]string{}
	contentBytes := m.contentBytes
	now := time.Now().UTC().Format(timeLayout)
	for i := range b.Events {
		a, err := rules.admit(b.Events[i])
		if err != nil {
			return Result{}, fmt.Errorf("event %d: %w", i, err)
		}
		_, stored := m.index[a.id]
		if _, staged := events[a.id]; stored || staged {
			res.Duplicates++
			continue
		}
		content, withheld, err := m.content(a, func() (int64, error) { return contentBytes, nil })
		if err != nil {
			return Result{}, fmt.Errorf("event %d: %w", i, err)
		}
		if content != nil {
			contentBytes += int64(len(content.Text))
		}
		if withheld {
			res.Withheld++
		}
		r, err := a.record(content, now)
		if err != nil {
			return Result{}, fmt.Errorf("event %d: %w", i, err)
		}
		events[a.id] = r
		if a.sessionID != "" && a.e.ReasoningEffort != "" && m.efforts[a.sessionID] == "" && efforts[a.sessionID] == "" {
			efforts[a.sessionID] = a.e.ReasoningEffort
		}
		res.Inserted++
	}

	if res.Inserted > 0 || (b.Next != nil && m.cursors[b.Next.SourceID] != *b.Next) {
		m.version++
	}
	for id, r := range events { // m.index was built above
		m.index[id] = len(m.events)
		m.events = append(m.events, r)
		m.unsorted = true
	}
	maps.Copy(m.efforts, efforts)
	m.contentBytes = contentBytes
	if b.Next != nil {
		m.cursors[b.Next.SourceID] = *b.Next
	}
	return res, nil
}

func (a *admitted) record(content *privacy.Result, now string) (Record, error) {
	e := &a.e
	meta, err := a.encodedMetadata()
	if err != nil {
		return Record{}, err
	}
	ts, _ := a.ts.(string)
	r := Record{
		EventID: a.id, Project: a.project.Slug, Provider: e.Provider, Account: e.Account, Source: e.Source,
		SourceVersion: e.SourceVersion, NativeID: e.NativeID, SessionID: a.sessionID, TaskID: e.TaskID,
		AttemptID: e.AttemptID, CorrelationID: e.CorrelationID, ParentID: e.ParentID, Agent: e.Agent,
		Model: e.Model, Kind: e.Kind, Timestamp: ts, IngestedAt: now, Status: e.Status, Quality: a.quality,
		Metadata: meta, Usage: e.Usage, Content: content,
	}
	if a.sessionID != "" {
		r.SourceSessionID = e.SourceSessionID
	}
	if e.NativeOffset != nil {
		n := *e.NativeOffset
		r.NativeOffset = &n
	}
	return r, nil
}

// Version changes whenever an Apply changes what is stored.
func (m *Memory) Version() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// Records returns every event ordered by time and event id, undated last.
func (m *Memory) Records() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sort()
	out := slices.Clone(m.events)
	var session, effort string // neighbours often share the session
	for i := range out {
		if i == 0 || out[i].SessionID != session {
			session = out[i].SessionID
			effort = m.efforts[session]
		}
		out[i].ReasoningEffort = effort
	}
	return out
}

// buildIndex indexes the events by id. A loaded store does without until an
// import has something to write, so that an unchanged one never hashes them.
func (m *Memory) buildIndex() {
	if m.index != nil {
		return
	}
	m.index = make(map[string]int, len(m.events))
	for i := range m.events {
		m.index[m.events[i].EventID] = i
	}
}

// sort orders the events in place. They stay ordered, also in a saved state,
// until something is appended.
func (m *Memory) sort() {
	if !m.unsorted {
		return
	}
	// Sort small keys: moving whole records costs far more.
	type key struct {
		undated, at int
		ts, event   string
	}
	keys := make([]key, len(m.events))
	for i := range m.events {
		r := &m.events[i]
		keys[i] = key{at: i, ts: r.Timestamp, event: r.EventID}
		if r.Timestamp == "" {
			keys[i].undated = 1
		}
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(cmp.Compare(a.undated, b.undated), cmp.Compare(a.ts, b.ts), cmp.Compare(a.event, b.event))
	})
	sorted := make([]Record, len(keys))
	for i, k := range keys {
		sorted[i] = m.events[k.at]
	}
	m.events, m.index, m.unsorted = sorted, nil, false
}
