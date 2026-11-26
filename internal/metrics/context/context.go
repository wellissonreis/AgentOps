// Package ctxdiag diagnoses observable context: AI-Memory calls, repeated file
// reads, exact duplicates, compactions and source coverage. Sizes are bytes,
// never tokens, and a repetition is not proof of waste.
package ctxdiag

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentops/internal/collect/memory"
	"agentops/internal/metrics"
)

const memoryPrefix = "mcp__ai-memory__"

// changing are the AI-Memory tools that modify stored data.
var changing = strings.Fields(`write_page write_pages_batch patch_page delete_page restore_page consolidate
	auto_improve forget_sweep feedback handoff_begin handoff_accept handoff_cancel message_send message_pop
	message_cancel install_self_routing`)

// Event is a stored event with what is needed about its content.
type Event struct {
	metrics.Row
	SHA256   string // of the sanitized content; empty if there is none
	Complete bool   // SHA256 covers the whole content, without cut or redaction
	Text     string // tool inputs and AI-Memory results only; never exported
}

// Load reads the events selected by the filter, ordered as metrics.Load does.
func Load(ctx context.Context, q metrics.Querier, f metrics.Filter) ([]Event, error) {
	ds, err := metrics.Load(ctx, q, f)
	if err != nil {
		return nil, err
	}
	out := make([]Event, len(ds.Rows))
	for i, r := range ds.Rows {
		e := &out[i]
		e.Row = r
		if r.ContentRef == "" {
			continue
		}
		var omitted int
		var flags, text string
		wanted := r.Kind == "tool.started" || strings.HasPrefix(e.tool(), memoryPrefix)
		err := q.QueryRowContext(ctx, `SELECT sha256, COALESCE(truncated,0), COALESCE(redaction_flags,''),
			CASE WHEN ? THEN text ELSE '' END FROM contents WHERE id=?`, wanted, r.ContentRef).
			Scan(&e.SHA256, &omitted, &flags, &text)
		if err != nil {
			return nil, err
		}
		e.Complete, e.Text = omitted == 0 && flags == "", text
	}
	return out, nil
}

func (e *Event) tool() string { s, _ := e.Metadata["tool"].(string); return s }

// version is the hash identifying the content, or empty if not comparable.
func (e *Event) version() string {
	if e == nil || !e.Complete {
		return ""
	}
	return e.SHA256
}

// MemoryCall is one AI-Memory tool call. Nil and empty mean not observed.
type MemoryCall struct {
	SessionID     string   `json:"session_id"`
	CallID        string   `json:"call_id"`
	Tool          string   `json:"tool"`
	Change        bool     `json:"change"` // the tool modifies memory when it succeeds
	Status        string   `json:"status,omitempty"`
	EventIDs      []string `json:"event_ids"`
	LatencyMS     *int64   `json:"latency_ms"` // derived from the two timestamps
	ResponseBytes *int64   `json:"response_bytes"`
	ResultIDs     []string `json:"result_ids,omitempty"`
	InMemoryDB    bool     `json:"in_memory_db"` // also recorded by AI-Memory: same call, not another one
	input, output string
}

// Repeat is an identical AI-Memory call made again in a session.
type Repeat struct {
	SessionID string   `json:"session_id"`
	Tool      string   `json:"tool"`
	CallIDs   []string `json:"call_ids"`
	Response  string   `json:"response"` // same, different or unknown
}

// Reread classes.
const (
	SameContent      = "same_content"
	DifferentContent = "different_content"
	Potential        = "potential" // no comparable version
)

// Reread is a read of a file and range already read in the session.
type Reread struct {
	SessionID       string   `json:"session_id"`
	Path            string   `json:"path"`
	Range           string   `json:"range,omitempty"`
	EventIDs        []string `json:"event_ids"` // previous and repeated read
	Class           string   `json:"class"`
	AfterCompaction bool     `json:"after_compaction"`
}

// Duplicate is content observed more than once with the same hash.
type Duplicate struct {
	SHA256   string   `json:"sha256"`
	Count    int      `json:"count"`
	Bytes    *int64   `json:"bytes_each"`
	EventIDs []string `json:"event_ids"`
}

// Compaction carries the values the source reported, if any.
type Compaction struct {
	SessionID  string `json:"session_id"`
	EventID    string `json:"event_id"`
	Timestamp  string `json:"ts,omitempty"`
	PreTokens  *int64 `json:"pre_tokens"`
	PostTokens *int64 `json:"post_tokens"`
}

// Source states what a context source covers.
type Source struct {
	Name   string `json:"name"`
	Status string `json:"status"` // observed, not_observed or unavailable
	Count  int    `json:"count"`
	Note   string `json:"note"`
}

// Diagnosis is the context report. ResponseTokens and InternalContext are
// always unavailable: no source reports them.
type Diagnosis struct {
	MemoryCalls     []MemoryCall       `json:"memory_calls"`
	MemoryRepeats   []Repeat           `json:"memory_repeats"`
	Injections      []memory.Injection `json:"injections"`
	Rereads         []Reread           `json:"rereads"`
	Duplicates      []Duplicate        `json:"exact_duplicates"`
	Compactions     []Compaction       `json:"compactions"`
	Sources         []Source           `json:"sources"`
	Reads           int                `json:"reads"`
	ReadsNoPath     int                `json:"reads_without_path"`
	DBOnlyCalls     int                `json:"memory_db_only_calls"` // in selected sessions, absent from the events
	ResponseTokens  *int64             `json:"response_tokens"`
	InternalContext string             `json:"internal_context"`
	MemoryDB        string             `json:"memory_db"`
}

// Analyze diagnoses events in time order. mem and injections are optional:
// without them the corresponding sources are reported as unavailable.
func Analyze(events []Event, mem *memory.Report, injections []memory.Injection) Diagnosis {
	d := Diagnosis{InternalContext: "unavailable", MemoryDB: "unavailable"}
	sessions := map[string]bool{}
	results := map[string]*Event{} // by session and call id
	for i := range events {
		e := &events[i]
		sessions[e.SourceSessionID] = true
		if e.Kind == "tool.completed" && e.CorrelationID != "" {
			results[e.SessionID+"\x00"+e.CorrelationID] = e
		}
	}

	type read struct {
		id, version string
		compactions int
	}
	last := map[[3]string]read{}
	compactions := map[string]int{}
	dups := map[string]*Duplicate{}
	var order []string
	briefings := 0
	for i := range events {
		e := &events[i]
		switch e.Kind {
		case "session.compacted":
			compactions[e.SessionID]++
			d.Compactions = append(d.Compactions, Compaction{e.SourceSessionID, e.EventID, e.Timestamp,
				number(e.Metadata["pre_tokens"]), number(e.Metadata["post_tokens"])})
		case "message.briefing":
			briefings++
		}
		if (e.Kind == "tool.completed" || e.Kind == "message.briefing") && e.version() != "" {
			v := dups[e.version()]
			if v == nil {
				v = &Duplicate{SHA256: e.version(), Bytes: e.ObservedBytes}
				dups[v.SHA256], order = v, append(order, v.SHA256)
			}
			v.Count++
			v.EventIDs = append(v.EventIDs, e.EventID)
		}

		var result *Event
		if e.Kind == "tool.started" {
			result = results[e.SessionID+"\x00"+e.CorrelationID]
			if strings.HasPrefix(e.tool(), memoryPrefix) {
				d.MemoryCalls = append(d.MemoryCalls, call(e, result))
			}
		}

		// Reads: claude Read calls, or the reads Codex parsed from commands.
		var path, rng, version string
		switch {
		case e.Kind == "tool.started" && e.tool() == "Read":
			var in struct {
				Path   string      `json:"file_path"`
				Offset json.Number `json:"offset"`
				Limit  json.Number `json:"limit"`
				Pages  string      `json:"pages"`
			}
			_ = json.Unmarshal([]byte(e.Text), &in)
			path, rng = in.Path, strings.Trim(in.Offset.String()+":"+in.Limit.String()+":"+in.Pages, ":")
			if result != nil && result.Status == "error" {
				continue
			}
			version = result.version()
		case e.Kind == "tool.completed" && e.Metadata["read_path"] != nil:
			path, _ = e.Metadata["read_path"].(string)
		default:
			continue
		}
		d.Reads++
		if path == "" {
			d.ReadsNoPath++
			continue
		}
		path = filepath.Clean(path)
		key := [3]string{e.SessionID, path, rng}
		if prev, ok := last[key]; ok {
			class := Potential
			if prev.version != "" && version != "" {
				class = DifferentContent
				if prev.version == version {
					class = SameContent
				}
			}
			d.Rereads = append(d.Rereads, Reread{e.SourceSessionID, path, rng, []string{prev.id, e.EventID},
				class, compactions[e.SessionID] > prev.compactions})
		}
		last[key] = read{e.EventID, version, compactions[e.SessionID]}
	}
	for _, h := range order {
		if v := dups[h]; v.Count > 1 {
			d.Duplicates = append(d.Duplicates, *v)
		}
	}

	d.correlate(mem, sessions)
	d.repeats()
	for _, in := range injections {
		if sessions[in.SourceSessionID] {
			d.Injections = append(d.Injections, in)
		}
	}

	source := func(name string, count int, available bool, note string) {
		status := "observed"
		if !available {
			status = "unavailable"
		} else if count == 0 {
			status = "not_observed"
		}
		d.Sources = append(d.Sources, Source{name, status, count, note})
	}
	source("memory_tool_calls", len(d.MemoryCalls), true, "claude MCP calls in events; Codex calls are not identified")
	source("memory_injections", len(d.Injections), injections != nil, "claude hook_additional_context only: bytes and hash")
	source("memory_db", len(d.MemoryCalls)-notInDB(d.MemoryCalls), d.MemoryDB == memory.OK, "corroboration of calls; read-only")
	source("file_reads", d.Reads, true, "Read tool and Codex parsed reads; other shell reads are not attributed")
	source("compactions", len(d.Compactions), true, "as recorded by the source; Codex format not verified")
	source("briefings", briefings, true, "instructions and injected files stored as events; not the exact context sent")
	source("internal_context", 0, false, "system prompt and effective context are not exposed; not estimated")
	return d
}

func notInDB(calls []MemoryCall) (n int) {
	for _, c := range calls {
		if !c.InMemoryDB {
			n++
		}
	}
	return n
}

func call(start, end *Event) MemoryCall {
	c := MemoryCall{SessionID: start.SourceSessionID, CallID: start.CorrelationID,
		Tool: strings.TrimPrefix(start.tool(), memoryPrefix), EventIDs: []string{start.EventID}, input: start.version()}
	c.Change = slices.Contains(changing, strings.TrimPrefix(c.Tool, "memory_"))
	if end == nil {
		return c
	}
	c.Status, c.ResponseBytes, c.output = end.Status, end.ObservedBytes, end.version()
	c.EventIDs = append(c.EventIDs, end.EventID)
	a, errA := time.Parse(time.RFC3339Nano, start.Timestamp)
	b, errB := time.Parse(time.RFC3339Nano, end.Timestamp)
	if errA == nil && errB == nil && !b.Before(a) {
		ms := b.Sub(a).Milliseconds()
		c.LatencyMS = &ms
	}
	var v any
	if json.Unmarshal([]byte(end.Text), &v) == nil {
		resultIDs(v, &c.ResultIDs)
		slices.Sort(c.ResultIDs)
		c.ResultIDs = slices.Compact(c.ResultIDs)
	}
	return c
}

// resultIDs collects the identifiers of returned pages and observations.
func resultIDs(v any, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if s, ok := child.(string); ok && (k == "id" || k == "page_id") && s != "" && len(s) <= 64 {
				*out = append(*out, s)
			} else {
				resultIDs(child, out)
			}
		}
	case []any:
		for _, child := range x {
			resultIDs(child, out)
		}
	}
}

func (d *Diagnosis) correlate(mem *memory.Report, sessions map[string]bool) {
	if mem == nil || mem.Status != memory.OK {
		return
	}
	d.MemoryDB = memory.OK
	db := map[string]bool{}
	for _, s := range mem.Sessions {
		if sessions[s.SourceSessionID] {
			for _, id := range s.MemoryToolIDs {
				db[id] = true
			}
		}
	}
	for i := range d.MemoryCalls {
		c := &d.MemoryCalls[i]
		c.InMemoryDB = db[c.CallID]
		delete(db, c.CallID)
	}
	d.DBOnlyCalls = len(db)
}

func (d *Diagnosis) repeats() {
	index := map[string]int{}
	first := map[string]MemoryCall{}
	for i, c := range d.MemoryCalls {
		if c.input == "" {
			continue
		}
		key := strconv.Quote(c.SessionID) + c.Tool + c.input
		prev, ok := first[key]
		if !ok {
			first[key] = d.MemoryCalls[i]
			continue
		}
		response := "unknown"
		if prev.output != "" && c.output != "" {
			response = "different"
			if prev.output == c.output {
				response = "same"
			}
		}
		j, ok := index[key]
		if !ok {
			j, index[key] = len(d.MemoryRepeats), len(d.MemoryRepeats)
			d.MemoryRepeats = append(d.MemoryRepeats, Repeat{c.SessionID, c.Tool, []string{prev.CallID}, response})
		}
		r := &d.MemoryRepeats[j]
		r.CallIDs = append(r.CallIDs, c.CallID)
		if r.Response != response { // mixed pairs cannot be summarized as equal
			if response == "different" || r.Response == "different" {
				r.Response = "different"
			} else {
				r.Response = "unknown"
			}
		}
	}
}

func number(v any) *int64 {
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	n := int64(f)
	return &n
}
