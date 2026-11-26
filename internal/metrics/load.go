// Package metrics selects events and aggregates tokens, tool calls, observed
// sizes and coverage. Unavailable values stay nil, never zero.
package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

// storedLayout matches the timestamps written by the store.
const storedLayout = "2006-01-02T15:04:05.000000000Z"

// Filter selects events of one project. Sources is the allowlist: data of any
// other provider/account is never read. Session matches the internal or the
// source session id.
type Filter struct {
	Project                    string
	Sources                    []config.Source
	Provider, Account, Session string
	Window                     Window
	Location                   *time.Location // nil means UTC
}

// SelectedSources applies the provider/account filters to the allowlist.
func (f Filter) SelectedSources() []config.Source {
	var out []config.Source
	for _, s := range f.Sources {
		if (f.Provider == "" || f.Provider == s.Provider) && (f.Account == "" || f.Account == s.Account) {
			out = append(out, s)
		}
	}
	return out
}

// Row is one event without its content text.
type Row struct {
	EventID         string         `json:"event_id"`
	Timestamp       string         `json:"ts,omitempty"` // empty means not observed
	IngestedAt      string         `json:"ingested_at"`
	Kind            string         `json:"kind"`
	Status          string         `json:"status,omitempty"`
	Quality         string         `json:"quality"`
	Source          string         `json:"source"`
	SourceVersion   string         `json:"source_version,omitempty"`
	Provider        string         `json:"provider"`
	Account         string         `json:"account"`
	SessionID       string         `json:"session_id,omitempty"`
	SourceSessionID string         `json:"source_session_id,omitempty"`
	TaskID          string         `json:"task_id,omitempty"`
	AttemptID       string         `json:"attempt_id,omitempty"`
	CorrelationID   string         `json:"correlation_id,omitempty"`
	ParentID        string         `json:"parent_id,omitempty"`
	Agent           string         `json:"agent,omitempty"`
	Model           string         `json:"model,omitempty"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	ContentRef      string         `json:"content_ref,omitempty"`
	ObservedBytes   *int64         `json:"observed_bytes,omitempty"`
	Usage           *store.Usage   `json:"usage,omitempty"`
	// Derived by correlation (see AnalyzeTasks); never stored.
	AttributedTask    string `json:"attributed_task,omitempty"`
	AttributedAttempt string `json:"attributed_attempt,omitempty"`
	Attribution       string `json:"attribution,omitempty"`
}

// Dataset is a selection ordered by time and event id, undated events last.
type Dataset struct {
	Filter          Filter
	Rows            []Row
	UndatedExcluded int // matched everything but a bounded period
}

// Querier is satisfied by *sql.DB and *sql.Tx.
type Querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Load reads the selected events.
func Load(ctx context.Context, q Querier, f Filter) (*Dataset, error) {
	if f.Location == nil {
		f.Location = time.UTC
	}
	ds := &Dataset{Filter: f}
	sources := f.SelectedSources()
	if len(sources) == 0 {
		return ds, nil
	}
	where := []string{`p.slug=?`}
	args := []any{f.Project}
	var allowed []string
	for _, s := range sources {
		allowed = append(allowed, `(e.provider=? AND e.account=?)`)
		args = append(args, s.Provider, s.Account)
	}
	where = append(where, "("+strings.Join(allowed, " OR ")+")")
	if f.Session != "" {
		where = append(where, `(s.id=? OR s.source_session_id=?)`)
		args = append(args, f.Session, f.Session)
	}
	from := `FROM events e JOIN projects p ON p.id=e.project_id LEFT JOIN sessions s ON s.id=e.session_id`

	if f.Window.Bounded() {
		err := q.QueryRowContext(ctx, `SELECT COUNT(*) `+from+` WHERE `+strings.Join(where, " AND ")+` AND e.ts IS NULL`, args...).
			Scan(&ds.UndatedExcluded)
		if err != nil {
			return nil, err
		}
		where = append(where, `e.ts IS NOT NULL`)
		if !f.Window.From.IsZero() {
			where, args = append(where, `e.ts >= ?`), append(args, f.Window.From.UTC().Format(storedLayout))
		}
		if !f.Window.To.IsZero() {
			where, args = append(where, `e.ts < ?`), append(args, f.Window.To.UTC().Format(storedLayout))
		}
	}

	rows, err := q.QueryContext(ctx, `SELECT e.event_id, e.ts, e.ingested_at, e.kind, e.status, e.quality, e.source,
		e.source_version, e.provider, e.account, e.session_id, s.source_session_id, e.task_id, e.attempt_id,
		e.correlation_id, e.parent_id, e.agent, e.model, s.reasoning_effort, e.payload_metadata, e.content_id,
		c.original_size, u.input_total, u.input_uncached, u.cache_read, u.cache_write, u.output_total,
		u.reasoning_output, u.raw_semantics, u.sample_kind, u.quality `+from+`
		LEFT JOIN contents c ON c.id=e.content_id LEFT JOIN usage u ON u.event_id=e.event_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY e.ts IS NULL, e.ts, e.event_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Row
		var ts, status, version, session, sourceSession, task, attempt, corr, parent, agent, model, effort, meta, content,
			semantics, sampleKind, usageQuality sql.NullString
		var size *int64
		var u store.Usage
		if err := rows.Scan(&r.EventID, &ts, &r.IngestedAt, &r.Kind, &status, &r.Quality, &r.Source, &version,
			&r.Provider, &r.Account, &session, &sourceSession, &task, &attempt, &corr, &parent, &agent, &model,
			&effort, &meta, &content, &size, &u.InputTotal, &u.InputUncached, &u.CacheRead, &u.CacheWrite,
			&u.OutputTotal, &u.ReasoningOutput, &semantics, &sampleKind, &usageQuality); err != nil {
			return nil, err
		}
		r.Timestamp, r.Status, r.SourceVersion = ts.String, status.String, version.String
		r.SessionID, r.SourceSessionID, r.TaskID, r.AttemptID = session.String, sourceSession.String, task.String, attempt.String
		r.CorrelationID, r.ParentID, r.Agent, r.Model = corr.String, parent.String, agent.String, model.String
		r.ReasoningEffort, r.ContentRef = effort.String, content.String
		if meta.Valid {
			if err := json.Unmarshal([]byte(meta.String), &r.Metadata); err != nil {
				return nil, fmt.Errorf("event %s: metadata: %w", r.EventID, err)
			}
		}
		r.ObservedBytes = size
		for _, key := range []string{"agentops_content_bytes", "bytes", "output_bytes", "content_bytes"} {
			if v, ok := r.Metadata[key].(float64); ok && r.ObservedBytes == nil {
				n := int64(v)
				r.ObservedBytes = &n
			}
		}
		if sampleKind.Valid {
			s := u
			s.RawSemantics, s.SampleKind, s.Quality = semantics.String, sampleKind.String, usageQuality.String
			r.Usage = &s
		}
		ds.Rows = append(ds.Rows, r)
	}
	return ds, rows.Err()
}
