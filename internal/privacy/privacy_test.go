package privacy

import (
	"errors"
	"strings"
	"testing"
)

// All values are synthetic. Each case lists fragments that must disappear.
func TestRedaction(t *testing.T) {
	s, err := New([]string{`ACME-\d{6}`})
	if err != nil {
		t.Fatal(err)
	}
	const key = "-----BEGIN RSA PRIVATE KEY-----\nMIIEfakeLINE1\nfakeLINE2\n"
	for name, tc := range map[string]struct{ in, secret string }{
		"jwt":          {"x eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl y", "eyJzdWIi"},
		"bearer":       {"use Bearer abc123def456ghi", "abc123def456"},
		"auth header":  {`curl -H "Authorization: Basic dXNlcjpwYXNz" u`, "dXNlcjpwYXNz"},
		"cookie":       {"Cookie: a=cookieval1; b=cookieval2", "cookieval"},
		"private key":  {"k:\n" + key + "-----END RSA PRIVATE KEY-----\nok", "fakeLINE"},
		"unterminated": {key, "fakeLINE"},
		"api key":      {"sk-ant-api03-abcdefghijklmnop", "abcdefghijklmnop"},
		"github":       {"ghp_abcdefghijklmnopqrstuvwxyz0123", "abcdefghij"},
		"aws":          {"AKIAABCDEFGHIJKLMNOP", "ABCDEFGHIJ"},
		"url":          {"postgres://admin:pa55w0rd@db/x", "pa55w0rd"},
		"query":        {"https://x/y?access_token=qqq111&a=1", "qqq111"},
		"env":          {"export DB_PASSWORD=hunter2\nAWS_SECRET_ACCESS_KEY='abc/def+ghi'", "hunter2"},
		"env quoted":   {"AWS_SECRET_ACCESS_KEY='abc/def+ghi'", "abc/def"},
		"multiline":    {"SECRET=\"line-one\nline-two\"", "line-two"},
		"yaml block":   {"password: |\n  blockone\n  blocktwo\nnext: 1", "blocktwo"},
		"cli":          {"login --password s3cretpw --token=tok999 -x", "s3cretpw"},
		"cli token":    {"login --token=tok999", "tok999"},
		"curl user":    {"curl -u bob:s3cretpw http://x", "s3cretpw"},
		"json args":    {`{"input":{"password":["nested1"],"command":"export API_KEY=nested2"}}`, "nested"},
		"escaped json": {`log: {\"client_secret\": \"esc123\"} tail`, "esc123"},
		"entropy":      {"value Zx9Qm2Lp7Rt4Vb8Nc1Ks6Hd3Fg5Jw0Ya", "Zx9Qm2Lp"},
		"custom":       {"id ACME-123456", "123456"},
		"portuguese":   {"senha: abacaxi9", "abacaxi9"},
	} {
		r, err := s.Sanitize(tc.in, 0)
		if err != nil || strings.Contains(r.Text, tc.secret) || len(r.Flags) == 0 {
			t.Errorf("%s: %q flags=%v err=%v", name, r.Text, r.Flags, err)
		}
	}
	if r, err := s.Sanitize(`{"password":"dup111","password":null}`, 0); err != nil || strings.Contains(r.Text, "dup111") {
		t.Errorf("duplicate key: %q %v", r.Text, err)
	}
	for _, in := range []string{
		"go test ./... passed in 3s", `{"input_tokens": 120, "max_tokens": 5}`,
		"commit 3f2a9c1d4e5b6a7f8091a2b3c4d5e6f708192a3b", "the bearer of news",
	} {
		if r, err := s.Sanitize(in, 0); err != nil || len(r.Flags) != 0 {
			t.Errorf("false positive %q: %v %v", in, r.Flags, err)
		}
	}
}

func TestBlockTruncateAndPatterns(t *testing.T) {
	s, _ := New(nil)
	for _, in := range []string{"a\x00b", "\xff\xfe", strings.Repeat("a", MaxInputBytes+1),
		"MIIEfake\n-----END PRIVATE KEY-----"} {
		if r, err := s.Sanitize(in, 0); !errors.Is(err, ErrBlocked) || r.Text != "" {
			t.Errorf("not blocked: %d bytes", len(in))
		}
	}
	// A secret crossing the limit is redacted before the cut.
	r, err := s.Sanitize("ááá password=abcdefghij tail", 20)
	if err != nil || strings.Contains(r.Text, "abc") || len(r.Text) > 20 || r.Omitted != r.SanitizedSize-len(r.Text) ||
		r.Omitted == 0 || r.OriginalSize != 31 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, p := range []string{"(SECRET-VALUE", "x*"} {
		if _, err := New([]string{p}); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: %v", p, err)
		}
	}
}

func TestSensitivePath(t *testing.T) {
	for _, p := range []string{"/h/.claude-conta2/.credentials.json", "/h/.codex/auth.json", ".env", "a/.env.local",
		"/h/.ssh/config", "/h/.aws/credentials", "x/server.pem", "id_ed25519", ".npmrc", ".netrc", "secrets.yaml",
		`C:\u\.SSH\known_hosts`, "/h/.claude.json"} {
		if !SensitivePath(p) {
			t.Errorf("allowed %q", p)
		}
	}
	for _, p := range []string{"main.go", "docs/authentication.md", "internal/auth/auth.go", "README.md", "environment.ts"} {
		if SensitivePath(p) {
			t.Errorf("excluded %q", p)
		}
	}
}
