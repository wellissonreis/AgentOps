package privacy

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fragments cover every literal of the rules, in the case variants that (?i)
// accepts (including U+017F and U+212A), plus separators and values.
var fragments = []string{
	"-----BEGIN ", "RSA ", "PRIVATE KEY", " BLOCK", "-----", "-----END ", "://", "@", "user:pw", "https", "/", "//",
	"authorization", "Authorization", "AUTHORIZATION", "cookie", "Cookie", "cooKie", "Set-", "set-cookie",
	"eyJ", "eyj", ".", "..", "bearer", "Bearer", "BEARER",
	"sk-", "SK-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "AKIA", "ASIA", "AIza", "xox", "xoxb-", "sk_live_",
	"sk_test_", "rk_live_", "rk_test_", "glpat-", "npm_", "hf_",
	"-", "--", "password", "PassWord", "paſſword", "passwd", "passphrase", "senha", "SENHA", "secret", "ſecret",
	"api_key", "apikey", "api-key", "API_KEY", "apiKey", "access_key", "accesskey", "access-key", "access-token", "access_token",
	"client_secret", "client-secret", "private_key", "privatekey", "private-key", "credential", "token", "ToKen", "pwd",
	"session_id", "sessionid", "session-id", "_id", "_value", "_key", "u ", "-u", "--user", "bob:",
	"=", ":", ":=", "=>", " ", "  ", "\t", "\n", "\"", "'", "\\", "\\\"", "|", ">", ",", ";", "&", "{", "}", "[", "]",
	"hunter2", "abcDEF123456", "Zx9Qm2Lp7Rt4Vb8Nc1Ks6Hd3Fg5Jw0Ya", "0123456789", "abcdefghijklmnopqrstuvwxyz", "_", "+",
	"ção", "ſ", "K", "İ", "\xff", "[REDACTED:api_key]",
	".ssh", ".aws", ".gnupg", ".kube", ".azure", ".docker", "gcloud", "secrets", ".env", ".envrc", "auth", ".json", ".toml",
	".yaml", "credentials", ".git-credentials", ".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".htpasswd",
	".claude.json", "id_rsa", "id_ed25519", ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".ppk", "cookies",
	"kubeconfig", "home", "src", "x",
}

// unfiltered is the same sanitizer with every rule run on every text.
func unfiltered(s *Sanitizer) *Sanitizer {
	rules := append([]rule(nil), s.rules...)
	for i := range rules {
		rules[i].may = nil
	}
	return &Sanitizer{rules}
}

// checkPrefilters requires every literal prefilter to accept what its regexp
// matches, and the results to equal those without prefilters.
func checkPrefilters(t *testing.T, s, ref *Sanitizer, in string) {
	t.Helper()
	low := fold(in)
	for _, r := range s.rules {
		if r.may != nil && r.re.MatchString(in) && !r.may(in, low) {
			t.Fatalf("rule %s: prefilter drops a match in %q", r.name, in)
		}
	}
	if tokenRe.MatchString(in) != hasRun(in, minToken) {
		t.Fatalf("token run prefilter differs on %q", in)
	}
	if keyMarker.MatchString(in) != isKeyMarker(in) {
		t.Fatalf("key marker differs on %q", in)
	}
	if sensitiveKey.MatchString(in) != isSensitiveKey(in) {
		t.Fatalf("sensitive key differs on %q", in)
	}
	p := strings.ToLower(filepath.ToSlash(strings.ReplaceAll(in, `\`, "/")))
	if want := secretDirs.MatchString(p+"/") || secretFile.MatchString(filepath.Base(p)); SensitivePath(in) != want {
		t.Fatalf("sensitive path differs on %q: want %v", in, want)
	}
	a, b := map[string]bool{}, map[string]bool{}
	// s.text never walks JSON, so it is deterministic.
	if x, y := s.text(in, a), ref.text(in, b); x != y || !reflect.DeepEqual(a, b) {
		t.Fatalf("text differs on %q: %q %v, unfiltered %q %v", in, x, a, y, b)
	}
	x, xerr := s.Sanitize(in, 100)
	y, yerr := ref.Sanitize(in, 100)
	// JSON keys redacted to the same mark collapse, and which value survives
	// follows the random map order, with or without prefilters: accept any
	// result the unfiltered rules can also produce.
	for i := 0; i < 200 && !reflect.DeepEqual(x, y) && strings.Contains(x.Text, `"[REDACTED:`); i++ {
		y, yerr = ref.Sanitize(in, 100)
	}
	if xerr != yerr || !reflect.DeepEqual(x, y) {
		t.Fatalf("Sanitize differs on %q: %+v %v, unfiltered %+v %v", in, x, xerr, y, yerr)
	}
	if s.HasSecret(in) != ref.HasSecret(in) {
		t.Fatalf("HasSecret differs on %q", in)
	}
}

func TestPrefilterEquivalence(t *testing.T) {
	s, err := New([]string{`ACME-\d{6}`})
	if err != nil {
		t.Fatal(err)
	}
	ref := unfiltered(s)
	r := rand.New(rand.NewPCG(1, 2))
	for range 60000 {
		var b strings.Builder
		for range 1 + r.IntN(9) {
			b.WriteString(fragments[r.IntN(len(fragments))])
		}
		checkPrefilters(t, s, ref, b.String())
	}
}

func FuzzPrefilterEquivalence(f *testing.F) {
	for _, s := range fragments {
		f.Add(s + "=value " + s)
	}
	s, _ := New(nil)
	ref := unfiltered(s)
	f.Fuzz(func(t *testing.T, in string) { checkPrefilters(t, s, ref, in) })
}

// Every line and JSON string of real logs, when a directory is given. Nothing is
// kept or printed unless it differs.
func TestPrefilterRealLogs(t *testing.T) {
	dir := os.Getenv("AGENTOPS_PREFILTER_DIR")
	if dir == "" {
		t.Skip("AGENTOPS_PREFILTER_DIR not set")
	}
	s, _ := New(nil)
	ref := unfiltered(s)
	seen := map[string]bool{}
	check := func(in string) {
		if len(in) > 1<<16 || seen[in] {
			return
		}
		if len(in) < 200 {
			seen[in] = true
		}
		checkPrefilters(t, s, ref, in)
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			check(x)
		case []any:
			for _, i := range x {
				walk(i)
			}
		case map[string]any:
			for k, i := range x {
				check(k)
				walk(i)
			}
		}
	}
	lines := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 32<<20)
		for sc.Scan() {
			lines++
			var v any
			if json.Unmarshal(sc.Bytes(), &v) == nil {
				walk(v)
			}
			if lines%20 == 0 {
				check(sc.Text())
			}
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d lines checked", lines)
}
