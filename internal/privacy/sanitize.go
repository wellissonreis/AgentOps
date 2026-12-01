package privacy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrBlocked means the text cannot be sanitized safely and must be discarded.
// It never carries any part of the input.
var ErrBlocked = errors.New("content blocked: cannot be sanitized safely")

// MaxInputBytes is the largest text the sanitizer accepts.
const MaxInputBytes = 4 << 20

// Result is sanitized text with its provenance.
type Result struct {
	Text          string
	OriginalSize  int
	SanitizedSize int // before truncation
	Omitted       int // bytes cut by truncation
	SHA256        string
	Flags         []string // sorted rule names; never values
}

type rule struct {
	name string
	re   *regexp.Regexp
	// keep is the capture group preserved in front of the replacement, 0 none.
	keep int
	// may rejects texts that re cannot match (see prefilter.go); nil runs re
	// on every text.
	may func(text, low string) bool
}

// value matches what follows a sensitive name: YAML block, quoted (possibly
// multiline or unterminated), JSON-escaped or bare.
const value = `(?:[|>][-+]?[ \t]*\r?\n(?:(?:[ \t]+[^\n]*|[ \t]*\r?)(?:\n|\z))+` +
	`|\\+"[^"\r\n]*"?` +
	`|"(?:\\.|[^"\\])*(?:"|\z)` +
	`|'[^']*(?:'|\z)` +
	"|[^\\s\"',;&}]+)"

const sensitiveName = `(?:(?:password|passwd|passphrase|senha|secret|api[_-]?key|access[_-]?key|private[_-]?key|credential)[\w.-]*` +
	`|(?:token|pwd|cookie|session[_-]?id)(?:[_-](?:id|value|key))?)`

var rules = []rule{
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`), 0, mayPrivateKey},
	{"url_credentials", regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/?#"']+@`), 1, mayURLCredentials},
	{"authorization", regexp.MustCompile(`(?i)(authorization\\*["']?[ \t]*[:=][ \t]*\\*["']?)([^\r\n"'\\]+)`), 1, mayAuthorization},
	{"cookie", regexp.MustCompile(`(?i)(\b(?:set-)?cookie\\*["']?[ \t]*:[ \t]*)[^\r\n]+`), 1, mayCookie},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*){2,4}`), 0, mayJWT},
	{"bearer", regexp.MustCompile(`(?i)(\bbearer[ \t]+)[A-Za-z0-9._~+/=-]{8,}`), 1, mayBearer},
	{"api_key", regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}` +
		`|(?:AKIA|ASIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|xox[abposr]-[A-Za-z0-9-]{10,}|[sr]k_(?:live|test)_[A-Za-z0-9]{10,}` +
		`|glpat-[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{30,}|hf_[A-Za-z0-9]{30,})`), 0, mayAPIKey},
	{"cli_secret", regexp.MustCompile(`(?i)((?:--?(?:password|passwd|token|secret|api[_-]?key|client[_-]secret|access[_-]token)(?:[ \t]+|=)` +
		`|(?:\s)(?:-u|--user)[ \t]+["']?[^\s:"']+:))` + value), 1, mayCLISecret},
	{"sensitive_value", regexp.MustCompile(`(?i)(` + sensitiveName + `\\*["']?\s*(?::=|=>|[:=])\s*)` + value), 1, maySensitiveValue},
}

var (
	sensitiveKey = regexp.MustCompile(`(?i)(?:` + sensitiveName + `|authorization)$`)
	tokenRe      = regexp.MustCompile(`[A-Za-z0-9_+=-]{32,}`)
	keyMarker    = regexp.MustCompile(`PRIVATE KEY(?: BLOCK)?-----`)
)

// Sanitizer is safe for concurrent use.
type Sanitizer struct{ rules []rule }

// New adds user patterns (RE2) to the built-in rules. Errors do not echo the
// pattern, which may itself contain a literal secret.
func New(patterns []string) (*Sanitizer, error) {
	var all []rule
	for i, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil || re.MatchString("") {
			return nil, fmt.Errorf("privacy pattern %d is invalid or matches empty text", i)
		}
		all = append(all, rule{"custom", re, 0, nil})
	}
	return &Sanitizer{append(all, rules...)}, nil
}

func mark(name string) string { return "[REDACTED:" + name + "]" }

// known applies the format and name based rules.
func (s *Sanitizer) known(text string, flags map[string]bool) string {
	var low string // fold(text), computed again when a rule rewrites it
	folded := false
	for _, r := range s.rules {
		if r.may != nil {
			if !folded {
				low, folded = fold(text), true
			}
			if !r.may(text, low) {
				continue
			}
		}
		out := r.re.ReplaceAllStringFunc(text, func(m string) string {
			prefix := ""
			if r.keep > 0 {
				g := r.re.FindStringSubmatchIndex(m)
				// A match that depends on outside context is redacted whole.
				if g != nil && g[2*r.keep+1] >= 0 {
					prefix = m[:g[2*r.keep+1]]
				}
				if strings.HasPrefix(strings.TrimLeft(m[len(prefix):], `\"'`), "[REDACTED:") {
					return m
				}
			}
			flags[r.name] = true
			if r.name == "url_credentials" {
				return prefix + mark(r.name) + "@"
			}
			return prefix + mark(r.name)
		})
		if out != text {
			text, folded = out, false
		}
	}
	return text
}

func (s *Sanitizer) text(text string, flags map[string]bool) string {
	text = s.known(text, flags)
	if !hasRun(text, minToken) {
		return text
	}
	return tokenRe.ReplaceAllStringFunc(text, func(t string) string {
		if !random(t) {
			return t
		}
		flags["high_entropy"] = true
		return mark("high_entropy")
	})
}

// random reports mixed-case alphanumeric tokens with high character entropy.
func random(t string) bool {
	var upper, lower, digit bool
	freq := map[rune]float64{}
	for _, c := range t {
		upper = upper || c >= 'A' && c <= 'Z'
		lower = lower || c >= 'a' && c <= 'z'
		digit = digit || c >= '0' && c <= '9'
		freq[c]++
	}
	var h float64
	for _, n := range freq {
		p := n / float64(len(t))
		h -= p * math.Log2(p)
	}
	return upper && lower && digit && h >= 4
}

// HasSecret applies only the format, name and user rules. It is meant for
// identifiers, which are random by nature and cannot be rewritten without
// breaking deduplication.
func (s *Sanitizer) HasSecret(id string) bool {
	flags := map[string]bool{}
	s.known(id, flags)
	return len(flags) > 0
}

// Field sanitizes a short value stored under name (a metadata entry or column).
func (s *Sanitizer) Field(name string, v any) any {
	if v != nil && isSensitiveKey(name) {
		return mark("sensitive_value")
	}
	if str, ok := v.(string); ok {
		return s.String(str)
	}
	return v
}

// String sanitizes a short value. Blocked values are replaced entirely.
func (s *Sanitizer) String(v string) string {
	r, err := s.Sanitize(v, 0)
	if err != nil {
		return mark("blocked")
	}
	return r.Text
}

// Sanitize redacts text and then truncates it to maxBytes (0 means no limit).
// Truncation comes last so that it cannot split a secret and hide it from the
// rules.
func (s *Sanitizer) Sanitize(text string, maxBytes int) (Result, error) {
	res := Result{OriginalSize: len(text)}
	if len(text) > MaxInputBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return Result{}, ErrBlocked
	}
	flags := map[string]bool{}
	out, ok := s.json(text, flags)
	if !ok {
		out = s.text(text, flags)
	}
	if isKeyMarker(out) { // e.g. the tail of a key without its header
		return Result{}, ErrBlocked
	}
	res.SanitizedSize = len(out)
	if maxBytes > 0 && len(out) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		res.Omitted, out = len(out)-cut, out[:cut]
		flags["truncated"] = true
	}
	sum := sha256.Sum256([]byte(out))
	res.Text, res.SHA256 = out, hex.EncodeToString(sum[:])
	for f := range flags {
		res.Flags = append(res.Flags, f)
	}
	slices.Sort(res.Flags)
	return res, nil
}

// json redacts a whole JSON object or array. The document is always
// re-encoded, so a value shadowed by a duplicate key cannot survive.
func (s *Sanitizer) json(text string, flags map[string]bool) (string, bool) {
	t := strings.TrimSpace(text)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", false
	}
	v = s.walk(v, flags)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", false
	}
	return strings.TrimSuffix(b.String(), "\n"), true
}

func (s *Sanitizer) walk(v any, flags map[string]bool) any {
	switch x := v.(type) {
	case string:
		return s.text(x, flags)
	case []any:
		for i := range x {
			x[i] = s.walk(x[i], flags)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			key := s.text(k, flags)
			if item != nil && isSensitiveKey(k) {
				flags["sensitive_value"] = true
				out[key] = mark("sensitive_value")
			} else {
				out[key] = s.walk(item, flags)
			}
		}
		return out
	}
	return v
}
