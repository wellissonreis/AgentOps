package claude

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

type env struct {
	t     *testing.T
	root  string
	dir   string // config dir
	proj  string // transcript dir of the root
	cfg   *config.Config
	store *store.Store
}

func setup(t *testing.T, accounts ...string) *env {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, root: filepath.Join(tmp, "demo-game"), dir: filepath.Join(tmp, "conf")}
	e.proj = filepath.Join(e.dir, "projects", nonAlnum.ReplaceAllString(e.root, "-"))
	p := config.Project{Slug: "demo", Roots: []string{e.root}, ContentPolicy: config.PolicyContent}
	for _, a := range accounts {
		p.Sources = append(p.Sources, config.Source{Provider: Provider, Account: a})
	}
	e.cfg = &config.Config{Projects: []config.Project{p}}
	e.store, err = store.Open(context.Background(), filepath.Join(tmp, "db", "a.db"), e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.store.Close() })
	if err := os.MkdirAll(e.root, 0o700); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) write(path, data string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// fixture loads a fixture with its example root replaced by the temporary one.
func (e *env) fixture(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "claude", name))
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "/home/example/repos/demo-game", e.root)
}

func (e *env) run(account string) Summary {
	e.t.Helper()
	s, err := Import(context.Background(), e.store, e.cfg, Source{ConfigDir: e.dir, Account: account})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) count(query string, args ...any) (n int64) {
	e.t.Helper()
	if err := e.store.DB().QueryRow(query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestImport(t *testing.T) {
	e := setup(t, "claude2")
	main := filepath.Join(e.proj, "s1.jsonl")
	e.write(main, e.fixture("session.jsonl"))
	e.write(filepath.Join(e.proj, "s1", "subagents", "agent-a.jsonl"), e.fixture("subagent.jsonl"))
	// Never read: other files, tool-results and a symlink to an auth file.
	auth := filepath.Join(e.dir, ".credentials.json")
	e.write(auth, e.fixture("session.jsonl"))
	if err := os.Symlink(auth, filepath.Join(e.proj, "link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(e.proj, "auth.json"), 0o600); err != nil { // opening would block
		t.Fatal(err)
	}
	e.write(filepath.Join(e.proj, "s1", "tool-results", "x.jsonl"), "{}\n")

	s := e.run("claude2")
	if s.Files != 2 || s.SkippedFiles != 1 || s.Corrupt != 1 || s.Unauthorized != 1 || s.Rejected != 0 || s.Duplicates != 0 {
		t.Fatalf("summary %+v", s)
	}
	for query, want := range map[string]int64{
		`SELECT count(*) FROM usage`:                3, // msg_A once, msg_B, msg_S; no synthetic
		`SELECT sum(input_uncached) FROM usage`:     7,
		`SELECT sum(cache_write) FROM usage`:        1210,
		`SELECT sum(cache_read) FROM usage`:         11020,
		`SELECT sum(input_total) FROM usage`:        12237,
		`SELECT sum(output_total) FROM usage`:       177,
		`SELECT sum(reasoning_output) FROM usage`:   40,
		`SELECT count(reasoning_output) FROM usage`: 2, // absent stays NULL
		`SELECT count(*) FROM events a JOIN events b USING (correlation_id) WHERE a.kind='tool.started' AND b.kind='tool.completed'`: 3,
		`SELECT count(*) FROM events WHERE kind='message.user'`:                                                                      1,
		`SELECT count(*) FROM events WHERE kind='message.briefing'`:                                                                  2, // compact summary, subagent prompt
		`SELECT count(*) FROM events WHERE agent='a0000001'`:                                                                         6,
		`SELECT count(*) FROM events WHERE account<>'claude2'`:                                                                       0,
		`SELECT count(*) FROM sessions`:                                                                                              1,
		`SELECT count(*) FROM events WHERE json_extract(payload_metadata,'$.agentops_content_withheld')='auth_file'`:                 4,
		`SELECT count(*) FROM contents WHERE text LIKE '%SYNTHETIC_ENVFILE%' OR text LIKE '%OTHER_PROJECT%'`:                         0,
		`SELECT json_extract(payload_metadata,'$.pre_tokens') FROM events WHERE kind='session.compacted'`:                            7000,
	} {
		if got := e.count(query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}

	if s = e.run("claude2"); s.Inserted != 0 || s.Duplicates != 0 || s.Unchanged != 1 {
		t.Fatalf("second run %+v", s)
	}
	// A replayed copy of the session adds nothing.
	e.write(filepath.Join(e.proj, "s2.jsonl"), e.fixture("session.jsonl"))
	if s = e.run("claude2"); s.Inserted != 0 || s.Duplicates == 0 {
		t.Fatalf("replay %+v", s)
	}
}

// A tail without newline waits for the next run, and the result of a call made
// before the cursor keeps the origin path.
func TestIncremental(t *testing.T) {
	e := setup(t, "claude2")
	lines := strings.SplitAfter(e.fixture("subagent.jsonl"), "\n")
	path := filepath.Join(e.proj, "s.jsonl")
	e.write(path, lines[0]+lines[1]+lines[2][:40])
	first := e.run("claude2")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(lines[2][40:]); err != nil {
		t.Fatal(err)
	}
	f.Close()
	second := e.run("claude2")
	if first.Inserted != 4 || second.Inserted != 2 || second.Duplicates != 0 || second.Withheld != 2 {
		t.Fatalf("first %+v second %+v", first, second)
	}
	if n := e.count(`SELECT count(*) FROM contents WHERE text LIKE '%ENVFILE%'`); n != 0 {
		t.Fatal("auth file content stored")
	}
}

func TestAccounts(t *testing.T) {
	e := setup(t, "claude2", "claude3")
	e.write(filepath.Join(e.proj, "s.jsonl"), e.fixture("session.jsonl"))
	a, b := e.run("claude2"), e.run("claude3") // opt-in second configuration
	if a.Inserted == 0 || b.Inserted != a.Inserted {
		t.Fatalf("%+v %+v", a, b)
	}
	if n := e.count(`SELECT count(DISTINCT account) FROM sessions`); n != 2 {
		t.Fatalf("accounts %d", n)
	}
	if _, err := Import(context.Background(), e.store, e.cfg, Source{ConfigDir: e.dir, Account: "claude"}); err == nil {
		t.Fatal("account outside the allowlist accepted")
	}
}

// TestRealSample imports authorized real transcripts into a temporary database
// and logs aggregates only. Enable with AGENTOPS_REAL_ROOT=<project root>.
func TestRealSample(t *testing.T) {
	root := os.Getenv("AGENTOPS_REAL_ROOT")
	if root == "" {
		t.Skip("AGENTOPS_REAL_ROOT not set")
	}
	src, err := DefaultSource()
	if err != nil {
		t.Fatal(err)
	}
	root, err = config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "sample", Roots: []string{root},
		Sources: []config.Source{{Provider: Provider, Account: src.Account}}, ContentPolicy: config.PolicyMetadata}}}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := &env{t: t, store: st}
	for i := range 2 {
		s, err := Import(context.Background(), st, cfg, src)
		if err != nil {
			// Messages may name files, never contents.
			t.Fatal(regexp.MustCompile(`\s+`).ReplaceAllString(err.Error(), " "))
		}
		t.Logf("run %d: %+v", i+1, s)
	}
	rows, err := st.DB().Query(`SELECT e.kind, count(*) FROM events e GROUP BY 1 ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		t.Log(k, n)
	}
	rows.Close()
	for _, c := range []string{"input_uncached", "cache_write", "cache_read", "output_total", "reasoning_output"} {
		t.Log(c, e.count(`SELECT coalesce(sum(`+c+`),0) FROM usage`))
	}
	t.Log("usage rows", e.count(`SELECT count(*) FROM usage`), "sessions", e.count(`SELECT count(*) FROM sessions`))
	t.Log("tool calls without result", e.count(`SELECT count(*) FROM events WHERE kind='tool.started' AND correlation_id NOT IN
		(SELECT correlation_id FROM events WHERE kind='tool.completed' AND correlation_id IS NOT NULL)`))
	t.Log("redacted metadata", e.count(`SELECT count(*) FROM events WHERE payload_metadata LIKE '%REDACTED%'`))
}
