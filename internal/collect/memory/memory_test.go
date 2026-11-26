package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sid = "01020304-0506-0708-090a-0b0c0d0e0f10"

func fixtureDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "memory.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const s, p = "x'0102030405060708090a0b0c0d0e0f10'", "x'aa'"
	for _, q := range []string{
		`CREATE TABLE refinery_schema_history(version INTEGER)`, `INSERT INTO refinery_schema_history VALUES (7)`,
		`CREATE TABLE projects(id BLOB, repo_path TEXT)`, `INSERT INTO projects VALUES (` + p + `,'/repo')`,
		`CREATE TABLE sessions(id BLOB, project_id BLOB, agent_kind TEXT)`, `INSERT INTO sessions VALUES (` + s + `,` + p + `,'claude-code')`,
		`CREATE TABLE token_call_tools(session_id BLOB, tool_id TEXT, tool_name TEXT)`,
		`INSERT INTO token_call_tools VALUES (` + s + `,'toolu_1','mcp__ai-memory__memory_query'),(` + s + `,'toolu_1','mcp__ai-memory__memory_query'),(` + s + `,'toolu_2','Read')`,
		`CREATE TABLE handoffs(project_id BLOB, accepted_by_session BLOB)`, `INSERT INTO handoffs VALUES (` + p + `,` + s + `),(` + p + `,NULL)`,
		`CREATE TABLE observations(session_id BLOB, project_id BLOB, kind TEXT, body TEXT)`,
		`INSERT INTO observations VALUES (` + s + `,` + p + `,'pre-compact','SEGREDO')`,
		`CREATE TABLE audit_log(project_id BLOB, op TEXT)`, `INSERT INTO audit_log VALUES (` + p + `,'create_page')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestReadStore(t *testing.T) {
	path := fixtureDB(t)
	before, _ := os.ReadFile(path)
	r := ReadStore(context.Background(), path, "/repo")
	if r.Status != OK || r.SchemaVersion != 7 || len(r.Sessions) != 1 || r.Changes["create_page"] != 1 {
		t.Fatalf("%+v", r)
	}
	s := r.Sessions[0]
	if s.SourceSessionID != sid || len(s.MemoryToolIDs) != 1 || s.HandoffsAccepted != 1 || s.PreCompactHooks != 1 {
		t.Fatalf("%+v", s)
	}
	if b, _ := json.Marshal(r); strings.Contains(string(b), "SEGREDO") {
		t.Fatal("content leaked")
	}
	if after, _ := os.ReadFile(path); string(before) != string(after) {
		t.Fatal("database changed")
	}
}

func TestReadStoreUnavailable(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "x.sqlite")
	os.WriteFile(broken, []byte("not a database"), 0o600)
	missing := filepath.Join(t.TempDir(), "absent.sqlite")
	for _, c := range []struct{ path, repo string }{{missing, "/repo"}, {broken, "/repo"}, {fixtureDB(t), "/other"}} {
		if r := ReadStore(context.Background(), c.path, c.repo); r.Status != Unavailable || r.Reason == "" || r.Sessions != nil {
			t.Errorf("%+v", r)
		}
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("database was created")
	}
}

func TestScanInjections(t *testing.T) {
	line := func(id, cwd, content string) string {
		return `{"uuid":"` + id + `","sessionId":"s","cwd":"` + cwd + `","attachment":{"type":"hook_additional_context","hookEvent":"SessionStart","content":` + content + `}}`
	}
	in := strings.Join([]string{
		line("a", "/repo", `["ai-memory digest"]`),
		line("a", "/repo", `["ai-memory digest"]`),   // replay
		line("b", "/repo/sub", `"ai-memory digest"`), // no timestamp
		line("c", "/elsewhere", `["ai-memory other"]`),
		line("d", "/repo", `["unrelated hook"]`),
		"\x00\x00",
		strings.Repeat("x", maxLine+1),
		line("e", "/repo", `["ai-memory last"]`),
	}, "\n")
	out, skipped, err := ScanInjections(strings.NewReader(in), "/repo")
	if err != nil || len(out) != 3 || skipped != 2 {
		t.Fatal(len(out), skipped, err)
	}
	if out[0].Bytes != len("ai-memory digest") || out[0].SHA256 != out[1].SHA256 || !out[1].Timestamp.IsZero() || out[2].NativeID != "e" {
		t.Fatalf("%+v", out)
	}
}
