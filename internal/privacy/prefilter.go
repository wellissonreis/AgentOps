package privacy

import "strings"

// Literal prefilters. Each one accepts every text its regexp can match, so that
// running the regexp only when it accepts never changes a result. Identifiers
// and metadata, which almost never match, then cost a few substring searches.
// TestPrefilterEquivalence compares them with the regexps alone.

const minToken = 32 // as in tokenRe

// fold lowers a text so that a literal search finds every (?i) match: besides
// the ASCII cases, (?i) also takes U+017F for "s" and U+212A, which ToLower
// already turns into "k".
func fold(s string) string {
	s = strings.ToLower(s)
	if strings.Contains(s, "ſ") {
		s = strings.ReplaceAll(s, "ſ", "s")
	}
	return s
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// mayName reports whether a folded text may hold a sensitiveName.
func mayName(low string) bool {
	return containsAny(low, "password", "passwd", "passphrase", "senha", "secret", "credential", "token", "pwd", "cookie",
		"api_key", "api-key", "apikey", "access_key", "access-key", "accesskey",
		"private_key", "private-key", "privatekey", "session_id", "session-id", "sessionid")
}

// The may functions receive the text and its fold.
func mayPrivateKey(text, _ string) bool { return strings.Contains(text, "-----BEGIN ") }

func mayURLCredentials(text, _ string) bool {
	return strings.Contains(text, "://") && strings.Contains(text, "@")
}

func mayAuthorization(_, low string) bool { return strings.Contains(low, "authorization") }

func mayCookie(_, low string) bool { return strings.Contains(low, "cookie") }

func mayJWT(text, _ string) bool { return strings.Contains(text, "eyJ") }

func mayBearer(_, low string) bool { return strings.Contains(low, "bearer") }

func mayAPIKey(text, _ string) bool {
	return containsAny(text, "sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "AKIA", "ASIA", "AIza", "xox",
		"k_live_", "k_test_", "glpat-", "npm_", "hf_")
}

func mayCLISecret(_, low string) bool {
	return containsAny(low, "-password", "-passwd", "-token", "-secret", "-api", "-client", "-access",
		"-u ", "-u\t", "--user ", "--user\t")
}

func maySensitiveValue(text, low string) bool {
	return strings.ContainsAny(text, ":=") && mayName(low)
}

// hasRun is tokenRe.MatchString.
func hasRun(s string, n int) bool {
	run := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '+', c == '=', c == '-':
			if run++; run >= n {
				return true
			}
		default:
			run = 0
		}
	}
	return false
}

// isKeyMarker is keyMarker.MatchString.
func isKeyMarker(s string) bool {
	return strings.Contains(s, "PRIVATE KEY") && containsAny(s, "PRIVATE KEY-----", "PRIVATE KEY BLOCK-----")
}

// isSensitiveKey is sensitiveKey.MatchString.
func isSensitiveKey(k string) bool {
	low := fold(k)
	return (mayName(low) || strings.Contains(low, "authorization")) && sensitiveKey.MatchString(k)
}

// maySensitivePath accepts every lowercased path that secretDirs or secretFile
// can match.
func maySensitivePath(p string) bool {
	return containsAny(p, ".ssh", ".aws", ".gnupg", ".kube", ".azure", ".docker", "gcloud", "secret",
		".env", "auth", "credential", ".git-credentials", ".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".htpasswd",
		".claude.json", "id_", ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".ppk", "cookies", "token",
		"kubeconfig")
}
