package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

// TestRealSample imports authorized real rollouts into a temporary database
// and reconciles the totals with an independent reading of the same files.
// Set AGENTOPS_CODEX_PROJECT to the authorized root to enable it. Only counts
// are logged. AGENTOPS_CODEX_CONTENT=1 also exercises content sanitization
// (the database is deleted with the test).
func TestRealSample(t *testing.T) {
	root := os.Getenv("AGENTOPS_CODEX_PROJECT")
	if root == "" {
		t.Skip("AGENTOPS_CODEX_PROJECT not set")
	}
	ctx := context.Background()
	home, err := Home()
	if err != nil {
		t.Fatal(err)
	}
	root, err = config.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	policy := config.PolicyMetadata
	if os.Getenv("AGENTOPS_CODEX_CONTENT") == "1" {
		policy = config.PolicyContent
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "game", Roots: []string{root},
		Sources: []config.Source{{Provider: "codex", Account: "local"}}, ContentPolicy: policy}}}

	// Files may grow while sessions are active, so the reference is read after
	// the import and restricted to the imported responses.
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "real.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := env{st: st, cfg: cfg, home: home}
	opts := Options{Home: home, Account: "local", Authorizer: cfg}
	first, err := Import(ctx, st, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first:  %+v", first)

	imported := map[string]bool{}
	for _, id := range strings.Split(e.query(t, `SELECT native_id FROM events WHERE native_id LIKE 'response:%'`), "\n") {
		imported[id] = true
	}
	var in, cached, out, reasoning int64
	seen := map[string]bool{}
	err = filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		r := bufio.NewReader(f)
		for {
			line, _, err := readLine(r)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			var rec struct {
				Type    string
				Payload struct {
					ResponseID string  `json:"response_id"`
					Usage      *tokens `json:"usage"`
				}
			}
			if json.Unmarshal(line, &rec) != nil || rec.Type != "token_usage_record" {
				continue
			}
			id := "response:" + rec.Payload.ResponseID
			if u := rec.Payload.Usage; imported[id] && !seen[id] {
				seen[id] = true
				in, cached, out, reasoning = in+*u.Input, cached+*u.Cached, out+*u.Output, reasoning+*u.Reasoning
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d|%d|%d|%d|%d|%d", len(imported), in, in-cached, cached, out, reasoning)
	e.check(t, sums, want)
	t.Logf("usage (n|input|uncached|cached|output|reasoning): %s", want)
	t.Logf("sessions=%s", e.query(t, `SELECT count(*) FROM sessions`))
	t.Logf("kinds: %s", e.query(t, `SELECT concat_ws('=', kind, count(*)) FROM events GROUP BY kind`))
	t.Logf("models: %s", e.query(t, `SELECT concat_ws(' ', model, count(*)) FROM events WHERE kind='usage.reported' AND status IS NULL GROUP BY model`))
	t.Logf("withheld: %s", e.query(t, `SELECT concat_ws('=', json_extract(payload_metadata,'$.agentops_content_withheld'), count(*))
		FROM events GROUP BY json_extract(payload_metadata,'$.agentops_content_withheld')`))
	t.Logf("contents=%s", e.query(t, `SELECT count(*) FROM contents`))

	second, err := Import(ctx, st, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("second: %+v", second)
	if second.Duplicates != 0 {
		t.Errorf("second run re-read stored events: %+v", second)
	}
}
