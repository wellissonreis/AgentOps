//go:build !js

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrResidue means rows were deleted and committed, but the database files
// could not be compacted (another process holds them): old pages may remain on
// disk until Compact succeeds.
var ErrResidue = errors.New("deleted, but database files were not compacted")

// Purged counts removed rows. Cursors are kept so that an incremental read does
// not bring purged data back; a source file that is rewritten or replaced is
// read again and can reintroduce it.
type Purged struct{ Events, Contents, Sessions, Projects int64 }

// PurgeSession removes a session (sessions.id) with its events and contents.
func (s *Store) PurgeSession(ctx context.Context, sessionID string) (Purged, error) {
	return s.purge(ctx, func(tx *sql.Tx, p *Purged) error {
		return errors.Join(
			del(ctx, tx, &p.Events, `DELETE FROM events WHERE session_id=?`, sessionID),
			orphanContents(ctx, tx, p),
			del(ctx, tx, &p.Sessions, `DELETE FROM sessions WHERE id=?`, sessionID))
	})
}

// PurgeProject removes everything of a project, even one no longer configured.
func (s *Store) PurgeProject(ctx context.Context, slug string) (Purged, error) {
	const id = `(SELECT id FROM projects WHERE slug=?)`
	return s.purge(ctx, func(tx *sql.Tx, p *Purged) error {
		return errors.Join(
			del(ctx, tx, &p.Events, `DELETE FROM events WHERE project_id=`+id, slug),
			orphanContents(ctx, tx, p),
			del(ctx, tx, &p.Sessions, `DELETE FROM sessions WHERE project_id=`+id, slug),
			del(ctx, tx, &p.Projects, `DELETE FROM projects WHERE slug=?`, slug))
	})
}

// Retain applies the configured retention. Age comes from the event timestamp,
// or from the ingestion time when there is none. Expired content is removed and
// its event marked; expired events are removed with sessions left empty.
func (s *Store) Retain(ctx context.Context, now time.Time) (Purged, error) {
	cutoff := func(days int) string { return now.UTC().AddDate(0, 0, -days).Format(timeLayout) }
	return s.purge(ctx, func(tx *sql.Tx, p *Purged) error {
		if err := del(ctx, tx, &p.Events, `DELETE FROM events WHERE COALESCE(ts, ingested_at) < ?`,
			cutoff(s.limits.MetadataRetentionDays)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE events SET content_id=NULL,
			payload_metadata=json_set(COALESCE(payload_metadata,'{}'), '$.`+metaWithheld+`', 'expired')
			WHERE content_id IS NOT NULL AND COALESCE(ts, ingested_at) < ?`,
			cutoff(s.limits.ContentRetentionDays)); err != nil {
			return err
		}
		return errors.Join(
			orphanContents(ctx, tx, p),
			del(ctx, tx, &p.Sessions, `DELETE FROM sessions WHERE NOT EXISTS
				(SELECT 1 FROM events WHERE events.session_id=sessions.id)`))
	})
}

func del(ctx context.Context, tx *sql.Tx, n *int64, query string, args ...any) error {
	r, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	*n, err = r.RowsAffected()
	return err
}

func orphanContents(ctx context.Context, tx *sql.Tx, p *Purged) error {
	return del(ctx, tx, &p.Contents, `DELETE FROM contents WHERE id NOT IN
		(SELECT content_id FROM events WHERE content_id IS NOT NULL)`)
}

func (s *Store) purge(ctx context.Context, f func(*sql.Tx, *Purged) error) (Purged, error) {
	var p Purged
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if err := f(tx, &p); err != nil {
		return Purged{}, err
	}
	// Parser states may name purged files; they are rebuilt from the sources.
	if p != (Purged{}) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM cursor_state`); err != nil {
			return Purged{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Purged{}, err
	}
	// Always compacted, so that repeating a purge clears an earlier residue.
	return p, s.Compact(ctx)
}

// Compact rewrites the database without free pages and truncates the WAL.
// secure_delete already zeroes deleted rows; this removes older page images.
// Copies kept by the filesystem, disk or backups are out of reach.
func (s *Store) Compact(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("%w: %v", ErrResidue, err)
	}
	var busy, log, done int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done); err != nil {
		return fmt.Errorf("%w: %v", ErrResidue, err)
	}
	if busy != 0 {
		return fmt.Errorf("%w: WAL in use", ErrResidue)
	}
	return nil
}
