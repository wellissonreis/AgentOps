package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestValidationIsWired(t *testing.T) {
	e := newEnv(t)
	var out bytes.Buffer
	code := run(context.Background(), []string{"validation", "run", "--config", e.cfg, "--db", e.db, "--task", "T1",
		"--cwd", e.root, "--provider", "codex", "--account", "codex", "--", "true"}, &out, &out)
	if code != 0 || !strings.Contains(out.String(), "status=passed") {
		t.Fatalf("%d %s", code, out.String())
	}
	if code = run(context.Background(), []string{"validation"}, &out, &out); code != 2 {
		t.Fatalf("%d %s", code, out.String())
	}
}
