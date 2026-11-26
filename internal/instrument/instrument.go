// Package instrument implements the instrument/1 contract (see CONTRACT.md):
// explicit ficha and tmux events turned into store events.
package instrument

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

// Version is the contract version, stored as source_version.
const Version = "instrument/1"

// KindObserved is the only kind produced by looking at tmux.
const KindObserved = "tmux.observed"

// ErrInvalid is returned for records outside the contract.
var ErrInvalid = errors.New("invalid instrumentation record")

// statuses lists the contract kinds and their statuses, default first.
var statuses = map[string][]string{
	"task.created": {""}, "task.classified": {""}, "planning.started": {""}, "planning.completed": {""},
	"worker.dispatched": {""}, "worker.started": {""}, "worker.completed": {""},
	"worker.blocked": {"blocked"}, "worker.failed": {"failed", "timeout"},
	"validation.started": {""}, "validation.completed": {"unknown", "passed", "failed", "timeout"},
	"review.started": {""}, "review.completed": {"unknown", "passed", "failed", "timeout"},
	"human.intervention": {""}, "task.reopened": {""}, "task.accepted": {""}, "task.failed": {""},
	KindObserved: {"pane_alive", "pane_dead", "pane_gone", "wait_timeout"},
}

var (
	labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	paneRe  = regexp.MustCompile(`^%[0-9]{1,9}$`)
)

// Record is one instrumentation emission. Empty means not informed.
type Record struct {
	Kind, Task, Attempt, Agent   string
	CWD, Provider, Account       string
	SourceSession, Model, Effort string
	Pane, TmuxSession            string
	Origin, Status, Key, Time    string
	Complexity, Strategy, Cause  string
	Reason, PaneState            string
	ExitCode, ReportBytes        *int64
}

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// Event validates the record and builds the store event of a project. Errors
// never echo values.
func (r Record) Event(project string, now time.Time) (store.Event, error) {
	var none store.Event
	allowed, ok := statuses[r.Kind]
	if !ok {
		return none, bad("kind is not part of the contract")
	}
	if r.Status == "" {
		r.Status = allowed[0]
	}
	if !slices.Contains(allowed, r.Status) {
		return none, bad("status not allowed for this kind")
	}
	observed := r.Kind == KindObserved
	worker := observed || strings.HasPrefix(r.Kind, "worker.")
	switch {
	case r.Task == "" || r.CWD == "" || r.Provider == "" || r.Account == "":
		return none, bad("task, cwd, provider and account are required")
	case worker && (r.Attempt == "" || r.Agent == ""):
		return none, bad("attempt and agent are required for this kind")
	case observed && (r.Pane == "" || r.TmuxSession == ""):
		return none, bad("pane and tmux session are required for this kind")
	case r.Kind == "human.intervention" && r.Key == "":
		return none, bad("key is required for this kind")
	case r.Origin != "manual" && r.Origin != "script" && r.Origin != "tmux":
		return none, bad("origin must be manual, script or tmux")
	case r.Pane != "" && !paneRe.MatchString(r.Pane):
		return none, bad("pane must be a %%N id")
	case r.Complexity != "" && !slices.Contains([]string{"simple", "medium", "complex", "unknown"}, r.Complexity):
		return none, bad("unknown complexity")
	case r.Cause != "" && !slices.Contains([]string{"scope", "error", "unknown"}, r.Cause):
		return none, bad("unknown cause")
	case r.PaneState != "" && !slices.Contains([]string{"alive", "dead", "gone"}, r.PaneState):
		return none, bad("unknown pane state")
	}
	for _, v := range []string{r.Task, r.Attempt, r.Agent, r.SourceSession, r.Model, r.Effort, r.TmuxSession,
		r.Key, r.Strategy, r.Reason} {
		if v != "" && !labelRe.MatchString(v) {
			return none, bad("identifiers and labels must be short, without spaces or slashes")
		}
	}

	quality := "observed"
	ts := now.UTC().Format(time.RFC3339Nano)
	if r.Origin == "manual" {
		quality = "unknown"
	}
	if r.Time != "" {
		if _, err := time.Parse(time.RFC3339Nano, r.Time); err != nil {
			return none, bad("time is not RFC 3339")
		}
		ts = r.Time
		if r.Origin == "manual" {
			quality = "estimated"
		}
	}

	source, id := "instrument", []string{project, r.Task, r.Attempt, r.Kind}
	if observed {
		source, id = "tmux", append(id, r.Pane, r.Status)
	}
	if r.Key != "" {
		id = append(id, r.Key)
	}
	correlation := r.Task
	if r.Attempt != "" {
		correlation += "/" + r.Attempt
	}
	meta := map[string]any{"origin": r.Origin}
	for k, v := range map[string]string{"pane": r.Pane, "tmux_session": r.TmuxSession, "complexity": r.Complexity,
		"strategy": r.Strategy, "cause": r.Cause, "reason": r.Reason, "pane_state": r.PaneState} {
		if v != "" {
			meta[k] = v
		}
	}
	for k, v := range map[string]*int64{"exit_code": r.ExitCode, "report_bytes": r.ReportBytes} {
		if v != nil {
			meta[k] = *v
		}
	}
	return store.Event{
		Source: source, SourceVersion: Version, Provider: r.Provider, Account: r.Account, CWD: r.CWD,
		Project: project, SourceSessionID: r.SourceSession, NativeID: strings.Join(id, "/"), TaskID: r.Task,
		AttemptID: r.Attempt, CorrelationID: correlation, Agent: r.Agent, Model: r.Model, ReasoningEffort: r.Effort,
		Kind: r.Kind, Timestamp: &ts, Status: r.Status, Quality: quality, PayloadMetadata: meta,
	}, nil
}

// Emit authorizes and persists a record. duplicate means the event already
// existed and was left unchanged.
func Emit(ctx context.Context, st *store.Store, authz store.Authorizer, r Record) (id string, duplicate bool, err error) {
	p, err := authz.Authorize(r.CWD, r.Provider, r.Account)
	if err != nil {
		return "", false, err
	}
	e, err := r.Event(p.Slug, time.Now())
	if err != nil {
		return "", false, err
	}
	res, err := st.Apply(ctx, store.Batch{Events: []store.Event{e}})
	if err != nil {
		return "", false, err
	}
	return store.EventID(e.Source, e.Account, e.NativeID), res.Duplicates == 1, nil
}

// Entry is one line of a task timeline.
type Entry struct {
	Time, Kind, Status, Attempt, Agent, EventID string
}

// Timeline returns the instrumented events of a task, oldest first. Only the
// project's allowed sources are read.
func Timeline(ctx context.Context, st *store.Store, p config.Project, task string) ([]Entry, error) {
	rows, err := st.DB().QueryContext(ctx, `SELECT COALESCE(e.ts,''), e.kind, COALESCE(e.status,''),
		COALESCE(e.attempt_id,''), COALESCE(e.agent,''), e.event_id, e.provider, e.account
		FROM events e JOIN projects p ON p.id=e.project_id
		WHERE p.slug=? AND e.task_id=? AND e.source_version=? ORDER BY e.ts IS NULL, e.ts, e.rowid`, p.Slug, task, Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var s config.Source
		if err := rows.Scan(&e.Time, &e.Kind, &e.Status, &e.Attempt, &e.Agent, &e.EventID, &s.Provider, &s.Account); err != nil {
			return nil, err
		}
		if slices.Contains(p.Sources, s) {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}
