//go:build !js

package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agentops/internal/store"
)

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
		r.observe(size)
		if sampleKind.Valid {
			s := u
			s.RawSemantics, s.SampleKind, s.Quality = semantics.String, sampleKind.String, usageQuality.String
			r.Usage = &s
		}
		ds.Rows = append(ds.Rows, r)
	}
	return ds, rows.Err()
}
