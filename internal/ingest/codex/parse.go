package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/privacy"
	"agentops/internal/store"
)

type record struct {
	Timestamp string          `json:"timestamp"`
	Ordinal   *int64          `json:"ordinal"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type tokens struct {
	Input      *int64 `json:"input_tokens"`
	Cached     *int64 `json:"cached_input_tokens"`
	CacheWrite *int64 `json:"cache_write_input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Reasoning  *int64 `json:"reasoning_output_tokens"`
	Total      *int64 `json:"total_tokens"`
}

func (t *tokens) fields() []**int64 {
	return []**int64{&t.Input, &t.Cached, &t.CacheWrite, &t.Output, &t.Reasoning, &t.Total}
}

type meta struct {
	ID             string `json:"id"`
	CWD            string `json:"cwd"`
	CLIVersion     string `json:"cli_version"`
	Originator     string `json:"originator"`
	ThreadSource   string `json:"thread_source"`
	ParentThreadID string `json:"parent_thread_id"`
	ForkedFromID   string `json:"forked_from_id"`
	AgentNickname  string `json:"agent_nickname"`
	AgentRole      string `json:"agent_role"`
	Git            struct {
		Branch string `json:"branch"`
		Commit string `json:"commit_hash"`
	} `json:"git"`
}

type item struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Phase   string `json:"phase"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Command   []string `json:"command"`
	CWD       string   `json:"cwd"`
	ParsedCmd []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	} `json:"parsed_cmd"`
	Output   *string `json:"aggregated_output"`
	ExitCode *int64  `json:"exit_code"`
	Status   string  `json:"status"`
	Duration *struct {
		Secs  int64 `json:"secs"`
		Nanos int64 `json:"nanos"`
	} `json:"duration"`
	Changes map[string]json.RawMessage `json:"changes"`
}

type rateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes *int64   `json:"window_minutes"`
	ResetsAt      *int64   `json:"resets_at"`
}

// payload is the union of the fields read from the other records.
type payload struct {
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	CWD        string          `json:"cwd"`
	Model      string          `json:"model"`
	Effort     string          `json:"effort"`
	TurnID     string          `json:"turn_id"`
	ThreadID   string          `json:"thread_id"`
	ResponseID string          `json:"response_id"`
	CallID     string          `json:"call_id"`
	Name       string          `json:"name"`
	Input      string          `json:"input"`
	Arguments  string          `json:"arguments"`
	Output     json.RawMessage `json:"output"`
	Item       *item           `json:"item"`
	Usage      *tokens         `json:"usage"`
	Thread     *tokens         `json:"thread_token_usage"`
	Info       *struct {
		Total *tokens `json:"total_token_usage"`
		Last  *tokens `json:"last_token_usage"`
	} `json:"info"`
	RateLimits *struct {
		Primary   *rateWindow `json:"primary"`
		Secondary *rateWindow `json:"secondary"`
		PlanType  string      `json:"plan_type"`
	} `json:"rate_limits"`
	Internal struct {
		TurnID string `json:"turn_id"`
	} `json:"internal_chat_message_metadata_passthrough"`
}

type call struct {
	name  string
	shell bool // its output may repeat command output
	path  string
}

// parser holds the state of one file, saved with its cursor (see state).
type parser struct {
	o                        Options
	sum                      *Summary
	m                        meta
	cwd, turn, model, effort string
	denied                   bool // current turn runs in an unauthorized cwd
	sawTurn                  bool
	emit                     bool
	hasRecords, hasCompacted bool
	calls                    map[string]*call
	pending                  map[string]bool // calls without output yet
	cumulative               *tokens         // last token_count total
	thread                   *tokens         // last token_usage_record thread total
	quota                    string
	events                   []store.Event
}

// state is what the lines before the cursor contribute to the following ones.
type state struct {
	Meta         meta                 `json:"meta"`
	CWD          string               `json:"cwd"`
	Turn         string               `json:"turn,omitempty"`
	Model        string               `json:"model,omitempty"`
	Effort       string               `json:"effort,omitempty"`
	SawTurn      bool                 `json:"saw_turn,omitempty"`
	HasRecords   bool                 `json:"has_records,omitempty"`
	HasCompacted bool                 `json:"has_compacted,omitempty"`
	Calls        map[string]savedCall `json:"calls,omitempty"` // without output yet
	Cumulative   *tokens              `json:"cumulative,omitempty"`
	Thread       *tokens              `json:"thread,omitempty"`
	Quota        string               `json:"quota,omitempty"`
}

type savedCall struct {
	Name  string `json:"name,omitempty"`
	Path  string `json:"path,omitempty"`
	Shell bool   `json:"shell,omitempty"`
}

// save returns the state to keep with the cursor, or "" when it holds something
// that looks like a secret: the file is then read again from the start.
func (p *parser) save(st *store.Store) string {
	m := p.m
	values := []string{m.ID, m.CWD, m.CLIVersion, m.Originator, m.ThreadSource, m.ParentThreadID, m.ForkedFromID,
		m.AgentNickname, m.AgentRole, m.Git.Branch, m.Git.Commit, p.cwd, p.turn, p.model, p.effort, p.quota}
	s := state{Meta: m, CWD: p.cwd, Turn: p.turn, Model: p.model, Effort: p.effort, SawTurn: p.sawTurn,
		HasRecords: p.hasRecords, HasCompacted: p.hasCompacted, Calls: map[string]savedCall{},
		Cumulative: p.cumulative, Thread: p.thread, Quota: p.quota}
	for id := range p.pending {
		c := p.calls[id]
		values = append(values, id, c.name, c.path)
		s.Calls[id] = savedCall{c.name, c.path, c.shell}
	}
	if !st.Persistable(values...) {
		return ""
	}
	b, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	return string(b)
}

func (p *parser) restore(saved string) bool {
	var s state
	if saved == "" || json.Unmarshal([]byte(saved), &s) != nil || s.Meta.ID == "" {
		return false
	}
	p.m, p.cwd, p.turn, p.model, p.effort = s.Meta, s.CWD, s.Turn, s.Model, s.Effort
	p.sawTurn, p.hasRecords, p.hasCompacted = s.SawTurn, s.HasRecords, s.HasCompacted
	p.cumulative, p.thread, p.quota = s.Cumulative, s.Thread, s.Quota
	// The allowlist may have changed since the turn was read.
	p.denied = p.sawTurn && !p.authorized(p.cwd)
	p.calls, p.pending = map[string]*call{}, map[string]bool{}
	for id, c := range s.Calls {
		p.calls[id], p.pending[id] = &call{name: c.Name, path: c.Path, shell: c.Shell}, true
	}
	return true
}

func (p *parser) authorized(cwd string) bool {
	_, err := p.o.Authorizer.Authorize(cwd, provider, p.o.Account)
	return err == nil
}

// open reads the session metadata and reports whether the file may be imported.
func (p *parser) open(line []byte) bool {
	var r record
	if json.Unmarshal(line, &r) != nil || r.Type != "session_meta" ||
		json.Unmarshal(r.Payload, &p.m) != nil || p.m.ID == "" || !p.authorized(p.m.CWD) {
		return false
	}
	p.cwd = p.m.CWD
	p.calls, p.pending = map[string]*call{}, map[string]bool{}
	return true
}

// add queues an event of the current line, filling the common fields.
func (p *parser) add(r record, offset int64, e store.Event) {
	if !p.emit {
		return
	}
	if p.denied {
		p.sum.OutOfScope++
		return
	}
	e.Source, e.SourceVersion = source, p.m.CLIVersion
	e.Provider, e.Account, e.CWD = provider, p.o.Account, p.cwd
	e.SourceSessionID = p.m.ID
	e.NativeOffset = &offset
	e.ParentID = p.m.ParentThreadID
	e.Agent = p.m.AgentNickname
	if e.Agent == "" {
		e.Agent = p.m.AgentRole
	}
	e.Model, e.ReasoningEffort = p.model, p.effort
	if e.Quality == "" {
		e.Quality = "observed"
	}
	if r.Timestamp != "" {
		ts := r.Timestamp
		e.Timestamp = &ts
	}
	if e.NativeID == "" {
		e.NativeID = p.position(r, offset)
	}
	p.events = append(p.events, e)
}

// position identifies a record that has no native id.
func (p *parser) position(r record, offset int64) string {
	if r.Ordinal != nil {
		return fmt.Sprintf("%s:ord:%d", p.m.ID, *r.Ordinal)
	}
	return fmt.Sprintf("%s:off:%d", p.m.ID, offset)
}

func (p *parser) corrupt() {
	if p.emit {
		p.sum.Corrupt++
	}
}

func (p *parser) line(line []byte, offset int64) {
	trimmed := bytes.TrimSpace(line)
	if line != nil && len(trimmed) == 0 {
		return
	}
	var r record
	if line == nil || json.Unmarshal(trimmed, &r) != nil {
		p.corrupt() // oversized, NUL bytes or broken JSON
		return
	}
	// RFC 3339 is enforced by the store; a bad value must not stop the file.
	if r.Timestamp != "" && !validTime(r.Timestamp) {
		r.Timestamp = ""
	}
	if r.Type == "session_meta" {
		if offset == 0 {
			md := map[string]any{"thread_source": clip(p.m.ThreadSource), "originator": clip(p.m.Originator),
				"git_branch": clip(p.m.Git.Branch), "git_commit": clip(p.m.Git.Commit)}
			if p.m.ForkedFromID != "" {
				md["forked_from"] = clip(p.m.ForkedFromID)
			}
			p.add(r, offset, store.Event{Kind: "session.started", NativeID: p.m.ID + ":start", PayloadMetadata: md})
		}
		return // replayed history may carry the metadata of another session
	}
	var v payload
	if json.Unmarshal(r.Payload, &v) != nil {
		p.corrupt()
		return
	}
	switch r.Type {
	case "turn_context":
		if v.CWD != "" {
			p.cwd = v.CWD
		}
		p.sawTurn, p.denied = true, !p.authorized(p.cwd)
		p.model, p.effort, p.turn = v.Model, v.Effort, v.TurnID
	case "token_usage_record":
		p.usageRecord(r, offset, v)
	case "compacted":
		p.compacted(r, offset)
	case "response_item":
		p.response(r, offset, v)
	case "event_msg":
		p.eventMsg(r, offset, v)
	case "world_state":
	default:
		if p.emit {
			p.sum.Unknown++
		}
	}
}

func (p *parser) compacted(r record, offset int64) {
	// The summary and replacement history are not captured.
	p.add(r, offset, store.Event{Kind: "session.compacted", CorrelationID: p.turn})
}

func (p *parser) response(r record, offset int64, v payload) {
	switch v.Type {
	case "custom_tool_call", "function_call":
		input := v.Input
		if v.Type == "function_call" {
			input = v.Arguments
		}
		c := &call{name: v.Name, path: sensitiveToken(input)}
		// wait returns the pending output of an earlier exec.
		c.shell = v.Name == "wait" || v.Name == "shell" || strings.Contains(input, "exec_command") ||
			strings.Contains(input, "write_stdin")
		p.calls[v.CallID], p.pending[v.CallID] = c, true
		p.add(r, offset, store.Event{Kind: "tool.started", NativeID: callID(v.CallID, "call"), CorrelationID: v.CallID,
			PayloadMetadata: map[string]any{"level": "call", "tool": clip(v.Name), "bytes": len(input)},
			Content:         &store.Content{Text: input, Path: c.path}})
	case "custom_tool_call_output", "function_call_output":
		text := outputText(v.Output)
		md := map[string]any{"level": "call", "bytes": len(text)}
		e := store.Event{Kind: "tool.completed", NativeID: callID(v.CallID, "output"), CorrelationID: v.CallID, PayloadMetadata: md}
		c := p.calls[v.CallID]
		delete(p.pending, v.CallID)
		delete(p.calls, v.CallID)
		switch {
		case c == nil:
			md["content_omitted"] = "unknown_call" // origin cannot be checked
		case c.shell:
			md["tool"], md["content_omitted"] = clip(c.name), "command_output"
		default:
			md["tool"] = clip(c.name)
			e.Content = &store.Content{Text: text, Path: c.path}
		}
		p.add(r, offset, e)
	case "message", "reasoning", "additional_tools", "configuration_update":
		// messages come from item_completed; the rest is not captured
	default:
		if p.emit {
			p.sum.Unknown++
		}
	}
}

func callID(id, suffix string) string {
	if id == "" {
		return "" // falls back to the position
	}
	return id + ":" + suffix
}

// outputText extracts the text parts; images are never captured.
func outputText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if p.Text != "" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

func (p *parser) eventMsg(r record, offset int64, v payload) {
	switch v.Type {
	case "item_completed":
		if v.Item != nil {
			p.item(r, offset, v)
		}
	case "token_count":
		p.tokenCount(r, offset, v)
	case "context_compacted":
		if !p.hasCompacted {
			p.compacted(r, offset)
		}
	case "task_started":
		p.turn = v.TurnID
	case "task_complete", "turn_aborted", "thread_settings_applied":
		// a Codex turn is not an AgentOps task: no task events from it
	default:
		if p.emit {
			p.sum.Unknown++
		}
	}
}

func (p *parser) item(r record, offset int64, v payload) {
	it := v.Item
	thread := v.ThreadID
	if thread == "" {
		thread = p.m.ID
	}
	var id string
	if it.ID != "" {
		id = thread + ":item:" + it.ID
	}
	e := store.Event{NativeID: id, CorrelationID: v.TurnID}
	switch it.Type {
	case "UserMessage", "AgentMessage":
		var parts []string
		for _, c := range it.Content {
			parts = append(parts, c.Text)
		}
		e.Kind = "message.user"
		if it.Type == "AgentMessage" {
			e.Kind, e.Status = "message.agent", clip(it.Phase)
		}
		if text := strings.Join(parts, "\n"); text != "" {
			e.Content = &store.Content{Text: text}
		}
	case "CommandExecution":
		p.command(&e, it)
	case "FileChange":
		p.markShell()
		e.Kind, e.Status = "tool.completed", clip(it.Status)
		e.PayloadMetadata = map[string]any{"level": "item", "tool": "file_change", "files": len(it.Changes)}
	case "Extension", "ImageView", "Reasoning":
		return // the enclosing call is already recorded
	case "ContextCompaction":
		if !p.hasCompacted {
			p.compacted(r, offset)
		}
		return
	default:
		if p.emit {
			p.sum.Unknown++
		}
		return
	}
	p.add(r, offset, e)
}

// markShell withholds the output of the calls running when an item completes.
func (p *parser) markShell() {
	for id := range p.pending {
		p.calls[id].shell = true
	}
}

func (p *parser) command(e *store.Event, it *item) {
	p.markShell()
	dir := it.CWD
	if u, err := url.Parse(dir); err == nil && u.Scheme == "file" {
		dir = u.Path
	}
	if dir == "" {
		dir = p.cwd
	}
	// Not filepath.Join: the store must see and reject "..".
	abs := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return dir + string(filepath.Separator) + path
	}
	command := strings.Join(it.Command, " ")
	md := map[string]any{"level": "item", "tool": "command"}
	reads := 0
	var paths []string
	for _, c := range it.ParsedCmd {
		if c.Path == "" {
			continue
		}
		paths = append(paths, abs(c.Path))
		if c.Type == "read" {
			if reads++; reads == 1 && !privacy.SensitivePath(c.Path) && len(c.Path) <= 256 {
				md["read_path"] = c.Path
			}
		}
	}
	md["reads"] = reads
	if it.ExitCode != nil {
		md["exit_code"] = *it.ExitCode
	}
	if d := it.Duration; d != nil {
		md["duration_ms"] = d.Secs*1000 + d.Nanos/1e6
	}
	e.Kind, e.Status, e.PayloadMetadata = "tool.completed", clip(it.Status), md

	// One path gates the content: the most restrictive one wins. Without any,
	// the command directory itself must be inside the project.
	gate := dir
	if s := sensitiveToken(command); s != "" {
		gate = s
	} else {
		candidates := append([]string{dir}, paths...)
		if len(paths) > 0 {
			gate = paths[0]
		}
		project, err := p.o.Authorizer.Authorize(p.cwd, provider, p.o.Account)
		for _, c := range candidates {
			if privacy.SensitivePath(c) || (err == nil && !inside(project.Contains, c)) {
				gate = c
				break
			}
		}
	}
	text := command
	if it.Output != nil {
		md["output_bytes"] = len(*it.Output)
		text += "\n" + *it.Output
	}
	e.Content = &store.Content{Text: text, Path: gate}
}

// sensitiveToken returns the first word of a command or script that names an
// authentication file, including reads that no parser reports.
func sensitiveToken(s string) string {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`\\=;|&<>(){}[],:$", r) }) {
		if privacy.SensitivePath(w) {
			return w
		}
	}
	return ""
}

func (p *parser) usageRecord(r record, offset int64, v payload) {
	if v.Usage == nil {
		if p.emit {
			p.sum.Gaps++
		}
		return
	}
	md := map[string]any{}
	// The thread total reconciles the deltas: an excess means lost samples.
	if t, prev := v.Thread, p.thread; t != nil && t.Total != nil && v.Usage.Total != nil {
		var before int64
		if prev != nil {
			before = *prev.Total
		}
		switch diff := *t.Total - before - *v.Usage.Total; {
		case prev != nil && *t.Total < before:
			md["counter_reset"] = true
			if p.emit {
				p.sum.Resets++
			}
		case diff > 0:
			md["unattributed_total"] = diff
			if p.emit {
				p.sum.Gaps++
			}
		}
		p.thread = t
	}
	e := store.Event{Kind: "usage.reported", CorrelationID: v.TurnID, PayloadMetadata: md,
		Usage: usage(v.Usage, "codex:token_usage_record", "observed")}
	if v.ResponseID != "" {
		e.NativeID = "response:" + v.ResponseID
	}
	p.add(r, offset, e)
}

// usage maps Codex counters: input includes cached input and output includes
// reasoning, so the subcomponents are never added to the totals.
func usage(t *tokens, semantics, quality string) *store.Usage {
	u := &store.Usage{InputTotal: nonNegative(t.Input), CacheRead: nonNegative(t.Cached), CacheWrite: nonNegative(t.CacheWrite),
		OutputTotal: nonNegative(t.Output), ReasoningOutput: nonNegative(t.Reasoning),
		RawSemantics: semantics + ";input_includes_cached;output_includes_reasoning", SampleKind: "delta", Quality: quality}
	// How cache writes relate to input is unverified: derive only without them.
	if u.InputTotal != nil && u.CacheRead != nil && *u.InputTotal >= *u.CacheRead &&
		(u.CacheWrite == nil || *u.CacheWrite == 0) {
		n := *u.InputTotal - *u.CacheRead
		u.InputUncached = &n
	}
	return u
}

func nonNegative(n *int64) *int64 {
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

func (p *parser) tokenCount(r record, offset int64, v payload) {
	p.rateLimits(r, offset, v)
	if p.hasRecords || v.Info == nil || v.Info.Total == nil {
		return
	}
	total, last, prev := *v.Info.Total, v.Info.Last, p.cumulative
	p.cumulative = &total
	delta := total
	md := map[string]any{}
	quality := "derived"
	reset, same := false, prev != nil
	if prev != nil {
		before := *prev
		d, b := delta.fields(), before.fields()
		for i := range d {
			cur, old := *d[i], *b[i]
			if cur == nil || old == nil {
				same = same && cur == old
				*d[i] = nil
				continue
			}
			n := *cur - *old
			reset = reset || n < 0
			same = same && n == 0
			*d[i] = &n
		}
	}
	switch {
	case same:
		return // repeated snapshot
	case reset:
		// A restarted counter equals its last sample; otherwise the last sample
		// is the best that can be attributed.
		md["counter_reset"] = true
		if p.emit {
			p.sum.Resets++
		}
		if last == nil {
			delta = tokens{}
			quality = "unknown"
		} else {
			delta = *last
			if !equal(last.Total, total.Total) {
				quality = "estimated"
			}
		}
	case prev == nil && last != nil && total.Total != nil && last.Total != nil && *total.Total > *last.Total:
		// Consumption before the first sample cannot be dated or attributed.
		md["unattributed_total"] = *total.Total - *last.Total
		delta = *last
		if p.emit {
			p.sum.Gaps++
		}
	}
	p.add(r, offset, store.Event{Kind: "usage.reported", Quality: quality, CorrelationID: p.turn, PayloadMetadata: md,
		Usage: usage(&delta, "codex:token_count_delta", quality)})
}

func equal(a, b *int64) bool { return a != nil && b != nil && *a == *b }

// rateLimits records the subscription quota when it changes. It is a share of
// the plan window, never tokens, and has no usage row.
func (p *parser) rateLimits(r record, offset int64, v payload) {
	l := v.RateLimits
	if l == nil || (l.Primary == nil && l.Secondary == nil) {
		return
	}
	md := map[string]any{}
	for name, w := range map[string]*rateWindow{"primary": l.Primary, "secondary": l.Secondary} {
		if w == nil {
			continue
		}
		if w.UsedPercent != nil {
			md[name+"_used_percent"] = *w.UsedPercent
		}
		if w.WindowMinutes != nil {
			md[name+"_window_minutes"] = *w.WindowMinutes
		}
		if w.ResetsAt != nil {
			md[name+"_resets_at"] = *w.ResetsAt
		}
	}
	if l.PlanType != "" {
		md["plan_type"] = clip(l.PlanType)
	}
	key, err := json.Marshal(md)
	if err != nil || string(key) == p.quota {
		return
	}
	p.quota = string(key)
	p.add(r, offset, store.Event{Kind: "usage.reported", Status: "quota", PayloadMetadata: md,
		NativeID: p.position(r, offset) + ":quota"})
}

// clip keeps short fields within the store limit.
func clip(s string) string {
	if len(s) > 256 {
		return strings.ToValidUTF8(s[:256], "")
	}
	return s
}

func validTime(s string) bool {
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

// inside resolves the path as the store does before testing containment.
func inside(contains func(string) bool, path string) bool {
	resolved, err := config.Canonical(path)
	return err == nil && contains(resolved)
}
