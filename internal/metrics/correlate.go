package metrics

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Correlation uses explicit evidence only: the task id recorded on an event, or
// a session named by an instrumented worker event, restricted to the interval
// of that attempt. Time proximity, text, model and agent are never evidence.

// Evidence of a link.
const (
	ByExplicit = "explicit"
	BySession  = "session_interval"
)

// Reasons why an event stays unattributed.
const (
	noSession       = "no_session"
	undated         = "undated"
	unlinkedSession = "unlinked_session"
	outsideInterval = "outside_interval"
	openInterval    = "open_interval"
	ambiguous       = "ambiguous"
)

// Link is the attribution of one event. An empty Task means unattributed, for
// the stated Reason; an empty Attempt means the attempt is not determined.
type Link struct {
	Task, Attempt, Evidence, Reason string
}

// span is a time interval; a zero End means it was never closed.
type span struct{ start, end time.Time }

// assignment is the interval of one attempt inside one harness session.
type assignment struct {
	task, attempt string
	span
}

type phaseSpans struct {
	closed     []span
	incomplete int
}

// work is what the lifecycle events of one task tell about its intervals.
type work struct {
	phases   map[string]*phaseSpans
	sessions map[string][]assignment // by internal session id
}

func (w *work) phase(name string) *phaseSpans {
	p := w.phases[name]
	if p == nil {
		p = &phaseSpans{}
		w.phases[name] = p
	}
	return p
}

func (w *work) assign(task, attempt string, s span, events ...*Row) {
	var seen []string
	for _, e := range events {
		if e != nil && e.SessionID != "" && !slices.Contains(seen, e.SessionID) {
			seen = append(seen, e.SessionID)
			w.sessions[e.SessionID] = append(w.sessions[e.SessionID], assignment{task, attempt, s})
		}
	}
}

func at(r *Row) (time.Time, bool) {
	if r == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, r.Timestamp)
	return t, err == nil
}

// intervals pairs the lifecycle events of one task, given in time order.
// Incomplete pairs are counted and never get a duration.
func intervals(task string, events []*Row) work {
	w := work{phases: map[string]*phaseSpans{}, sessions: map[string][]assignment{}}
	type attempt struct{ dispatched, started *Row }
	attempts := map[string]*attempt{}
	var order []string
	open := map[[3]string][]*Row{} // planning, validation, review
	var blocked *Row
	for _, e := range events {
		t, ok := at(e)
		if !ok {
			continue
		}
		if verb, isWorker := strings.CutPrefix(e.Kind, "worker."); isWorker {
			a := attempts[e.AttemptID]
			if a == nil {
				a = &attempt{}
				attempts[e.AttemptID], order = a, append(order, e.AttemptID)
			}
			switch verb {
			case "dispatched":
				a.dispatched = e
			case "started":
				if from, ok := at(a.dispatched); ok {
					p := w.phase("waiting")
					p.closed = append(p.closed, span{from, t})
					a.dispatched = nil
				}
				if from, ok := at(blocked); ok {
					p := w.phase("waiting")
					p.closed = append(p.closed, span{from, t})
					blocked = nil
				}
				if a.started == nil {
					a.started = e
				}
			case "completed", "blocked", "failed":
				p := w.phase("execution")
				switch {
				case a.started != nil:
					from, _ := at(a.started)
					p.closed = append(p.closed, span{from, t})
					w.assign(task, e.AttemptID, span{from, t}, a.started, e)
				case a.dispatched != nil: // assigned, but the start was not observed
					from, _ := at(a.dispatched)
					p.incomplete++
					w.assign(task, e.AttemptID, span{from, t}, e)
				default:
					p.incomplete++
				}
				a.started, a.dispatched = nil, nil
				if verb == "blocked" {
					blocked = e
				}
			}
			continue
		}
		name, verb, _ := strings.Cut(e.Kind, ".")
		if name != "planning" && name != "validation" && name != "review" {
			continue
		}
		run, _ := e.Metadata["run"].(string)
		k := [3]string{name, e.AttemptID, run}
		switch {
		case verb == "started":
			open[k] = append(open[k], e)
		case len(open[k]) > 0:
			from, _ := at(open[k][0])
			open[k] = open[k][1:]
			p := w.phase(name)
			p.closed = append(p.closed, span{from, t})
		default:
			w.phase(name).incomplete++
		}
	}
	for _, id := range order {
		a := attempts[id]
		switch {
		case a.started != nil:
			from, _ := at(a.started)
			w.phase("execution").incomplete++
			w.assign(task, id, span{start: from}, a.started)
		case a.dispatched != nil:
			from, _ := at(a.dispatched)
			w.phase("waiting").incomplete++
			w.assign(task, id, span{start: from}, a.dispatched)
		}
	}
	if blocked != nil {
		w.phase("waiting").incomplete++
	}
	for k, rest := range open {
		if len(rest) > 0 {
			w.phase(k[0]).incomplete += len(rest)
		}
	}
	return w
}

// attribute links one event given the assignments of every session.
func attribute(r *Row, sessions map[string][]assignment) Link {
	if r.TaskID != "" {
		return Link{Task: r.TaskID, Attempt: r.AttemptID, Evidence: ByExplicit}
	}
	if r.SessionID == "" {
		return Link{Reason: noSession}
	}
	linked := sessions[r.SessionID]
	if len(linked) == 0 {
		return Link{Reason: unlinkedSession}
	}
	t, ok := at(r)
	if !ok {
		return Link{Reason: undated}
	}
	var covering []assignment
	unfinished := false
	for _, a := range linked {
		switch {
		case t.Before(a.start):
		case a.end.IsZero(): // it may or may not cover the event
			unfinished = true
			covering = append(covering, a)
		case !t.After(a.end):
			covering = append(covering, a)
		}
	}
	if len(covering) == 0 {
		return Link{Reason: outsideInterval}
	}
	l := Link{Task: covering[0].task, Attempt: covering[0].attempt, Evidence: BySession}
	for _, a := range covering[1:] {
		if a.task != l.Task {
			return Link{Reason: ambiguous}
		}
		if a.attempt != l.Attempt {
			l.Attempt = ""
		}
	}
	if unfinished {
		if !slices.ContainsFunc(covering, func(a assignment) bool { return !a.end.IsZero() }) {
			return Link{Reason: openInterval}
		}
		if slices.ContainsFunc(covering, func(a assignment) bool { return a.end.IsZero() && a.attempt != l.Attempt }) {
			return Link{Reason: ambiguous}
		}
	}
	return l
}

// union returns the wall clock time covered by at least depth intervals and
// the largest number of simultaneous intervals.
func union(spans []span, depth int) (covered time.Duration, peak int) {
	type edge struct {
		at    time.Time
		delta int
	}
	var edges []edge
	for _, s := range spans {
		if s.end.Before(s.start) {
			continue
		}
		edges = append(edges, edge{s.start, 1}, edge{s.end, -1})
	}
	// Ends sort before starts: touching intervals are not simultaneous.
	slices.SortFunc(edges, func(a, b edge) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.delta, b.delta)) })
	n := 0
	var since time.Time
	for _, e := range edges {
		before := n
		n += e.delta
		peak = max(peak, n)
		if before < depth && n >= depth {
			since = e.at
		}
		if before >= depth && n < depth {
			covered += e.at.Sub(since)
		}
	}
	return covered, peak
}
