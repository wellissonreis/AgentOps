//go:build !js

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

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

func (s *Store) insert(ctx context.Context, tx *sql.Tx, ev Event, now string, stored *int64) (inserted, withheld bool, err error) {
	a, err := s.admit(ev)
	if err != nil {
		return false, false, err
	}
	e, p := &a.e, a.project

	var projectID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO projects (slug, content_policy) VALUES (?,?)
		ON CONFLICT(slug) DO UPDATE SET content_policy=excluded.content_policy RETURNING id`,
		p.Slug, p.ContentPolicy).Scan(&projectID); err != nil {
		return false, false, err
	}

	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE event_id=?)`, a.id).Scan(&exists); err != nil || exists {
		return false, false, err
	}

	content, withheld, err := s.content(a, func() (int64, error) {
		if *stored < 0 {
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(CAST(text AS BLOB))),0) FROM contents`).Scan(stored); err != nil {
				return 0, err
			}
		}
		return *stored, nil
	})
	if err != nil {
		return false, false, err
	}
	var contentID any
	if content != nil {
		// truncated holds the number of omitted bytes; 0 means complete.
		if _, err := tx.ExecContext(ctx, `INSERT INTO contents VALUES (?,?,?,?,?,?,?,?)`, a.id, content.Text,
			content.OriginalSize, content.SanitizedSize, content.SHA256, content.Omitted,
			null(strings.Join(content.Flags, ",")), p.ContentPolicy); err != nil {
			return false, false, err
		}
		*stored += int64(len(content.Text))
		contentID = a.id
	}
	meta, err := a.encodedMetadata()
	if err != nil {
		return false, false, err
	}
	var sessionID any
	if a.sessionID != "" {
		sessionID = a.sessionID
		// Session bounds come only from observed timestamps.
		var bound any
		if a.quality == "observed" {
			bound = a.ts
		}
		// Scalar MIN/MAX return NULL if any argument is NULL, hence COALESCE.
		if _, err := tx.ExecContext(ctx, `INSERT INTO sessions VALUES (?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
			model=COALESCE(model, excluded.model),
			agent=COALESCE(agent, excluded.agent),
			reasoning_effort=COALESCE(reasoning_effort, excluded.reasoning_effort),
			started_at=COALESCE(MIN(started_at, excluded.started_at), started_at, excluded.started_at),
			ended_at=COALESCE(MAX(ended_at, excluded.ended_at), ended_at, excluded.ended_at)`,
			a.sessionID, projectID, e.SourceSessionID, e.Provider, e.Account, null(e.Model), null(e.Agent),
			null(e.ReasoningEffort), bound, bound, e.Source); err != nil {
			return false, false, err
		}
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO events (event_id, source, source_version, native_id, native_offset,
		project_id, provider, account, session_id, task_id, attempt_id, correlation_id, parent_id, agent, model,
		kind, ts, ingested_at, status, payload_metadata, content_id, quality) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.id, e.Source, null(e.SourceVersion), e.NativeID, e.NativeOffset, projectID, e.Provider, e.Account, sessionID,
		null(e.TaskID), null(e.AttemptID), null(e.CorrelationID), null(e.ParentID), null(e.Agent), null(e.Model),
		e.Kind, a.ts, now, null(e.Status), null(meta), contentID, a.quality); err != nil {
		return false, false, err
	}

	if u := e.Usage; u != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage VALUES (?,?,?,?,?,?,?,?,?,?)`, a.id,
			u.InputTotal, u.InputUncached, u.CacheRead, u.CacheWrite, u.OutputTotal, u.ReasoningOutput,
			u.RawSemantics, u.SampleKind, u.Quality); err != nil {
			return false, false, err
		}
	}
	return true, withheld, nil
}
