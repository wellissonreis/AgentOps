package instrument

import (
	"errors"
	"testing"
	"time"

	"agentops/internal/store"
)

func valid() Record {
	return Record{Kind: "worker.dispatched", Task: "AO-99", Attempt: "1", Agent: "w1", CWD: "/x",
		Provider: "claude", Account: "claude2", Origin: "script", Pane: "%3", TmuxSession: "s"}
}

func TestContractEnvelope(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e, err := valid().Event("demo", now)
	if err != nil {
		t.Fatal(err)
	}
	if e.Source != "instrument" || e.SourceVersion != Version || e.NativeID != "demo/AO-99/1/worker.dispatched" ||
		e.CorrelationID != "AO-99/1" || e.TaskID != "AO-99" || e.AttemptID != "1" || e.Agent != "w1" ||
		e.Quality != "observed" || *e.Timestamp != "2026-01-02T03:04:05Z" ||
		e.PayloadMetadata["pane"] != "%3" || e.PayloadMetadata["tmux_session"] != "s" || e.PayloadMetadata["origin"] != "script" {
		t.Fatalf("%+v", e)
	}
}

func TestContractInvalid(t *testing.T) {
	for name, mutate := range map[string]func(*Record){
		"kind outside contract": func(r *Record) { r.Kind = "usage.reported" },
		"unknown kind":          func(r *Record) { r.Kind = "nope" },
		"no task":               func(r *Record) { r.Task = "" },
		"task with slash":       func(r *Record) { r.Task = "a/b" },
		"worker without agent":  func(r *Record) { r.Agent = "" },
		"worker no attempt":     func(r *Record) { r.Attempt = "" },
		"no cwd":                func(r *Record) { r.CWD = "" },
		"bad origin":            func(r *Record) { r.Origin = "llm" },
		"bad pane":              func(r *Record) { r.Pane = "0.1" },
		"bad status":            func(r *Record) { r.Status = "passed" },
		"bad complexity":        func(r *Record) { r.Complexity = "huge" },
		"free text":             func(r *Record) { r.Reason = "some long sentence" },
		"intervention no key":   func(r *Record) { r.Kind = "human.intervention" },
		"bad time":              func(r *Record) { r.Time = "yesterday" },
		"tmux without pane":     func(r *Record) { r.Kind, r.Status, r.Pane = "tmux.observed", "pane_gone", "" },
	} {
		r := valid()
		mutate(&r)
		if _, err := r.Event("demo", time.Now()); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestContractKindsAndStatus(t *testing.T) {
	for kind := range statuses {
		if !store.KnownKind(kind) {
			t.Errorf("%s is not in the store contract", kind)
		}
	}
	r := valid()
	r.Kind = "worker.blocked"
	b, _ := r.Event("demo", time.Now())
	r.Kind, r.Status = "worker.failed", "timeout"
	f, _ := r.Event("demo", time.Now())
	r.Kind, r.Status = "tmux.observed", "wait_timeout"
	w, err := r.Event("demo", time.Now())
	if err != nil || b.Status != "blocked" || f.Status != "timeout" || w.Source != "tmux" ||
		w.NativeID != "demo/AO-99/1/tmux.observed/%3/wait_timeout" {
		t.Fatal(b.Status, f.Status, w.Source, w.NativeID, err)
	}
}

func TestContractQuality(t *testing.T) {
	r := valid()
	r.Origin = "manual"
	e, _ := r.Event("demo", time.Now())
	r.Time = "2026-01-01T00:00:00Z"
	f, _ := r.Event("demo", time.Now())
	if e.Quality != "unknown" || f.Quality != "estimated" || *f.Timestamp != r.Time {
		t.Fatal(e.Quality, f.Quality)
	}
}
