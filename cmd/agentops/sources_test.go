package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var nonAlnumTest = regexp.MustCompile(`[^A-Za-z0-9]`)

func TestClaudeSourceAccounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for account, dir := range map[string]string{"claude": ".claude", "claude2": ".claude-conta2"} {
		src, err := claudeSource(account)
		if err != nil || src.Account != account || src.ConfigDir != filepath.Join(home, dir) {
			t.Errorf("%s: %+v %v", account, src, err)
		}
	}
	for _, account := range []string{"", "claude3", "conta1", "Claude"} {
		if src, err := claudeSource(account); err == nil {
			t.Errorf("%q accepted: %+v", account, src)
		}
	}
}

// Account claude reads $HOME/.claude; a session of another project that sits in
// a matching directory stays unauthorized.
func TestImportClaudeAccount(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marshal := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cfg := filepath.Join(dir, "c.json")
	write(cfg, marshal(map[string]any{"projects": []any{map[string]any{"slug": "demo", "roots": []string{root},
		"sources": []any{map[string]string{"provider": "claude", "account": "claude"}}}}}))
	line := func(id, cwd string) string {
		return string(marshal(map[string]any{"type": "user", "uuid": id, "sessionId": "s1", "cwd": cwd,
			"timestamp": "2026-01-01T00:00:00Z", "message": map[string]any{"role": "user", "content": "hi"}})) + "\n"
	}
	encoded := nonAlnumTest.ReplaceAllString(root, "-")
	write(filepath.Join(home, ".claude", "projects", encoded, "s1.jsonl"),
		[]byte(line("u1", root)+line("u2", t.TempDir())))

	e := env{t: t, cfg: cfg, db: filepath.Join(dir, "a.db")}
	code, out := e.run("import")
	for _, want := range []string{"claude/claude: files=1 ", " inserted=1 ", " unauthorized=1 "} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("code=%d out=%q, want %q", code, out, want)
		}
	}
}
