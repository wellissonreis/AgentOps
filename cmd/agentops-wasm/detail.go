// Detail is what the page needs to filter by local date, project, model and
// account: one row per usage sample and one per prompt, tool call, tool error
// and compaction. It carries labels, counts and times; never conversation text,
// commands or outputs.
package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"time"

	"agentops/internal/metrics"
	"agentops/internal/store"
)

//go:embed detail.go
var detailSource []byte

// derivedVersion identifies the code that computes the cached reports and detail.
func derivedVersion() string {
	v := metrics.ReportVersion()
	if v == "" {
		return ""
	}
	h := sha256.Sum256(detailSource)
	return v + "+" + hex.EncodeToString(h[:])
}

// Kinds of a Detail event.
const (
	evPrompt = iota
	evToolCall
	evToolError
	evCompaction
)

// Detail uses tuples: histories have hundreds of thousands of rows.
type Detail struct {
	Models   []string        `json:"models"`
	Tools    []string        `json:"tools"`
	Sessions []DetailSession `json:"sessions"`
	// [session, ts in ms or null, model or -1, subagent 0|1, input total,
	// input uncached, cache read, cache write, output, reasoning]
	Requests [][]any `json:"requests"`
	// [session, ts in ms or null, kind, tool or -1]
	Events [][]any `json:"events"`
}

// DetailSession is the metadata of one session.
type DetailSession struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Dir      string `json:"dir"` // working directory; "" when not observed
	Branch   string `json:"branch,omitempty"`
	Version  string `json:"version,omitempty"`
	Quota    *Quota `json:"quota,omitempty"`
}

// Quota is the last share of a plan window the source reported; never tokens.
type Quota struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes float64 `json:"window_minutes"`
	Plan          string  `json:"plan,omitempty"`
}

func sessionKey(provider, account, id string) string { return provider + "/" + account + "/" + id }

// dirSink records the working directory of each session, which the store drops:
// only that of committed, so authorized, events. The shortest one wins, so that
// the order of reading does not matter.
type dirSink struct {
	store.Sink
	dirs map[string]string
}

func (d *dirSink) Apply(ctx context.Context, b store.Batch) (store.Result, error) {
	res, err := d.Sink.Apply(ctx, b)
	if err != nil {
		return res, err
	}
	var key, last string
	for i := range b.Events {
		e := &b.Events[i]
		k := sessionKey(e.Provider, e.Account, e.SourceSessionID)
		if e.CWD == "" || (k == key && e.CWD == last) {
			continue
		}
		key, last = k, e.CWD
		old, ok := d.dirs[k]
		if (!ok || cmp.Or(cmp.Compare(len(e.CWD), len(old)), cmp.Compare(e.CWD, old)) < 0) && d.Sink.Persistable(e.CWD) {
			d.dirs[k] = e.CWD
		}
	}
	return res, nil
}

type detailBuilder struct {
	Detail
	dirs                    map[string]string
	models, tools, sessions map[string]int
}

func newDetail(dirs map[string]string) *detailBuilder {
	return &detailBuilder{dirs: dirs, models: map[string]int{}, tools: map[string]int{}, sessions: map[string]int{},
		Detail: Detail{Models: []string{}, Tools: []string{}, Sessions: []DetailSession{}, Requests: [][]any{}, Events: [][]any{}}}
}

func index(seen map[string]int, list *[]string, name string) int {
	i, ok := seen[name]
	if !ok {
		i = len(*list)
		seen[name], *list = i, append(*list, name)
	}
	return i
}

func (b *detailBuilder) session(r *metrics.Row) int {
	key := sessionKey(r.Provider, r.Account, r.SourceSessionID)
	i, ok := b.sessions[key]
	if !ok {
		i = len(b.Sessions)
		b.sessions[key] = i
		b.Sessions = append(b.Sessions, DetailSession{ID: r.SourceSessionID, Provider: r.Provider, Account: r.Account, Dir: b.dirs[key]})
	}
	return i
}

// add takes the rows of one dataset, which are ordered by time.
func (b *detailBuilder) add(ds *metrics.Dataset) {
	for i := range ds.Rows {
		r := &ds.Rows[i]
		at := b.session(r)
		s := &b.Sessions[at]
		if r.SourceVersion != "" {
			s.Version = r.SourceVersion
		}
		if v, _ := r.Metadata["git_branch"].(string); v != "" {
			s.Branch = v
		}
		var ts any
		if t, err := time.Parse(time.RFC3339Nano, r.Timestamp); err == nil {
			ts = t.UnixMilli()
		}
		event := func(kind, tool int) { b.Events = append(b.Events, []any{at, ts, kind, tool}) }
		switch r.Kind {
		case "usage.reported":
			if r.Status == "quota" {
				if used, ok := r.Metadata["primary_used_percent"].(float64); ok {
					window, _ := r.Metadata["primary_window_minutes"].(float64)
					plan, _ := r.Metadata["plan_type"].(string)
					s.Quota = &Quota{used, window, plan}
				}
			}
			// The same samples the reports sum.
			if u := r.Usage; u != nil && u.SampleKind == "delta" {
				model, side := -1, 0
				if r.Model != "" {
					model = index(b.models, &b.Models, r.Model)
				}
				if r.Agent != "" {
					side = 1
				}
				b.Requests = append(b.Requests, []any{at, ts, model, side,
					u.InputTotal, u.InputUncached, u.CacheRead, u.CacheWrite, u.OutputTotal, u.ReasoningOutput})
			}
		case "message.user":
			if r.Agent == "" || r.Provider == "codex" {
				event(evPrompt, -1)
			}
		case "tool.started":
			name, _ := r.Metadata["tool"].(string)
			event(evToolCall, index(b.tools, &b.Tools, cmp.Or(name, "unknown")))
		case "tool.completed":
			code, ran := r.Metadata["exit_code"].(float64)
			if r.Status == "error" || r.Status == "failed" || (ran && code != 0) {
				event(evToolError, -1)
			}
		case "session.compacted":
			event(evCompaction, -1)
		}
	}
}
