package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agentops/internal/config"
	"agentops/internal/store"
)

// Source and Version identify the events of this collector.
const (
	Source  = "git"
	Version = "git/1"
)

// Options selects what to collect. Task is an explicit association: it applies
// to worktree changes and to the commits of an explicit Range, never to the
// default history.
type Options struct {
	CWD, Provider, Account string
	Task, Range            string
	Max                    int // commits; default 50
}

// Result counts what was read and written.
type Result struct{ Commits, WorktreeChanges, Inserted, Duplicates int }

// Authorize returns the project of cwd and the root of its repository, which
// must itself be inside the project roots.
func Authorize(ctx context.Context, authz store.Authorizer, cwd, provider, account string) (config.Project, string, error) {
	p, err := authz.Authorize(cwd, provider, account)
	if err != nil {
		return p, "", err
	}
	root, err := Root(ctx, cwd)
	if err != nil {
		return p, "", err
	}
	canon, err := config.Canonical(root)
	if err != nil || !p.Contains(canon) {
		return p, "", fmt.Errorf("%w: repository root outside authorized roots", config.ErrUnauthorized)
	}
	return p, canon, nil
}

// Collect persists git.commit and git.change events. The first record of a
// commit wins, including its association.
func Collect(ctx context.Context, st *store.Store, authz store.Authorizer, o Options) (Result, error) {
	var res Result
	if o.Task != "" && !trailerRe.MatchString(o.Task) {
		return res, fmt.Errorf("%w: task must be a short label", store.ErrInvalidEvent)
	}
	p, root, err := Authorize(ctx, authz, o.CWD, o.Provider, o.Account)
	if err != nil {
		return res, err
	}
	if o.Max <= 0 {
		o.Max = 50
	}
	commits, err := Log(ctx, root, o.Range, o.Max)
	if err != nil {
		return res, err
	}
	state, err := Snapshot(ctx, root)
	if err != nil {
		return res, err
	}

	var events []store.Event
	add := func(kind, native, task, evidence string, at time.Time, meta map[string]any) {
		ts := at.UTC().Format(time.RFC3339Nano)
		meta["association"] = evidence
		events = append(events, store.Event{Source: Source, SourceVersion: Version, Provider: o.Provider,
			Account: o.Account, CWD: o.CWD, Project: p.Slug, NativeID: p.Slug + "/" + native, TaskID: task,
			CorrelationID: task, Kind: kind, Timestamp: &ts, Quality: "observed", PayloadMetadata: meta})
	}
	for _, c := range commits {
		task, evidence := c.Task, "trailer"
		if o.Task != "" && o.Range != "" {
			task, evidence = o.Task, "explicit"
		}
		if task == "" {
			evidence = "unknown"
		}
		add("git.commit", "commit/"+c.Hash, task, evidence, c.Time,
			map[string]any{"revision": c.Hash, "files": len(c.Changes), "parents": c.Parents})
		for _, ch := range c.Changes {
			add("git.change", "commit/"+c.Hash+"/"+pathID(ch.Path), task, evidence, c.Time,
				changeMeta(ch, "commit", c.Hash))
		}
	}
	task, evidence := o.Task, "explicit"
	if task == "" {
		evidence = "unknown"
	}
	now := time.Now()
	for _, ch := range state.Changes {
		meta := changeMeta(ch, "worktree", state.Revision)
		meta["state"] = state.Fingerprint
		add("git.change", "worktree/"+state.Fingerprint+"/"+pathID(ch.Path), task, evidence, now, meta)
	}
	r, err := st.Apply(ctx, store.Batch{Events: events})
	if err != nil {
		return res, err
	}
	return Result{len(commits), len(state.Changes), r.Inserted, r.Duplicates}, nil
}

func pathID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8])
}

func changeMeta(c Change, scope, revision string) map[string]any {
	path := strings.ToValidUTF8(c.Path, "?")
	meta := map[string]any{"scope": scope, "change": c.Status, "revision": revision}
	if len(path) > 256 {
		cut := 256
		for !utf8.RuneStart(path[cut]) {
			cut--
		}
		path, meta["path_truncated"] = path[:cut], true
	}
	meta["path"] = path
	return meta
}
