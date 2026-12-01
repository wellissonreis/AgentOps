//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"agentops/internal/config"
)

// Synthetic secrets, assembled so that no scanner flags this file.
var (
	apiKey   = "sk-" + strings.Repeat("A1b2", 8)
	password = "hunter2" + "-synthetic"
)

// step writes files and then imports; every step runs on the same store. With
// Reload the store is first saved and rebuilt from the saved state alone, as in
// a later visit to the page.
type step struct {
	Files   map[string]string `json:"files,omitempty"`
	Reload  bool              `json:"reload,omitempty"`
	Request Request           `json:"request"`
	Read    *ReadRequest      `json:"read,omitempty"` // agentopsReadSession instead of a run
}

type dirs struct{ base, root, claude, codex string }

func newDirs(t *testing.T) dirs {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := dirs{base: base, root: filepath.Join(base, "demo-game"),
		claude: filepath.Join(base, "claude"), codex: filepath.Join(base, "codex")}
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d dirs) request(policy string) Request {
	return Request{
		Projects: []config.Project{{Slug: "demo", Roots: []string{d.root}, ContentPolicy: policy, Sources: []config.Source{
			{Provider: "claude", Account: "claude2"}, {Provider: "codex", Account: "codex"}}}},
		ClaudeDir: d.claude, ClaudeAccount: "claude2",
		CodexHome: d.codex, CodexAccount: "codex",
		IncludeEvents: true,
		IncludeDetail: true,
	}
}

// fixtures returns every testdata transcript at its place under the sources,
// plus lines carrying synthetic secrets.
func (d dirs) fixtures(t *testing.T) map[string]string {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.NewReplacer("/home/example/repos/demo-game", d.root, "{{ROOT}}", d.root).Replace(string(b))
	}
	project := filepath.Join(d.claude, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(d.root, "-"))
	files := map[string]string{
		filepath.Join(project, "s1.jsonl"):                         read("claude/session.jsonl"),
		filepath.Join(project, "s1", "subagents", "agent-a.jsonl"): read("claude/subagent.jsonl"),
	}
	for _, n := range []string{"main", "cumulative", "nousage", "outside", "rollout-synthetic"} {
		files[filepath.Join(d.codex, "sessions", "2026", "11", "20", "rollout-"+n+".jsonl")] = read("codex/" + n + ".jsonl")
	}
	secret, err := json.Marshal(map[string]any{"type": "user", "uuid": "sec-1", "sessionId": "sec", "cwd": d.root,
		"timestamp": "2026-01-02T10:00:00Z", "version": "2.1.332",
		"message": map[string]any{"role": "user", "content": "use " + apiKey + " and password=" + password}})
	if err != nil {
		t.Fatal(err)
	}
	files[filepath.Join(project, "sec.jsonl")] = string(secret) + "\n"
	return files
}

// halves keeps the first half of the lines of every file.
func halves(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range files {
		lines := strings.SplitAfter(text, "\n")
		out[name] = strings.Join(lines[:len(lines)/2], "")
	}
	return out
}

func runNative(t *testing.T, steps []step) []Response {
	t.Helper()
	var s session
	var out []Response
	for _, st := range steps {
		for name, text := range st.Files {
			if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if st.Reload {
			state, err := s.save()
			if err != nil || state == nil {
				t.Fatalf("save: %d bytes, %v", len(state), err)
			}
			s = session{}
			if err := s.load(state); err != nil {
				t.Fatal(err)
			}
		}
		r, err := s.run(context.Background(), st.Request, nil)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

var build struct {
	sync.Once
	dir, wasm, exec string
	err             error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if build.dir != "" {
		os.RemoveAll(build.dir)
	}
	os.Exit(code)
}

func runWasm(t *testing.T, d dirs, steps []step) []json.RawMessage {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not in PATH: native/WASM parity NOT verified")
	}
	build.Do(func() {
		if build.dir, build.err = os.MkdirTemp("", "agentops-wasm-"); build.err != nil {
			return
		}
		build.wasm = filepath.Join(build.dir, "agentops.wasm")
		cmd := exec.Command("go", "build", "-o", build.wasm, ".")
		cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			build.err = &exec.ExitError{Stderr: out, ProcessState: cmd.ProcessState}
			t.Logf("%s", out)
			return
		}
		root, err := exec.Command("go", "env", "GOROOT").Output()
		build.exec, build.err = filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"), err
	})
	if build.err != nil {
		t.Fatalf("wasm build: %v", build.err)
	}
	script, out := filepath.Join(d.base, "script.json"), filepath.Join(d.base, "out.json")
	b, err := json.Marshal(map[string]any{"home": filepath.Join(d.base, "home"), "steps": steps})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := exec.Command(node, "testdata/run.cjs", build.exec, build.wasm, script, out).CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, o)
	}
	b, err = os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var results []json.RawMessage
	if err := json.Unmarshal(b, &results); err != nil {
		t.Fatal(err)
	}
	return results
}

// canonical re-encodes JSON so that only values are compared.
func canonical(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// parity runs the steps natively and in WASM over the same paths and requires
// identical responses. It returns the native ones.
func parity(t *testing.T, d dirs, steps []step) []Response {
	t.Helper()
	native := runNative(t, steps)
	for _, dir := range []string{d.claude, d.codex} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	wasm := runWasm(t, d, steps)
	if len(wasm) != len(native) {
		t.Fatalf("wasm returned %d results, native %d", len(wasm), len(native))
	}
	for i := range native {
		b, err := json.Marshal(native[i])
		if err != nil {
			t.Fatal(err)
		}
		want, got := strings.Split(canonical(t, b), "\n"), strings.Split(canonical(t, wasm[i]), "\n")
		for n := range max(len(want), len(got)) {
			if n >= len(want) || n >= len(got) || want[n] != got[n] {
				t.Fatalf("step %d differs at line %d\nnative: %q\n  wasm: %q", i, n,
					want[min(n, len(want)-1)], got[min(n, len(got)-1)])
			}
		}
	}
	return native
}

func inserted(r Response) int { return r.Claude.Inserted + r.Codex.Inserted }

// Fixtures cover repeated message ids, usage records, cumulative counters,
// files without usage, other projects and corrupt lines.
func TestParity(t *testing.T) {
	for _, policy := range []string{config.PolicyMetadata, config.PolicyContent} {
		t.Run(policy, func(t *testing.T) {
			d := newDirs(t)
			files, req := d.fixtures(t), d.request(policy)
			// Full import, then the same sources again.
			got := parity(t, d, []step{{Files: files, Request: req}, {Request: req}})
			full, again := got[0], got[1]
			if len(full.Errors) != 0 || full.Claude.Inserted == 0 || full.Codex.Inserted == 0 {
				t.Fatalf("import: errors=%v claude=%+v codex=%+v", full.Errors, full.Claude, full.Codex)
			}
			if inserted(again) != 0 || len(again.Events) != len(full.Events) {
				t.Errorf("reimport: inserted=%d events %d -> %d", inserted(again), len(full.Events), len(again.Events))
			}
			tokens := full.Reports["demo"].Totals.Tokens
			if tokens.Samples == 0 || tokens.InputTotal == nil || tokens.OutputTotal == nil {
				t.Fatalf("no tokens: %+v", tokens)
			}
			b, err := json.Marshal(full)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{apiKey, password, "SYNTHETIC_OTHER_PROJECT", "SYNTHETIC-OTHERPROJECT"} {
				if bytes.Contains(b, []byte(secret)) {
					t.Errorf("response holds %q", secret)
				}
			}
			if redacted := bytes.Contains(b, []byte("REDACTED")); redacted != (policy == config.PolicyContent) {
				t.Errorf("redacted content present=%v under policy %s", redacted, policy)
			}
		})
	}
}

// Appended lines are read from the cursor, with the same result as one import.
func TestParityIncremental(t *testing.T) {
	d := newDirs(t)
	files, req := d.fixtures(t), d.request(config.PolicyMetadata)
	steps := parity(t, d, []step{{Files: halves(files), Request: req}, {Files: files, Request: req}})
	if err := os.RemoveAll(d.claude); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(d.codex); err != nil {
		t.Fatal(err)
	}
	once := runNative(t, []step{{Files: files, Request: req}})[0]
	if inserted(steps[0]) == 0 || inserted(steps[1]) == 0 {
		t.Fatalf("inserted %d then %d", inserted(steps[0]), inserted(steps[1]))
	}
	a, _ := json.Marshal(steps[1].Reports["demo"].Totals)
	b, _ := json.Marshal(once.Reports["demo"].Totals)
	if string(a) != string(b) {
		t.Errorf("totals differ\nincremental: %s\n       once: %s", a, b)
	}
}

// A saved state gives the same results after a reload, reads nothing again when
// nothing changed, and continues from its cursors when lines were appended.
func TestParityState(t *testing.T) {
	for _, policy := range []string{config.PolicyMetadata, config.PolicyContent} {
		t.Run(policy, func(t *testing.T) {
			d := newDirs(t)
			files, req := d.fixtures(t), d.request(policy)
			// Appended after a reload, then another reload with nothing new.
			got := parity(t, d, []step{{Files: halves(files), Request: req}, {Files: files, Reload: true, Request: req},
				{Reload: true, Request: req}})
			if n := inserted(got[2]); n != 0 {
				t.Errorf("unchanged reload inserted %d", n)
			}
			x, _ := json.Marshal(got[1].Reports)
			y, _ := json.Marshal(got[2].Reports)
			if string(x) != string(y) {
				t.Errorf("reports changed with nothing new\n%s\n%s", x, y)
			}
			for _, dir := range []string{d.claude, d.codex} {
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
			}
			var s session
			for name, text := range files {
				if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(req Request) Response {
				r, err := s.run(context.Background(), req, nil)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			once := run(req)
			a, _ := json.Marshal(got[1].Reports)
			b, _ := json.Marshal(once.Reports)
			if string(a) != string(b) {
				t.Errorf("reports differ after reload\nincremental: %s\n       once: %s", a, b)
			}

			state, err := s.save()
			if err != nil || state == nil {
				t.Fatalf("save: %v", err)
			}
			if again, err := s.save(); err != nil || again != nil {
				t.Errorf("unchanged state saved again: %d bytes %v", len(again), err)
			}
			for _, secret := range []string{apiKey, password} {
				if bytes.Contains(state, []byte(secret)) {
					t.Errorf("state holds a secret")
				}
			}
			s = session{}
			if err := s.load(state); err != nil {
				t.Fatal(err)
			}
			r := run(req)
			if inserted(r) != 0 || len(r.Events) != len(once.Events) {
				t.Errorf("after reload: inserted=%d events %d -> %d", inserted(r), len(once.Events), len(r.Events))
			}
			kept, _ := json.Marshal(r.Reports)
			if string(kept) != string(b) {
				t.Errorf("kept reports differ\n kept: %s\n once: %s", kept, b)
			}
			if again, err := s.save(); err != nil || again != nil {
				t.Errorf("unchanged reimport asks to be saved: %d bytes %v", len(again), err)
			}

			// Another allowlist or privacy setting must not see the saved records.
			other := req
			other.Privacy.MaxContentBytes = 100
			s = session{}
			if err := s.load(state); err != nil {
				t.Fatal(err)
			}
			if r := run(other); inserted(r) != inserted(once) {
				t.Errorf("state used under other settings: inserted=%d, want %d", inserted(r), inserted(once))
			}
			// A damaged state is dropped and everything is read again.
			s = session{}
			if err := s.load(state[:len(state)-1]); err != nil {
				t.Fatal(err)
			}
			if r := run(req); inserted(r) != inserted(once) {
				t.Errorf("damaged state: inserted=%d, want %d", inserted(r), inserted(once))
			}
			if err := s.load([]byte{0xff}); err == nil {
				t.Error("garbage accepted")
			}
		})
	}
}


func TestWindowsParity(t *testing.T) {
 d := newDirs(t)
 root := `C:\Users\Example\repos\demo-game`
 req := d.request(config.PolicyMetadata)
 req.Projects[0].Roots = []string{root}
 files := map[string]string{}
 for _, f := range []struct{ fixture, dest string }{
  {"claude/windows.jsonl", filepath.Join(d.claude, "projects", "C--Users-Example-repos-demo-game", "windows.jsonl")},
  {"codex/windows.jsonl", filepath.Join(d.codex, "sessions", "2026", "11", "20", "rollout-windows.jsonl")},
 } {
  b, err := os.ReadFile(filepath.Join("..", "..", "testdata", f.fixture)); if err != nil { t.Fatal(err) }; files[f.dest] = string(b)
 }
 got := parity(t, d, []step{{Files: files, Request: req}})[0]
 if len(got.Errors) != 0 || got.Claude.Inserted == 0 || got.Codex.Inserted == 0 { t.Fatalf("import: errors=%v claude=%+v codex=%+v", got.Errors, got.Claude, got.Codex) }
}
