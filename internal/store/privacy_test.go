package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentops/internal/config"
)

const secret = "S3CRETMARK"

func contentStore(t *testing.T, policy string, limits config.Privacy) (*Store, string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Privacy: limits, Projects: []config.Project{{Slug: "demo", Roots: []string{root},
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}, ContentPolicy: policy}}}
	db := filepath.Join(t.TempDir(), "a.db")
	s, err := Open(ctx, db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root, db
}

func withContent(root, id, text, path string) Event {
	e := event(root, id)
	e.Content = &Content{Text: text, Path: path}
	return e
}

// absent scans every file AgentOps generated next to the database.
func absent(t *testing.T, db, marker string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(filepath.Dir(db), "*"))
	if err != nil || len(files) == 0 {
		t.Fatal("no files", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(marker)) {
			t.Errorf("%s found in %s", marker, filepath.Base(f))
		}
	}
}

func withheld(t *testing.T, s *Store, nativeID string) string {
	t.Helper()
	var r sql.NullString
	if err := s.DB().QueryRow(`SELECT payload_metadata->>'agentops_content_withheld' FROM events WHERE native_id=?`,
		nativeID).Scan(&r); err != nil {
		t.Fatal(err)
	}
	return r.String
}

func TestNoSecretPersisted(t *testing.T) {
	s, root, db := contentStore(t, config.PolicyContent, config.Privacy{})
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "innocent.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	args := withContent(root, "args", `{"command":"deploy","env":{"API_TOKEN":"`+secret+`"}}`, "")
	args.Kind = "tool.started"
	args.Agent, args.Model, args.Status = "token="+secret, "password="+secret, "Bearer "+secret
	args.PayloadMetadata = map[string]any{"api_key": secret, "cmd": "x --password " + secret, "token=" + secret: 1}
	use := event(root, "use")
	use.Kind = "usage.reported"
	use.Usage = &Usage{RawSemantics: "secret=" + secret, SampleKind: "delta", Quality: "observed"}
	events := []Event{args, use,
		withContent(root, "multi", "-----BEGIN PRIVATE KEY-----\n"+secret+"\n-----END PRIVATE KEY-----", "main.go"),
		withContent(root, "env", secret, ".env"),
		withContent(root, "link", secret, "innocent.txt"),
		withContent(root, "auth", secret, "/home/x/.codex/auth.json"),
		withContent(root, "out", secret, "/etc/hostname"),
		withContent(root, "dots", secret, "../other/file"),
		withContent(root, "bin", secret+"\x00", ""),
	}
	res, err := s.Apply(ctx, Batch{Events: events})
	if err != nil || res != (Result{Inserted: 9, Withheld: 6}) {
		t.Fatalf("%+v %v", res, err)
	}
	for id, want := range map[string]string{"args": "", "multi": "", "env": "auth_file", "link": "auth_file",
		"auth": "auth_file", "out": "outside_root", "dots": "outside_root", "bin": "blocked"} {
		if got := withheld(t, s, id); got != want {
			t.Errorf("%s: %q want %q", id, got, want)
		}
	}
	if count(t, s, "contents") != 2 || args.Agent != "token="+secret || args.PayloadMetadata["api_key"] != secret {
		t.Fatal("unexpected contents or caller event modified")
	}
	absent(t, db, secret)

	// Secret-looking identifiers reject the batch without echoing the value.
	bad := event(root, "ghp_"+strings.Repeat("a1", 12))
	if _, err := s.Apply(ctx, Batch{Events: []Event{bad}}); !errors.Is(err, ErrInvalidEvent) || strings.Contains(err.Error(), "ghp_") {
		t.Fatal(err)
	}
}

func TestPolicyAndLimits(t *testing.T) {
	s, root, db := contentStore(t, config.PolicyMetadata, config.Privacy{})
	if _, err := s.Apply(ctx, Batch{Events: []Event{withContent(root, "a", "PRIVATE-PROSE", "")}}); err != nil {
		t.Fatal(err)
	}
	if count(t, s, "contents") != 0 || withheld(t, s, "a") != "policy" {
		t.Fatal("content stored without opt-in")
	}
	absent(t, db, "PRIVATE-PROSE")

	s, root, _ = contentStore(t, config.PolicyContent, config.Privacy{MaxContentBytes: 10, MaxStoredContentBytes: 15})
	long := withContent(root, "a", strings.Repeat("word ", 5)+"secret=x", "")
	if _, err := s.Apply(ctx, Batch{Events: []Event{long, withContent(root, "b", "0123456789", "")}}); err != nil {
		t.Fatal(err)
	}
	var omitted, original, sanitized int
	var flags string
	if err := s.DB().QueryRow(`SELECT truncated, original_size, sanitized_size, redaction_flags FROM contents`).
		Scan(&omitted, &original, &sanitized, &flags); err != nil {
		t.Fatal(err)
	}
	if original != 33 || omitted != sanitized-10 || flags != "sensitive_value,truncated" || withheld(t, s, "b") != "storage_limit" {
		t.Fatal(omitted, original, sanitized, flags)
	}
}

func TestPurgeAndRetention(t *testing.T) {
	s, root, db := contentStore(t, config.PolicyContent, config.Privacy{})
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	at := func(id, session string, days int) Event {
		e := withContent(root, id, strings.Repeat("MARK-"+id+" ", 500), "")
		e.SourceSessionID = session
		e.Timestamp = ptr(now.AddDate(0, 0, -days).Format(time.RFC3339))
		return e
	}
	use := at("ancient", "old", 200)
	use.Kind, use.Usage = "usage.reported", &Usage{RawSemantics: "x", SampleKind: "delta", Quality: "observed"}
	if _, err := s.Apply(ctx, Batch{Events: []Event{use, at("stale", "mid", 40), at("fresh", "new", 1),
		at("gone", "doomed", 1)}, Next: cursor(1)}); err != nil {
		t.Fatal(err)
	}

	p, err := s.Retain(ctx, now)
	if err != nil || p != (Purged{Events: 1, Contents: 2, Sessions: 1}) {
		t.Fatalf("%+v %v", p, err)
	}
	if withheld(t, s, "stale") != "expired" || count(t, s, "usage") != 0 || count(t, s, "contents") != 2 {
		t.Fatal("retention")
	}
	absent(t, db, "MARK-ancient")
	absent(t, db, "MARK-stale")

	var id string
	if err := s.DB().QueryRow(`SELECT id FROM sessions WHERE source_session_id='doomed'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if p, err = s.PurgeSession(ctx, id); err != nil || p != (Purged{Events: 1, Contents: 1, Sessions: 1}) {
		t.Fatalf("%+v %v", p, err)
	}
	absent(t, db, "MARK-gone")
	if count(t, s, "events") != 2 || count(t, s, "contents") != 1 {
		t.Fatal("purge removed too much")
	}

	if p, err = s.PurgeProject(ctx, "other"); err != nil || p != (Purged{}) {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err = s.PurgeProject(ctx, "demo"); err != nil || p != (Purged{Events: 2, Contents: 1, Sessions: 2, Projects: 1}) {
		t.Fatalf("%+v %v", p, err)
	}
	absent(t, db, "MARK-")
	if count(t, s, "cursors") != 1 {
		t.Fatal("cursor lost")
	}
}
