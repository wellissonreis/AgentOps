package claude

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"agentops/internal/privacy"
	"agentops/internal/store"
)

const synthetic = "<synthetic>" // model of locally generated error messages

type record struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	UUID             string          `json:"uuid"`
	ParentUUID       string          `json:"parentUuid"`
	SessionID        string          `json:"sessionId"`
	Timestamp        string          `json:"timestamp"`
	CWD              string          `json:"cwd"`
	Version          string          `json:"version"`
	GitBranch        string          `json:"gitBranch"`
	AgentID          string          `json:"agentId"`
	IsSidechain      bool            `json:"isSidechain"`
	IsMeta           bool            `json:"isMeta"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Effort           string          `json:"effort"`
	IsAPIError       bool            `json:"isApiErrorMessage"`
	Error            json.RawMessage `json:"error"`
	APIErrorStatus   *int            `json:"apiErrorStatus"`
	DurationMs       *int64          `json:"durationMs"`
	Origin           struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Compact *struct {
		Trigger string `json:"trigger"`
		Pre     *int64 `json:"preTokens"`
		Post    *int64 `json:"postTokens"`
		Dropped *int64 `json:"cumulativeDroppedTokens"`
	} `json:"compactMetadata"`
	Quota *struct {
		Status   string `json:"status"`
		ResetsAt *int64 `json:"resetsAt"`
		Type     string `json:"rateLimitType"`
	} `json:"quotaLimits"`
	Message struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *usage          `json:"usage"`
	} `json:"message"`
	Attachment *struct {
		Type        string          `json:"type"`
		Prompt      json.RawMessage `json:"prompt"`
		CommandMode string          `json:"commandMode"`
		Origin      struct {
			Kind string `json:"kind"`
		} `json:"origin"`
		Files []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
		Filename string          `json:"filename"`
		Snippet  string          `json:"snippet"`
		Content  json.RawMessage `json:"content"`
	} `json:"attachment"`
}

type usage struct {
	Input      *int64 `json:"input_tokens"`
	CacheWrite *int64 `json:"cache_creation_input_tokens"`
	CacheRead  *int64 `json:"cache_read_input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Details    *struct {
		Thinking *int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   *bool           `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type tool struct{ name, path string }

// recentIDs bounds the saved message ids. Repeated lines of one response are
// close together, and the store deduplicates any older one by its native id.
const recentIDs = 64

// parser holds the state of one file.
type parser struct {
	account string
	tools   map[string]tool // calls without result, by tool_use id
	usage   map[string]bool // message.id already reported
	recent  []string        // last reported ids, oldest first
}

// state is what the lines before the cursor contribute to the following ones.
type state struct {
	Tools map[string][2]string `json:"tools,omitempty"` // name, path
	Usage []string             `json:"usage,omitempty"`
}

// save returns the state to keep with the cursor, or "" when it holds something
// that looks like a secret: the file is then read again from the start.
func (p *parser) save(st store.Sink) string {
	s := state{Tools: map[string][2]string{}, Usage: p.recent}
	for id, t := range p.tools {
		if !st.Persistable(id, t.name, t.path) {
			return ""
		}
		s.Tools[id] = [2]string{t.name, t.path}
	}
	if !st.Persistable(s.Usage...) {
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
	if saved == "" || json.Unmarshal([]byte(saved), &s) != nil {
		return false
	}
	for id, t := range s.Tools {
		p.tools[id] = tool{name: t[0], path: t[1]}
	}
	for _, id := range s.Usage {
		p.reported(id)
	}
	return true
}

func (p *parser) reported(id string) {
	p.usage[id] = true
	p.recent = append(p.recent, id)
	if len(p.recent) > recentIDs {
		p.recent = p.recent[1:]
	}
}

func validTime(s string) bool {
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

// blocks accepts both forms of message content.
func blocks(raw json.RawMessage) []block {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []block{{Type: "text", Text: s}}
	}
	var b []block
	_ = json.Unmarshal(raw, &b)
	return b
}

// text joins the textual blocks and counts the others (images, references).
func text(raw json.RawMessage) (string, int) {
	var parts []string
	other := 0
	for _, b := range blocks(raw) {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		} else {
			other++
		}
	}
	return strings.Join(parts, "\n"), other
}

// toolPath returns the file a call reads or writes. For shell commands, a token
// naming an authentication file is returned so that the store withholds the
// content; other shell reads cannot be attributed to a file.
func toolPath(input json.RawMessage) string {
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Command      string `json:"command"`
	}
	_ = json.Unmarshal(input, &in)
	for _, tok := range strings.FieldsFunc(in.Command, func(r rune) bool {
		return strings.ContainsRune(" \t\r\n\"'`;|&<>()=", r)
	}) {
		if privacy.SensitivePath(tok) {
			return tok
		}
	}
	for _, p := range []string{in.FilePath, in.NotebookPath, in.Path} {
		if p != "" {
			return p
		}
	}
	return ""
}

// parse returns the events of one record. Records without uuid or cwd are
// auxiliary state (titles, queue, cost-state) and produce nothing.
func (p *parser) parse(r *record) []store.Event {
	if r.UUID == "" || r.CWD == "" {
		return nil
	}
	base := store.Event{
		Source: sourceName, SourceVersion: r.Version, Provider: Provider, Account: p.account, CWD: r.CWD,
		SourceSessionID: r.SessionID, ParentID: r.ParentUUID, Quality: "observed",
		Model: r.Message.Model, ReasoningEffort: r.Effort,
	}
	if r.Timestamp != "" {
		ts := r.Timestamp
		base.Timestamp = &ts
	} else {
		base.Quality = "unknown"
	}
	if r.IsSidechain {
		base.Agent = r.AgentID
	}
	if base.Model == synthetic {
		base.Model = ""
	}
	var out []store.Event
	// add appends an event; suffix makes the native id unique within the line.
	add := func(kind, suffix string, meta map[string]any, content, path string) *store.Event {
		e := base
		e.Kind, e.NativeID, e.PayloadMetadata = kind, r.UUID+suffix, meta
		if content != "" {
			e.Content = &store.Content{Text: content, Path: path}
		}
		out = append(out, e)
		return &out[len(out)-1]
	}

	switch r.Type {
	case "user":
		p.user(r, add)
	case "assistant":
		p.assistant(r, add)
	case "system":
		switch r.Subtype {
		case "compact_boundary":
			meta := map[string]any{}
			if c := r.Compact; c != nil {
				meta["trigger"] = c.Trigger
				put(meta, "pre_tokens", c.Pre)
				put(meta, "post_tokens", c.Post)
				put(meta, "cumulative_dropped_tokens", c.Dropped)
			}
			add("session.compacted", "", meta, "", "")
		}
		// turn_duration has no event kind in the contract.
	case "attachment":
		p.attachment(r, add)
	}
	return out
}

type adder func(kind, suffix string, meta map[string]any, content, path string) *store.Event

func put(m map[string]any, k string, v *int64) {
	if v != nil {
		m[k] = *v
	}
}

func (p *parser) user(r *record, add adder) {
	var texts []string
	others := 0
	for i, b := range blocks(r.Message.Content) {
		switch b.Type {
		case "tool_result":
			t, known := p.tools[b.ToolUseID]
			delete(p.tools, b.ToolUseID)
			body, other := text(b.Content)
			meta := map[string]any{"tool": t.name}
			if other > 0 {
				meta["non_text_blocks"] = other
			}
			// Without the call, the origin file is unknown: keep no content.
			if !known {
				meta["call_missing"], meta["content_bytes"], body = true, len(body), ""
			}
			e := add("tool.completed", ":"+strconv.Itoa(i), meta, body, t.path)
			e.CorrelationID = b.ToolUseID
			if b.IsError != nil {
				e.Status = "ok"
				if *b.IsError {
					e.Status = "error"
				}
			}
		case "text":
			texts = append(texts, b.Text)
		default:
			others++
		}
	}
	if len(texts) == 0 && others == 0 {
		return
	}
	body := strings.Join(texts, "\n")
	meta := map[string]any{}
	if others > 0 {
		meta["non_text_blocks"] = others
	}
	if r.Origin.Kind != "" {
		meta["origin"] = r.Origin.Kind
	}
	// Only human or plain prompts are user input; harness injections are
	// kept as briefings with their origin.
	kind := "message.user"
	switch {
	case r.IsCompactSummary:
		kind, meta["origin"] = "message.briefing", "compact_summary"
	case r.IsMeta:
		kind, meta["meta"] = "message.briefing", true
	case r.IsSidechain:
		kind, meta["origin"] = "message.briefing", "subagent_prompt"
	case r.Origin.Kind != "" && r.Origin.Kind != "human":
		kind = "message.briefing"
	}
	add(kind, ":text", meta, body, "")
}

func (p *parser) assistant(r *record, add adder) {
	isSynthetic := r.Message.Model == synthetic
	for i, b := range blocks(r.Message.Content) {
		suffix := ":" + strconv.Itoa(i)
		switch b.Type {
		case "text":
			meta := map[string]any{"message_id": r.Message.ID}
			if r.IsAPIError {
				meta["api_error"] = true
				var code string
				if json.Unmarshal(r.Error, &code) == nil && code != "" {
					meta["error"] = code
				}
				if r.APIErrorStatus != nil {
					meta["api_error_status"] = *r.APIErrorStatus
				}
				if q := r.Quota; q != nil {
					meta["quota_status"], meta["rate_limit_type"] = q.Status, q.Type
					put(meta, "quota_resets_at", q.ResetsAt)
				}
			}
			e := add("message.agent", suffix, meta, b.Text, "")
			if r.IsAPIError {
				e.Status = "error"
			}
		case "tool_use":
			t := tool{name: b.Name, path: toolPath(b.Input)}
			p.tools[b.ID] = t
			meta := map[string]any{"tool": b.Name, "message_id": r.Message.ID}
			e := add("tool.started", suffix, meta, string(b.Input), t.path)
			e.CorrelationID = b.ID
		}
		// thinking blocks are not collected.
	}
	u := r.Message.Usage
	id := r.Message.ID
	if u == nil || id == "" || isSynthetic || p.usage[id] {
		return
	}
	// One response is written as several lines repeating the same usage.
	p.reported(id)
	su := &store.Usage{
		InputUncached: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, OutputTotal: u.Output,
		RawSemantics: semantics, SampleKind: "delta", Quality: "observed",
	}
	if u.Input != nil && u.CacheWrite != nil && u.CacheRead != nil {
		total := *u.Input + *u.CacheWrite + *u.CacheRead
		su.InputTotal = &total
	}
	if u.Details != nil {
		su.ReasoningOutput = u.Details.Thinking
	}
	var meta map[string]any
	if r.GitBranch != "" {
		meta = map[string]any{"git_branch": r.GitBranch}
	}
	e := add("usage.reported", "", meta, "", "")
	e.NativeID, e.CorrelationID, e.Usage = "usage:"+id, id, su
}

func (p *parser) attachment(r *record, add adder) {
	a := r.Attachment
	if a == nil {
		return
	}
	switch a.Type {
	case "instructions":
		for i, f := range a.Files {
			add("message.briefing", ":"+strconv.Itoa(i), map[string]any{"origin": "instructions"}, f.Content, f.Path)
		}
	case "queued_command": // delivered mid-turn; not repeated as a user line
		body, other := text(a.Prompt)
		kind := "message.briefing"
		if a.Origin.Kind == "human" {
			kind = "message.user"
		}
		meta := map[string]any{"origin": a.Origin.Kind, "queued": true}
		if other > 0 {
			meta["non_text_blocks"] = other
		}
		add(kind, "", meta, body, "")
	case "edited_text_file":
		if a.Filename != "" {
			add("message.briefing", "", map[string]any{"origin": "edited_file"}, a.Snippet, a.Filename)
		}
	case "file":
		var c struct {
			File struct {
				FilePath string `json:"filePath"`
				Content  string `json:"content"`
			} `json:"file"`
		}
		_ = json.Unmarshal(a.Content, &c)
		path := c.File.FilePath
		if path == "" {
			path = a.Filename
		}
		if path != "" {
			add("message.briefing", "", map[string]any{"origin": "attached_file"}, c.File.Content, path)
		}
	}
}
