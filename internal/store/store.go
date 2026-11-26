// Package store is the SQLite persistence layer.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver

	"agentops/internal/config"
	"agentops/internal/privacy"
	"agentops/migrations"
)

// timeLayout is fixed width so that text comparison equals time comparison.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// Authorizer decides which project, if any, may receive an event.
type Authorizer interface {
	Authorize(cwd, provider, account string) (config.Project, error)
}

// Store wraps the database. Every write is checked against the Authorizer.
type Store struct {
	db     *sql.DB
	authz  Authorizer
	san    *privacy.Sanitizer
	limits config.Privacy
}

func dsn(path string, params url.Values) string {
	u := url.URL{Scheme: "file", Path: path, RawQuery: params.Encode()}
	return u.String()
}

// Open creates the database if needed (owner-only) and applies migrations.
func Open(ctx context.Context, path string, authz Authorizer) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Limits come from the configuration when the Authorizer provides them.
	limits := config.Privacy{}.WithDefaults()
	if p, ok := authz.(interface{ PrivacySettings() config.Privacy }); ok {
		limits = p.PrivacySettings()
	}
	san, err := privacy.New(limits.Patterns)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(path, url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)", "secure_delete(1)", "temp_store(2)"},
		"_txlock": {"immediate"},
	}))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db, migrations.FS); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db, authz: authz, san: san, limits: limits}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the handle for read queries.
func (s *Store) DB() *sql.DB { return s.db }

type migration struct {
	version  int
	name     string
	sql      string
	checksum string
}

func loadMigrations(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	var out []migration
	for i, name := range names {
		prefix, _, _ := strings.Cut(name, "_")
		v, err := strconv.Atoi(prefix)
		if err != nil || v != i+1 {
			return nil, fmt.Errorf("migration %s: versions must be sequential from 1", name)
		}
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{v, name, string(b), hash(string(b))})
	}
	return out, nil
}

func migrate(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	list, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	// One immediate transaction: concurrent openers serialize and a failure
	// leaves the schema untouched.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at TEXT NOT NULL) STRICT`); err != nil {
		return err
	}
	var newest int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&newest); err != nil {
		return err
	}
	if newest > len(list) {
		return fmt.Errorf("database schema %d is newer than this binary (%d)", newest, len(list))
	}
	for _, m := range list {
		var sum string
		err := tx.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE version=?`, m.version).Scan(&sum)
		switch {
		case err == nil:
			if sum != m.checksum {
				return fmt.Errorf("migration %s changed after being applied", m.name)
			}
			continue
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("%s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (?,?,?,?)`,
			m.version, m.name, m.checksum, time.Now().UTC().Format(timeLayout)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Status is a read-only summary of an existing database.
type Status struct {
	SchemaVersion, Latest    int
	Events, Sessions, Cursor int64
	SQLiteVersion            string
}

// Inspect reads the status without creating or migrating the database.
func Inspect(ctx context.Context, path string) (Status, error) {
	var st Status
	path, err := filepath.Abs(path)
	if err != nil {
		return st, err
	}
	if _, err := os.Stat(path); err != nil {
		return st, err
	}
	list, err := loadMigrations(migrations.FS)
	if err != nil {
		return st, err
	}
	st.Latest = len(list)
	db, err := sql.Open("sqlite", dsn(path, url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(5000)"}}))
	if err != nil {
		return st, err
	}
	defer db.Close()
	err = db.QueryRowContext(ctx, `SELECT
		(SELECT COALESCE(MAX(version),0) FROM schema_migrations),
		(SELECT COUNT(*) FROM events), (SELECT COUNT(*) FROM sessions),
		(SELECT COUNT(*) FROM cursors), sqlite_version()`).
		Scan(&st.SchemaVersion, &st.Events, &st.Sessions, &st.Cursor, &st.SQLiteVersion)
	return st, err
}

// hash is the SHA-256 of the length-prefixed parts, so that part boundaries
// cannot be confused.
func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}
