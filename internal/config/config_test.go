package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func project(slug string, roots ...string) Project {
	return Project{Slug: slug, Roots: roots, Sources: []Source{{"claude", "claude2"}}}
}

func TestAuthorize(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside := filepath.Join(base, "game"), filepath.Join(base, "other")
	for _, d := range []string{filepath.Join(root, "sub"), outside, filepath.Join(base, "game-side")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		filepath.Join(root, "escape"):   outside,
		filepath.Join(root, "dangling"): filepath.Join(base, "nowhere"),
		filepath.Join(base, "alias"):    root,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load(write(t, Config{Projects: []Project{project("game", filepath.Join(base, "alias"))}}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Projects[0].Roots[0] != root || c.Projects[0].ContentPolicy != PolicyMetadata {
		t.Fatalf("not normalized: %+v", c.Projects[0])
	}

	tests := []struct {
		name, cwd, provider, account string
		ok                           bool
	}{
		{"root", root, "claude", "claude2", true},
		{"subdir", root + "/sub", "claude", "claude2", true},
		{"removed subdir", root + "/gone/deeper", "claude", "claude2", true},
		{"via symlink", base + "/alias/sub", "claude", "claude2", true},
		{"outside", outside, "claude", "claude2", false},
		{"sibling prefix", base + "/game-side", "claude", "claude2", false},
		{"dotdot", root + "/../other", "claude", "claude2", false},
		{"symlink escape", root + "/escape", "claude", "claude2", false},
		{"escape then missing", root + "/escape/x", "claude", "claude2", false},
		{"dangling symlink", root + "/dangling/x", "claude", "claude2", false},
		{"relative", "game", "claude", "claude2", false},
		{"empty", "", "claude", "claude2", false},
		{"other account", root, "claude", "claude1", false},
		{"other provider", root, "codex", "claude2", false},
	}
	for _, tc := range tests {
		_, err := c.Authorize(tc.cwd, tc.provider, tc.account)
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: err=%v", tc.name, err)
		}
	}
}

func TestLoadRejects(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tests := map[string]any{
		"no projects":  Config{},
		"filesystem /": Config{Projects: []Project{project("a", "/")}},
		"home":         Config{Projects: []Project{project("a", home)}},
		"tilde":        Config{Projects: []Project{project("a", "~")}},
		"relative":     Config{Projects: []Project{project("a", "x")}},
		"overlap":      Config{Projects: []Project{project("a", dir), project("b", dir+"/x")}},
		"duplicate":    Config{Projects: []Project{project("a", dir+"/1"), project("a", dir+"/2")}},
		"no sources":   Config{Projects: []Project{{Slug: "a", Roots: []string{dir}}}},
		"email label":  Config{Projects: []Project{{Slug: "a", Roots: []string{dir}, Sources: []Source{{"claude", "a@b.c"}}}}},
		"unknown key":  map[string]any{"projects": []Project{project("a", dir)}, "token": "x"},
	}
	for name, v := range tests {
		if _, err := Load(write(t, v)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPrivacySettings(t *testing.T) {
	dir := t.TempDir()
	c := Config{Projects: []Project{project("a", dir)}, Privacy: Privacy{ContentRetentionDays: 7}}
	got, err := Load(write(t, c))
	if err != nil {
		t.Fatal(err)
	}
	if p := got.PrivacySettings(); p.ContentRetentionDays != 7 || p.MetadataRetentionDays != 180 || p.MaxContentBytes != 64<<10 {
		t.Fatalf("%+v", p)
	}
	for _, bad := range []Privacy{{ContentRetentionDays: -1}, {MaxContentBytes: -1}, {Patterns: []string{"("}}} {
		c.Privacy = bad
		if _, err := Load(write(t, c)); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestNew(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	source := []Source{{Provider: "claude", Account: "claude2"}}
	in := Config{Projects: []Project{{Slug: "demo", Roots: []string{root + "/"}, Sources: source}}}
	c, err := New(in)
	if err != nil {
		t.Fatal(err)
	}
	if c.Projects[0].ContentPolicy != PolicyMetadata || in.Projects[0].ContentPolicy != "" || in.Projects[0].Roots[0] != root+"/" {
		t.Errorf("defaults or argument: got %+v, argument %+v", c.Projects[0], in.Projects[0])
	}
	if _, err := c.Authorize(root, "claude", "claude2"); err != nil {
		t.Error(err)
	}
	for name, bad := range map[string]Config{
		"no projects": {},
		"broad root":  {Projects: []Project{{Slug: "demo", Roots: []string{"/"}, Sources: source}}},
	} {
		if _, err := New(bad); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}


func TestWindowsAuthorization(t *testing.T) {
 tests := []struct{ root, cwd string; ok bool }{
  {`C:\Users\x\repos\a`, `c:/USERS/X/repos/A/sub`, true},
  {`C:\Users\x\repos\a`, `C:\Users\x\repos\ab`, false},
  {`C:\Users\x\repos\a`, `D:\Users\x\repos\a`, false},
  {`C:\Users\x\repos\a`, `C:\Users\x\repos\a\..\b`, false},
  {`\\Server\Share\repos\a`, `//server/share/REPOS/A/sub`, true},
  {`\\Server\Share\repos\a`, `\\server\other\repos\a`, false},
  {`/tmp/AgentOps`, `/tmp/agentops`, false},
 }
 for _, tc := range tests {
  c, err := New(Config{Projects: []Project{project("demo", tc.root)}})
  if err != nil { t.Errorf("root %q: %v", tc.root, err); continue }
  _, err = c.Authorize(tc.cwd, "claude", "claude2")
  if (err == nil) != tc.ok { t.Errorf("%q / %q: %v", tc.root, tc.cwd, err) }
 }
 for _, root := range []string{`C:\`, `C:\Users`, `c:/users/x`, `\\server\share`, `\\server\share\Users\x`} {
  if _, err := New(Config{Projects: []Project{project("demo", root)}}); err == nil { t.Errorf("broad root accepted: %q", root) }
 }
}
