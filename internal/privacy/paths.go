package privacy

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	secretDirs = regexp.MustCompile(`(?:^|/)(?:\.ssh|\.aws|\.gnupg|\.kube|\.azure|\.docker|gcloud|secrets?)/`)
	secretFile = regexp.MustCompile(`^(?:\.env(?:\..*)?|.*\.env|\.envrc|\.?auth(?:\.json|\.toml|\.ya?ml)|\.?credentials?(?:\..*)?` +
		`|\.git-credentials|\.netrc|_netrc|\.npmrc|\.pypirc|\.pgpass|\.htpasswd|\.claude\.json|\.?secrets?(?:\..*)?` +
		`|id_(?:rsa|dsa|ecdsa|ed25519).*|.*\.(?:pem|key|p12|pfx|jks|keystore|kdbx|ppk)|.*cookies.*|.*token.*\.json|kubeconfig)$`)
)

// SensitivePath reports files that hold authentication material and must never
// be read or have their content stored.
func SensitivePath(path string) bool {
	p := strings.ToLower(filepath.ToSlash(strings.ReplaceAll(path, `\`, "/")))
	return maySensitivePath(p) && (secretDirs.MatchString(p+"/") || secretFile.MatchString(filepath.Base(p)))
}
