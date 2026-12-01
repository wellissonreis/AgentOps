package metrics

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// flatObject decodes the usual stored metadata, a compact object of scalars
// without string escapes, several times faster than encoding/json: reading the
// records of a memory store is the bulk of an unchanged reimport in WASM. It
// reports false for anything else, which then goes to encoding/json.
func flatObject(s string) (map[string]any, bool) {
	if len(s) < 2 || s[0] != '{' || !utf8.ValidString(s) {
		return nil, false
	}
	m := map[string]any{}
	if s == "{}" {
		return m, true
	}
	i := 1
	str := func() (string, bool) {
		if i >= len(s) || s[i] != '"' {
			return "", false
		}
		end := strings.IndexByte(s[i+1:], '"')
		if end < 0 {
			return "", false
		}
		v := s[i+1 : i+1+end]
		for j := 0; j < len(v); j++ {
			if v[j] == '\\' || v[j] < 0x20 {
				return "", false
			}
		}
		i += end + 2
		return v, true
	}
	for {
		key, ok := str()
		if !ok || i >= len(s) || s[i] != ':' {
			return nil, false
		}
		i++
		if i >= len(s) {
			return nil, false
		}
		var value any
		switch {
		case s[i] == '"':
			if value, ok = str(); !ok {
				return nil, false
			}
		case strings.HasPrefix(s[i:], "true"):
			value, i = true, i+4
		case strings.HasPrefix(s[i:], "false"):
			value, i = false, i+5
		case strings.HasPrefix(s[i:], "null"):
			i += 4
		default:
			n := numberLen(s[i:])
			f, err := strconv.ParseFloat(s[i:i+n], 64)
			if n == 0 || err != nil {
				return nil, false
			}
			value, i = f, i+n
		}
		m[key] = value
		switch {
		case i == len(s)-1 && s[i] == '}':
			return m, true
		case i < len(s) && s[i] == ',':
			i++
		default:
			return nil, false
		}
	}
}

// numberLen is the length of the JSON number that starts s, 0 if none does.
func numberLen(s string) int {
	i := 0
	digits := func() bool {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > start
	}
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i < len(s) && s[i] == '0' {
		i++
	} else if !digits() {
		return 0
	}
	if i < len(s) && s[i] == '.' {
		i++
		if !digits() {
			return 0
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if !digits() {
			return 0
		}
	}
	return i
}
