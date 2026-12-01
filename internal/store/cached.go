package store

import "agentops/internal/config"

type authKey struct{ cwd, provider, account string }

type authResult struct {
	project config.Project
	err     error
}

type cachedAuthorizer struct {
	next Authorizer
	seen map[authKey]authResult
}

// CachedAuthorizer remembers the answers of a. Each one resolves symlinks, one
// lstat per path component, and under js every lstat crosses into the host.
// Keep it only for a short unit of work (a batch or one import run), so that a
// later change on disk is seen. It is not safe for concurrent use.
func CachedAuthorizer(a Authorizer) Authorizer {
	return &cachedAuthorizer{next: a, seen: map[authKey]authResult{}}
}

// Authorize implements Authorizer.
func (c *cachedAuthorizer) Authorize(cwd, provider, account string) (config.Project, error) {
	k := authKey{cwd, provider, account}
	r, ok := c.seen[k]
	if !ok {
		r.project, r.err = c.next.Authorize(cwd, provider, account)
		c.seen[k] = r
	}
	return r.project, r.err
}
