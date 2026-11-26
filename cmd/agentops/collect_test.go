package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectOnceAndStatus(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, home := filepath.Join(dir, "project"), filepath.Join(dir, "codex")
	for _, d := range []string{root, filepath.Join(home, "sessions")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := json.Marshal(map[string]any{"projects": []any{map[string]any{"slug": "demo", "roots": []string{root},
		"sources": []any{map[string]string{"provider": "codex", "account": "codex"}}}}})
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"collect", "--config", cfgPath, "--db", filepath.Join(dir, "a.db"), "--codex-home", home}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), append(args, "--once"), &out, &errOut); code != 0 {
		t.Fatalf("once: %d %s", code, errOut.String())
	}
	out.Reset()
	if code := run(context.Background(), append(args, "--status"), &out, &errOut); code != 0 {
		t.Fatalf("status: %d %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"codex/codex"`) || !strings.Contains(out.String(), `"stopped"`) {
		t.Fatalf("status output: %s", out.String())
	}
	if code := run(context.Background(), append(args, "--interval", "0"), &out, &errOut); code != 2 {
		t.Fatalf("invalid interval: %d", code)
	}
}
