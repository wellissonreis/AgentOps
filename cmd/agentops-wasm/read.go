// Reading the text of chosen sessions on demand. The importers run over a sink
// that only holds, in memory, the messages and tool calls of those sessions:
// nothing reaches a store or the saved state. Everything returned is sanitized
// and truncated here. Tool results, briefings (instructions, attachments,
// injections) and reasoning are never returned.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/privacy"
	"agentops/internal/store"
)

// Limits of sanitized text, in bytes unless said otherwise. Zero takes the default.
const (
	defaultMessageBytes = 500
	defaultTotalBytes   = 40 << 10
	maxMessageChars     = 100_000
	maxMessageBytes     = utf8.UTFMax * maxMessageChars
	maxTotalBytes       = 64 << 20
)

// ReadSource is a directory as in Request: ClaudeDir or CodexHome.
type ReadSource struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Dir      string `json:"dir"`
}

// SessionRef names a session as the detail does.
type SessionRef struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	ID       string `json:"id"`
}

// ReadRequest asks for the text of some sessions, under the same allowlist as
// an analysis.
type ReadRequest struct {
	Projects []config.Project `json:"projects"`
	Sources  []ReadSource     `json:"sources"`
	Sessions []SessionRef     `json:"sessions"`
	// MessageBytes bounds each message; TotalBytes all of them, with the tool
	// names, shared among the sessions.
	MessageBytes int `json:"message_bytes,omitempty"`
	// MessageChars, when set, bounds each message in characters instead.
	MessageChars int  `json:"message_chars,omitempty"`
	TotalBytes   int  `json:"total_bytes,omitempty"`
	Tools        bool `json:"tools,omitempty"` // include tool calls
	// ToolNamesOnly leaves the input of the tool calls out.
	ToolNamesOnly bool `json:"tool_names_only,omitempty"`
	MainOnly      bool `json:"main_only,omitempty"` // leave subagents out
}

// Message is one sanitized prompt, reply or tool call.
type Message struct {
	TS   string `json:"ts,omitempty"`
	Role string `json:"role"` // "user", "assistant" or "tool"
	Tool string `json:"tool,omitempty"`
	Text string `json:"text"`
	Cut  int    `json:"cut,omitempty"` // truncated: bytes, or characters under MessageChars
	Side bool   `json:"side,omitempty"`
}

// Transcript is what was read of one session.
type Transcript struct {
	SessionRef
	Found    bool      `json:"found"`
	Messages []Message `json:"messages"`
	Omitted  int       `json:"omitted,omitempty"` // messages left out by TotalBytes
}

// ReadResponse holds one transcript per requested session, in the same order.
type ReadResponse struct {
	Sessions []Transcript `json:"sessions"`
	Errors   []string     `json:"errors,omitempty"`
}

type raw struct {
	at               time.Time
	ts, role, tool   string
	text, originPath string
	side             bool
}

type held struct {
	found    bool
	seen     map[string]bool // native ids: resumed files repeat lines
	messages []raw
}

// capture is a store.Sink that keeps no cursor, so every file is read whole, and
// holds the text of the wanted sessions only.
type capture struct {
	want          map[string]*held // by sessionKey
	tools, nested bool
}

func (c *capture) Cursor(context.Context, string) (*store.Cursor, error) { return nil, nil }

// Persistable refuses everything, so that no parser state is encoded either.
func (c *capture) Persistable(...string) bool { return false }

func (c *capture) Apply(_ context.Context, b store.Batch) (store.Result, error) {
	for i := range b.Events {
		e := &b.Events[i]
		h := c.want[sessionKey(e.Provider, e.Account, e.SourceSessionID)]
		if h == nil {
			continue
		}
		h.found = true
		m := raw{side: e.Agent != ""}
		switch e.Kind {
		case "message.user":
			m.role = "user"
		case "message.agent":
			m.role = "assistant"
		case "tool.started":
			if !c.tools {
				continue
			}
			m.role = "tool"
			m.tool, _ = e.PayloadMetadata["tool"].(string)
		default:
			continue
		}
		if e.Content == nil || (m.side && !c.nested) || h.seen[e.NativeID] {
			continue
		}
		h.seen[e.NativeID] = true
		m.text, m.originPath = e.Content.Text, e.Content.Path
		if e.Timestamp != nil {
			if at, err := time.Parse(time.RFC3339Nano, *e.Timestamp); err == nil {
				m.at, m.ts = at, at.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
		h.messages = append(h.messages, m)
	}
	return store.Result{Inserted: len(b.Events)}, nil
}

// harness matches blocks the tools write inside user messages: injected context
// and the output of shell commands, which may be the content of any file.
var harness = func() *regexp.Regexp {
	var alternatives []string
	for _, tag := range []string{"system-reminder", "bash-stdout", "bash-stderr", "local-command-stdout", "local-command-stderr",
		"user_shell_command", "environment_context", "user_instructions"} {
		alternatives = append(alternatives, "<"+tag+`>.*?(?:</`+tag+`>|\z)`)
	}
	return regexp.MustCompile("(?s)" + strings.Join(alternatives, "|"))
}()

// word splits prose, JSON and commands into candidate paths.
var word = regexp.MustCompile("[^\\s\"'`;|&<>()\\[\\]{},=:$*]+")

// redactPaths hides the names of authentication files, which the sanitizer keeps.
func redactPaths(text string) string {
	return word.ReplaceAllStringFunc(text, func(w string) string {
		p := strings.TrimRight(w, ".!?")
		// A bare word as "secrets" or "cookies" in prose is not a path.
		if !(strings.ContainsAny(p, `/\.`) || strings.HasPrefix(p, "id_")) || !privacy.SensitivePath(p) {
			return w
		}
		return "[REDACTED:credential_path]" + w[len(p):]
	})
}

// clean sanitizes and only then truncates, so that a cut cannot hide a secret.
// The result has at most limit bytes and, if chars is set, chars characters; cut
// counts what was left out in the unit of the limit asked for.
func clean(san *privacy.Sanitizer, m raw, limit, chars int) (text string, cut int) {
	if m.originPath != "" && privacy.SensitivePath(m.originPath) {
		text = "[omitido: chamada sobre arquivo de autenticação]"
	} else if res, err := san.Sanitize(harness.ReplaceAllString(m.text, "[omitido: contexto do harness ou saída de comando]"), 0); err != nil {
		text = "[bloqueado: não foi possível sanitizar com segurança]"
	} else {
		text = redactPaths(res.Text)
	}
	n := len(text)
	if chars > 0 {
		count := 0
		for i := range text {
			if count == chars {
				n = i
				break
			}
			count++
		}
	}
	if n > limit {
		for n = limit; n > 0 && !utf8.RuneStart(text[n]); {
			n--
		}
	}
	if chars > 0 {
		return text[:n], utf8.RuneCountInString(text[n:])
	}
	return text[:n], len(text) - n
}

// readSessions reads the sources and returns the wanted sessions.
func readSessions(ctx context.Context, req ReadRequest) (ReadResponse, error) {
	res := ReadResponse{Sessions: []Transcript{}}
	if len(req.Sessions) == 0 || len(req.Sources) == 0 {
		return res, errors.New("no session or source selected")
	}
	cfg, err := config.New(config.Config{Projects: req.Projects})
	if err != nil {
		return res, err
	}
	san, err := privacy.New(nil)
	if err != nil {
		return res, err
	}
	sink := &capture{want: map[string]*held{}, tools: req.Tools, nested: !req.MainOnly}
	for _, s := range req.Sessions {
		sink.want[sessionKey(s.Provider, s.Account, s.ID)] = &held{seen: map[string]bool{}}
	}
	for _, s := range req.Sources {
		var err error
		switch s.Provider {
		case claude.Provider:
			_, err = claude.Import(ctx, sink, cfg, claude.Source{ConfigDir: s.Dir, Account: s.Account})
		case "codex":
			_, err = codex.Import(ctx, sink, codex.Options{Home: s.Dir, Account: s.Account, Authorizer: cfg})
		default:
			err = errors.New("unknown provider")
		}
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", s.Provider, err))
		}
	}

	perMessage := min(cmp.Or(max(req.MessageBytes, 0), defaultMessageBytes), maxMessageBytes)
	chars := min(max(req.MessageChars, 0), maxMessageChars)
	if chars > 0 {
		perMessage = maxMessageBytes
	}
	left := min(cmp.Or(max(req.TotalBytes, 0), defaultTotalBytes), maxTotalBytes)
	for i, ref := range req.Sessions {
		h := sink.want[sessionKey(ref.Provider, ref.Account, ref.ID)]
		t := Transcript{SessionRef: ref, Found: h.found, Messages: []Message{}}
		slices.SortStableFunc(h.messages, func(a, b raw) int { return a.at.Compare(b.at) })
		// An equal share of what is left: what one does not use goes to the next.
		share := left / (len(req.Sessions) - i)
		for n, m := range h.messages {
			tool := ""
			if m.role == "tool" {
				tool = san.String(m.tool)
			}
			limit := min(perMessage, share-len(tool))
			if limit <= 0 {
				t.Omitted = len(h.messages) - n
				break
			}
			var text string
			var cut int
			if m.role != "tool" || !req.ToolNamesOnly {
				text, cut = clean(san, m, limit, chars)
			}
			size := len(text) + len(tool)
			share, left = share-size, left-size
			t.Messages = append(t.Messages, Message{TS: m.ts, Role: m.role, Tool: tool, Text: text, Cut: cut, Side: m.side})
		}
		res.Sessions = append(res.Sessions, t)
	}
	return res, nil
}
