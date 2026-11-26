package export

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentops/internal/config"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

const secret = "sk-abcdefghijklmnopqrstuvwxyz012345"

func setup(t *testing.T) (Options, *store.Store) {
	t.Helper()
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root}, ContentPolicy: "content",
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}, {Provider: "codex", Account: "codex"}}}}}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var events []store.Event
	for i, text := range []string{"PROMPT-MARKER please", "ANSWER-MARKER done", "TOOL-MARKER output"} {
		ts := "2026-11-2" + strconv.Itoa(4+i) + "T12:00:00Z"
		events = append(events, store.Event{Source: "claude-code", Provider: "claude", Account: "claude2", CWD: root,
			SourceSessionID: "s" + strconv.Itoa(i%2), NativeID: "n" + strconv.Itoa(i), Timestamp: &ts, Quality: "observed",
			Kind: []string{"message.user", "message.agent", "tool.completed"}[i], Content: &store.Content{Text: text}})
	}
	v := int64(42)
	ts := "2026-11-26T12:00:01Z"
	events = append(events, store.Event{Source: "claude-code", Provider: "claude", Account: "claude2", CWD: root,
		SourceSessionID: "s0", NativeID: "u", Timestamp: &ts, Kind: "usage.reported", Quality: "observed",
		Usage: &store.Usage{InputTotal: &v, OutputTotal: &v, RawSemantics: "x", SampleKind: "delta", Quality: "observed"}})
	if _, err := st.Apply(context.Background(), store.Batch{Events: events}); err != nil {
		t.Fatal(err)
	}
	// A value that escaped earlier sanitization must still not leave.
	if _, err := st.DB().Exec(`UPDATE contents SET text = text || ' key ' || ? WHERE text LIKE 'PROMPT%'`, secret); err != nil {
		t.Fatal(err)
	}
	return Options{Config: cfg, DB: st.DB(), Project: "demo", Location: time.UTC, PeriodLabel: "all",
		OutDir: t.TempDir(), Now: time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC), Version: "test"}, st
}

func read(t *testing.T, path string) (map[string]string, Manifest) {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(b)
	}
	var m Manifest
	if err := json.Unmarshal([]byte(files["manifest.json"]), &m); err != nil {
		t.Fatal(err)
	}
	return files, m
}

func checkManifest(t *testing.T, files map[string]string, m Manifest) {
	t.Helper()
	if len(m.Files) != len(files)-1 {
		t.Fatalf("manifest lists %d of %d files", len(m.Files), len(files)-1)
	}
	for _, f := range m.Files {
		sum := sha256.Sum256([]byte(files[f.Name]))
		if f.Name == "manifest.json" || f.SHA256 != hex.EncodeToString(sum[:]) || f.Bytes != int64(len(files[f.Name])) {
			t.Fatalf("bad entry %+v", f)
		}
		if strings.HasSuffix(f.Name, ".jsonl") && f.Records != strings.Count(files[f.Name], "\n") {
			t.Fatalf("records %+v", f)
		}
	}
}

var required = []string{"manifest.json", "README.md", "summary.md", "daily-metrics.json", "sessions.json", "agents.json",
	"tasks.json", "events.jsonl", "data-quality.json", "limitations.md"}

func TestCompact(t *testing.T) {
	o, _ := setup(t)
	res, err := Write(context.Background(), o)
	if err != nil || len(res) != 1 {
		t.Fatal(res, err)
	}
	files, m := read(t, res[0].Path)
	for _, name := range required {
		if _, ok := files[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
	checkManifest(t, files, m)
	for name, body := range files {
		for _, bad := range []string{"PROMPT-MARKER", "ANSWER-MARKER", "TOOL-MARKER", secret, "SQLite format 3"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s contains %s", name, bad)
			}
		}
	}
	if m.Mode != "compact" || m.Filters.Project != "demo" || m.Period.Timezone != "UTC" || len(m.Unavailable) == 0 {
		t.Fatalf("manifest %+v", m)
	}
	gap := false
	for _, c := range m.Coverage {
		gap = gap || c.Provider == "codex" && !c.Available
	}
	if !gap {
		t.Fatal("codex without data is not reported as a gap")
	}
	var daily struct {
		Totals metrics.Group   `json:"totals"`
		Days   []metrics.Group `json:"days"`
	}
	if err := json.Unmarshal([]byte(files["daily-metrics.json"]), &daily); err != nil {
		t.Fatal(err)
	}
	if daily.Totals.Events != 4 || *daily.Totals.Tokens.InputTotal != 42 || len(daily.Days) != 3 {
		t.Fatalf("daily %+v", daily)
	}
	if fi, err := os.Stat(res[0].Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal("permissions", err)
	}
	// Same data, filters and instant: same package; never overwritten.
	o2 := o
	o2.OutDir = t.TempDir()
	again, err := Write(context.Background(), o2)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(res[0].Path)
	b, _ := os.ReadFile(again[0].Path)
	if string(a) != string(b) {
		t.Fatal("not reproducible")
	}
	if _, err := Write(context.Background(), o); err == nil {
		t.Fatal("overwrote an existing package")
	}
}

func TestForensicNeedsConfirmationAndRedacts(t *testing.T) {
	o, _ := setup(t)
	o.Forensic = true
	ctx := context.Background()
	for _, token := range []string{"", "wrong"} {
		o.Confirm = token
		if _, err := Write(ctx, o); !errors.Is(err, ErrUnconfirmed) {
			t.Fatalf("confirm %q: %v", token, err)
		}
	}
	if entries, _ := os.ReadDir(o.OutDir); len(entries) != 0 {
		t.Fatal("wrote without confirmation")
	}
	p, err := MakePreview(ctx, o)
	if err != nil || p.Token == "" || p.Contents != 3 || p.Events != 4 {
		t.Fatalf("preview %+v %v", p, err)
	}
	o.Confirm = p.Token
	res, err := Write(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	files, m := read(t, res[0].Path)
	checkManifest(t, files, m)
	in := files["interactions.jsonl"]
	for _, want := range []string{"PROMPT-MARKER", "ANSWER-MARKER", "TOOL-MARKER", "[REDACTED:api_key]"} {
		if !strings.Contains(in, want) {
			t.Errorf("interactions missing %s", want)
		}
	}
	for name, body := range files {
		if strings.Contains(body, secret) {
			t.Errorf("%s leaks the secret", name)
		}
		if name != "interactions.jsonl" && strings.Contains(body, "ANSWER-MARKER") {
			t.Errorf("%s duplicates content", name)
		}
	}
	if m.Mode != "forensic" {
		t.Fatal(m.Mode)
	}

	// Policy is checked again at export time.
	o.Config.Projects[0].ContentPolicy = "metadata"
	if _, err := MakePreview(ctx, o); err == nil {
		t.Fatal("forensic export under metadata policy")
	}
}

func TestLimitsAreExplicit(t *testing.T) {
	o, _ := setup(t)
	o.Limits.MaxEvents = 2
	res, err := Write(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	files, m := read(t, res[0].Path)
	checkManifest(t, files, m)
	if strings.Count(files["events.jsonl"], "\n") != 2 || m.Omitted["events.jsonl"] != 2 {
		t.Fatalf("omitted %+v", m.Omitted)
	}
	// Aggregations still cover the whole selection.
	if !strings.Contains(files["daily-metrics.json"], `"events": 4`) || !strings.Contains(files["limitations.md"], "events.jsonl") {
		t.Fatal("truncation not explained")
	}

	o, _ = setup(t)
	o.Limits.MaxBytes = 10
	res, err = Write(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if _, m = read(t, res[0].Path); m.Omitted["events.jsonl"] != 4 {
		t.Fatalf("byte limit %+v", m.Omitted)
	}

	o, _ = setup(t)
	o.Forensic, o.Limits.MaxContentBytes = true, 6
	p, err := MakePreview(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	o.Confirm = p.Token
	if res, err = Write(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	files, _ = read(t, res[0].Path)
	if strings.Contains(files["interactions.jsonl"], "PROMPT-MARKER") || !strings.Contains(files["interactions.jsonl"], `"omitted_bytes":`) {
		t.Fatal("content limit")
	}
}

func TestSplitAndEmpty(t *testing.T) {
	o, _ := setup(t)
	o.Split = "day"
	res, err := Write(context.Background(), o)
	if err != nil || len(res) != 3 {
		t.Fatal(len(res), err)
	}
	o.Split, o.OutDir = "session", t.TempDir()
	if res, err = Write(context.Background(), o); err != nil || len(res) != 2 {
		t.Fatal(len(res), err)
	}
	o.Split, o.OutDir, o.Account = "", t.TempDir(), "nobody"
	if res, err = Write(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	files, m := read(t, res[0].Path)
	checkManifest(t, files, m)
	if files["events.jsonl"] != "" || !strings.Contains(files["daily-metrics.json"], `"input_total": null`) {
		t.Fatal("no data must not become zero tokens")
	}
	o.Project = "other"
	if _, err := Write(context.Background(), o); err == nil {
		t.Fatal("unknown project")
	}
}
