package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestImportSourcesAndExport(t *testing.T) {
	e := newEnv(t)
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "26")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := `{"timestamp":"2026-11-26T12:00:00Z","type":"session_meta","payload":{"id":"s1","cwd":"` + e.root + `"}}` + "\n" +
		`{"timestamp":"2026-11-26T12:00:01Z","type":"token_usage_record","payload":{"response_id":"r1","usage":{"input_tokens":10,"output_tokens":2}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout-1.jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := e.run("import", "--codex-home", home)
	if code != 0 || !strings.Contains(out, "codex/codex: files=1") || !strings.Contains(out, "inserted=2") {
		t.Fatalf("%d %s", code, out)
	}

	dest := t.TempDir()
	count := func() int { x, _ := os.ReadDir(dest); return len(x) }
	if code, out = e.run("export", "--period", "all", "--out", dest); code != 0 || count() != 1 {
		t.Fatalf("%d %s", code, out)
	}
	// Forensic needs the content policy.
	if code, out = e.run("export", "--period", "all", "--out", dest, "--forensic"); code == 0 || count() != 1 {
		t.Fatalf("%d %s", code, out)
	}
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(string(b), `"slug"`, `"content_policy":"content","slug"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = e.run("export", "--period", "all", "--out", dest, "--forensic")
	token := regexp.MustCompile(`--confirm ([0-9a-f]+)`).FindStringSubmatch(out)
	if code != 3 || token == nil || count() != 1 {
		t.Fatalf("preview: %d %s", code, out)
	}
	if code, out = e.run("export", "--period", "all", "--out", dest, "--forensic", "--confirm", token[1]); code != 0 || count() != 2 {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = e.run("export", "--period", "week", "--out", dest); code == 0 {
		t.Fatalf("bad period: %s", out)
	}
}
