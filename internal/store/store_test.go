package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"agentops/internal/config"
)

var ctx = context.Background()

func setup(t *testing.T) (*Store, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root},
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}, ContentPolicy: config.PolicyMetadata}}}
	db := filepath.Join(t.TempDir(), "dir with ?#%", "a.db")
	s, err := Open(ctx, db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root, db
}

func ptr[T any](v T) *T { return &v }

func event(root, id string) Event {
	return Event{Source: "claude", Provider: "claude", Account: "claude2", CWD: root,
		SourceSessionID: "s1", NativeID: id, Kind: "message.user"}
}

func count(t *testing.T, s *Store, table string) (n int) {
	t.Helper()
	if err := s.DB().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func cursor(off int64) *Cursor {
	return &Cursor{SourceID: "src", FileIdentity: "1:2", Offset: off, Fingerprint: "f", ParserVersion: "1"}
}

func TestMigrationsReapply(t *testing.T) {
	s, root, db := setup(t)
	if _, err := s.Apply(ctx, Batch{Events: []Event{event(root, "a")}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		again, err := Open(ctx, db, s.authz)
		if err != nil {
			t.Fatal(err)
		}
		if got := count(t, again, "schema_migrations"); got != 2 {
			t.Fatalf("migrations=%d", got)
		}
		again.Close()
	}
	st, err := Inspect(ctx, db)
	if err != nil || st.SchemaVersion != 2 || st.Latest != 2 || st.Events != 1 {
		t.Fatalf("status=%+v err=%v", st, err)
	}
	if fi, err := os.Stat(db); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode(), err)
	}
}

// Databases written before 0002 already have cursor_state, created by the
// store: upgrading must keep its rows.
func TestMigrationAdoptsCursorState(t *testing.T) {
	s, _, db := setup(t)
	if _, err := s.DB().Exec(`DELETE FROM schema_migrations WHERE version=2;
		INSERT INTO cursor_state VALUES ('src',1,'f','{}')`); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, db, s.authz)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if count(t, again, "schema_migrations") != 2 || count(t, again, "cursor_state") != 1 {
		t.Fatal("cursor_state not adopted")
	}
}

func TestMigrationFailures(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	one := file("CREATE TABLE a (x)")
	// A failing migration rolls the whole run back.
	if err := migrate(ctx, db, fstest.MapFS{"0001_a.sql": one, "0002_b.sql": file("NOT SQL")}); err == nil {
		t.Fatal("broken migration accepted")
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master").Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial schema: %d %v", n, err)
	}
	two := fstest.MapFS{"0001_a.sql": one, "0002_b.sql": file("CREATE TABLE b (x)")}
	if err := migrate(ctx, db, two); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, fstest.MapFS{"0001_a.sql": one}); err == nil {
		t.Fatal("newer schema accepted")
	}
	two["0001_a.sql"] = file("CREATE TABLE changed (x)")
	if err := migrate(ctx, db, two); err == nil {
		t.Fatal("edited migration accepted")
	}
}

func TestDedupAndCursor(t *testing.T) {
	s, root, _ := setup(t)
	events := []Event{event(root, "a"), event(root, "b"), event(root, "a")}
	res, err := s.Apply(ctx, Batch{Events: events, Next: cursor(10)})
	if err != nil || res != (Result{Inserted: 2, Duplicates: 1}) {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = s.Apply(ctx, Batch{Events: events, Prev: cursor(10), Next: cursor(20)})
	if err != nil || res != (Result{Duplicates: 3}) {
		t.Fatalf("%+v %v", res, err)
	}
	// A stale or missing Prev persists neither events nor cursor.
	for _, prev := range []*Cursor{nil, cursor(10)} {
		_, err = s.Apply(ctx, Batch{Events: []Event{event(root, "c")}, Prev: prev, Next: cursor(30)})
		if !errors.Is(err, ErrCursorConflict) {
			t.Fatalf("err=%v", err)
		}
	}
	got, err := s.Cursor(ctx, "src")
	if err != nil || *got != *cursor(20) || count(t, s, "events") != 2 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRollback(t *testing.T) {
	s, root, _ := setup(t)
	outside := event(t.TempDir(), "x")
	account := event(root, "x")
	account.Account = "claude1"
	declared := event(root, "x")
	declared.Project = "other"
	bad := event(root, "x")
	bad.Timestamp = ptr("yesterday")
	nested := event(root, "x")
	nested.PayloadMetadata = map[string]any{"a": map[string]any{}}
	for name, tc := range map[string]struct {
		e    Event
		want error
	}{
		"outside root": {outside, config.ErrUnauthorized},
		"account":      {account, config.ErrUnauthorized},
		"declared":     {declared, ErrInvalidEvent},
		"timestamp":    {bad, ErrInvalidEvent},
		"metadata":     {nested, ErrInvalidEvent},
	} {
		_, err := s.Apply(ctx, Batch{Events: []Event{event(root, "ok"), tc.e}, Next: cursor(5)})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// A database failure on the cursor write also rolls the events back.
	if _, err := s.DB().Exec(`CREATE TRIGGER boom BEFORE INSERT ON cursors BEGIN SELECT RAISE(ABORT,'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, Batch{Events: []Event{event(root, "ok")}, Next: cursor(5)}); err == nil {
		t.Fatal("expected failure")
	}
	for _, table := range []string{"projects", "sessions", "events", "cursors"} {
		if n := count(t, s, table); n != 0 {
			t.Errorf("%s=%d", table, n)
		}
	}
}

func TestNullsSessionsAndUsage(t *testing.T) {
	s, root, _ := setup(t)
	use := event(root, "u")
	use.Kind = "usage.reported"
	use.Usage = &Usage{CacheWrite: ptr(int64(0)), OutputTotal: ptr(int64(7)),
		RawSemantics: "claude", SampleKind: "delta", Quality: "observed"}
	at := func(id, ts, quality string) Event {
		e := event(root, id)
		e.Timestamp, e.Quality = &ts, quality
		return e
	}
	if _, err := s.Apply(ctx, Batch{Events: []Event{use,
		at("2", "2026-01-01T12:00:00.5Z", "observed"),
		at("1", "2026-01-01T09:00:00-03:00", "observed"),
		at("3", "2030-01-01T00:00:00Z", "estimated"),
		event(root, "no-ts"),
	}}); err != nil {
		t.Fatal(err)
	}
	var nulls int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE native_id='u' AND ts IS NULL AND model IS NULL
		AND agent IS NULL AND status IS NULL AND task_id IS NULL AND payload_metadata IS NULL
		AND quality='unknown'`).Scan(&nulls); err != nil || nulls != 1 {
		t.Fatalf("nulls=%d %v", nulls, err)
	}
	var input sql.NullInt64
	var write, out int64
	if err := s.DB().QueryRow(`SELECT input_total, cache_write, output_total FROM usage`).Scan(&input, &write, &out); err != nil {
		t.Fatal(err)
	}
	if input.Valid || write != 0 || out != 7 {
		t.Fatalf("usage %v %d %d", input, write, out)
	}
	var start, end string
	var model sql.NullString
	if err := s.DB().QueryRow(`SELECT started_at, ended_at, model FROM sessions`).Scan(&start, &end, &model); err != nil {
		t.Fatal(err)
	}
	if start != "2026-01-01T12:00:00.000000000Z" || end != "2026-01-01T12:00:00.500000000Z" || model.Valid {
		t.Fatalf("session %s %s %v", start, end, model)
	}
}
