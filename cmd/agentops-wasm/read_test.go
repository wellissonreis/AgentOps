//go:build !js

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"agentops/internal/config"
	"agentops/internal/privacy"
)

// Synthetic secrets, assembled so that no scanner flags this file.
var (
	jwt = "eyJ" + "hbGciOiJIUzI1NiJ9.eyJzdWIiOiJzeW50aCJ9.c3ludGhldGljc2ln"
	pem = "-----BEGIN " + "RSA PRIVATE KEY-----\nSYNTHETICKEYBODY\n-----END RSA PRIVATE KEY-----"
	ght = "ghp_" + strings.Repeat("Ab3d", 8)
)

// Strings that must never leave the core.
func forbidden() []string {
	return []string{apiKey, password, jwt, ght, "SYNTHETICKEYBODY",
		".ssh/id_rsa", ".aws/credentials", ".credentials.json", "auth.json",
		"AUTHFILEBODY", "RESULTBODY", "BASHSTDOUT", "REMINDERBODY", "ENVWRITE", "SIDEPROMPT", "INSTRUCTIONSBODY", "OUTSIDEPROJECT"}
}

type obj = map[string]any

func jsonl(t *testing.T, records ...obj) string {
	t.Helper()
	var b strings.Builder
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// secretSession writes a Claude and a Codex session full of things to redact.
func secretSession(t *testing.T, d dirs) {
	t.Helper()
	n := 0
	line := func(kind, session, cwd string, extra obj, content any) obj {
		n++
		r := obj{"type": kind, "uuid": "x-" + string(rune('a'+n)), "sessionId": session, "cwd": cwd, "version": "2.1",
			"timestamp": "2026-01-02T10:00:" + string([]byte{byte('0' + n/10), byte('0' + n%10)}) + "Z",
			"message":   obj{"role": kind, "id": "m" + string(rune('a'+n)), "model": "claude-x", "content": content}}
		for k, v := range extra {
			r[k] = v
		}
		return r
	}
	user := func(content any, extra obj) obj { return line("user", "sec", d.root, extra, content) }
	reply := func(content ...obj) obj { return line("assistant", "sec", d.root, nil, content) }
	text := func(s string) obj { return obj{"type": "text", "text": s} }
	tool := func(id, name string, input obj) obj {
		return obj{"type": "tool_use", "id": id, "name": name, "input": input}
	}
	result := func(id, body string) []obj {
		return []obj{{"type": "tool_result", "tool_use_id": id, "content": body}}
	}
	main := jsonl(t,
		user("PROMPT-ONE use "+apiKey+" and password="+password+" with Authorization: Bearer "+jwt, nil),
		user("PROMPT-TWO key "+pem+" end", nil),
		user("PROMPT-THREE read ~/.ssh/id_rsa, /home/x/.aws/credentials and `.claude/.credentials.json`. "+
			`Also C:\Users\x\.codex\auth.json and token `+ght, nil),
		reply(text("REPLY-ONE the token is "+jwt+" in @/home/x/.aws/credentials"),
			obj{"type": "thinking", "thinking": "THINKINGBODY"}),
		reply(tool("t1", "Read", obj{"file_path": "/home/x/.aws/credentials"}),
			tool("t2", "Write", obj{"file_path": d.root + "/.env", "content": "ENVWRITE=1"}),
			tool("t3", "Bash", obj{"command": "cat ~/.codex/auth.json"}),
			tool("t4", "Bash", obj{"command": "TOOL-OK deploy --token " + ght})),
		user(result("t1", "AUTHFILEBODY"), nil),
		user(result("t4", "RESULTBODY"), nil),
		user("<bash-input>cat x</bash-input><bash-stdout>BASHSTDOUT</bash-stdout> PROMPT-FOUR <system-reminder>REMINDERBODY</system-reminder>", nil),
		user("INSTRUCTIONSBODY", obj{"isMeta": true}),
		reply(text("REPLY-TWO done")),
		line("user", "other", d.root, nil, "OTHER-SESSION"),
		line("user", "sec", "/home/example/elsewhere", nil, "OUTSIDEPROJECT"),
	)
	side := jsonl(t,
		line("user", "sec", d.root, obj{"isSidechain": true, "agentId": "a"}, "SIDEPROMPT"),
		line("assistant", "sec", d.root, obj{"isSidechain": true, "agentId": "a"}, []obj{text("SIDE-REPLY")}),
	)
	project := filepath.Join(d.claude, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(d.root, "-"))
	rollout := jsonl(t,
		obj{"timestamp": "2026-01-03T10:00:00Z", "type": "session_meta", "payload": obj{"id": "cx", "cwd": d.root, "base_instructions": obj{"text": "INSTRUCTIONSBODY"}}},
		obj{"timestamp": "2026-01-03T10:00:01Z", "type": "event_msg", "payload": obj{"type": "item_completed", "item": obj{"id": "u1", "type": "UserMessage",
			"content": []obj{text("CODEX-PROMPT password=" + password + " see ~/.aws/credentials")}}}},
		obj{"timestamp": "2026-01-03T10:00:02Z", "type": "response_item", "payload": obj{"type": "custom_tool_call", "call_id": "c1", "name": "exec",
			"input": `exec_command({cmd:"cat .env"}) ENVWRITE`}},
		obj{"timestamp": "2026-01-03T10:00:03Z", "type": "response_item", "payload": obj{"type": "custom_tool_call_output", "call_id": "c1", "output": "RESULTBODY"}},
		obj{"timestamp": "2026-01-03T10:00:04Z", "type": "event_msg", "payload": obj{"type": "item_completed", "item": obj{"id": "a1", "type": "AgentMessage",
			"content": []obj{text("CODEX-REPLY " + apiKey)}}}},
	)
	for name, body := range map[string]string{
		filepath.Join(project, "sec.jsonl"):                                    main,
		filepath.Join(project, "sec", "subagents", "agent-a.jsonl"):            side,
		filepath.Join(d.codex, "sessions", "2026", "01", "rollout-1-cx.jsonl"): rollout,
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

var (
	secRef = SessionRef{Provider: "claude", Account: "claude2", ID: "sec"}
	cxRef  = SessionRef{Provider: "codex", Account: "codex", ID: "cx"}
)

func (d dirs) readRequest(refs ...SessionRef) ReadRequest {
	return ReadRequest{
		Projects: d.request(config.PolicyMetadata).Projects,
		Sources:  []ReadSource{{Provider: "claude", Account: "claude2", Dir: d.claude}, {Provider: "codex", Account: "codex", Dir: d.codex}},
		Sessions: refs, MessageBytes: 4000, TotalBytes: 1 << 20, Tools: true,
	}
}

func read(t *testing.T, req ReadRequest) (ReadResponse, string) {
	t.Helper()
	res, err := readSessions(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

func texts(tr Transcript) string {
	var b strings.Builder
	for _, m := range tr.Messages {
		b.WriteString(m.Role + " " + m.Tool + " " + m.Text + "\n")
	}
	return b.String()
}

func TestReadSessionRedacts(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	res, raw := read(t, d.readRequest(secRef, cxRef))
	if len(res.Errors) != 0 || len(res.Sessions) != 2 {
		t.Fatalf("errors=%v sessions=%d", res.Errors, len(res.Sessions))
	}
	for _, s := range append(forbidden(), "THINKINGBODY", "OTHER-SESSION") {
		if strings.Contains(raw, s) {
			t.Errorf("response holds %q", s)
		}
	}
	claude, codex := res.Sessions[0], res.Sessions[1]
	if !claude.Found || !codex.Found || claude.ID != "sec" || codex.ID != "cx" {
		t.Fatalf("found: %+v %+v", claude, codex)
	}
	for _, want := range []string{"user  PROMPT-ONE", "PROMPT-TWO", "PROMPT-THREE", "PROMPT-FOUR", "assistant  REPLY-ONE", "REPLY-TWO",
		"tool Read", "tool Write", "TOOL-OK", "SIDE-REPLY", "[REDACTED:credential_path]", "[REDACTED:"} {
		if !strings.Contains(texts(claude), want) {
			t.Errorf("claude lacks %q in\n%s", want, texts(claude))
		}
	}
	for _, want := range []string{"CODEX-PROMPT", "CODEX-REPLY", "tool exec"} {
		if !strings.Contains(texts(codex), want) {
			t.Errorf("codex lacks %q in\n%s", want, texts(codex))
		}
	}
	// In order of time, subagent messages marked.
	last := ""
	for _, m := range claude.Messages {
		if m.TS < last {
			t.Errorf("out of order: %s after %s", m.TS, last)
		}
		last = m.TS
		if m.Side != strings.Contains(m.Text, "SIDE-REPLY") {
			t.Errorf("side=%v for %q", m.Side, m.Text)
		}
	}

	// Without tools and subagents: what the export uses.
	req := d.readRequest(secRef)
	req.Tools, req.MainOnly = false, true
	res, _ = read(t, req)
	if got := texts(res.Sessions[0]); strings.Contains(got, "tool ") || strings.Contains(got, "SIDE-REPLY") || !strings.Contains(got, "REPLY-ONE") {
		t.Errorf("main only:\n%s", got)
	}
}

func TestReadSessionScope(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	// Another account, an unknown session and a root that does not hold the sessions.
	res, _ := read(t, d.readRequest(SessionRef{Provider: "claude", Account: "codex", ID: "sec"}, SessionRef{Provider: "claude", Account: "claude2", ID: "nope"}))
	for _, s := range res.Sessions {
		if s.Found || len(s.Messages) != 0 {
			t.Errorf("found %+v", s)
		}
	}
	req := d.readRequest(secRef, cxRef)
	req.Projects[0].Roots = []string{filepath.Join(d.base, "unrelated")}
	_, raw := read(t, req)
	if strings.Contains(raw, "PROMPT") || strings.Contains(raw, "REPLY") {
		t.Errorf("read outside the allowlist: %s", raw)
	}
}

func TestReadSessionLimits(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	size := func(res ReadResponse, perMessage int) (total int) {
		for _, s := range res.Sessions {
			for _, m := range s.Messages {
				if len(m.Text) > perMessage {
					t.Errorf("message of %d bytes, limit %d", len(m.Text), perMessage)
				}
				total += len(m.Text) + len(m.Tool)
			}
		}
		return
	}
	req := d.readRequest(secRef, cxRef)
	all, _ := read(t, req)
	count := len(all.Sessions[0].Messages)

	req.MessageBytes = 20
	res, _ := read(t, req)
	size(res, 20)
	first := res.Sessions[0].Messages[0]
	if first.Cut <= 0 || res.Sessions[0].Omitted != 0 || len(res.Sessions[0].Messages) != count {
		t.Errorf("per message: cut=%d omitted=%d", first.Cut, res.Sessions[0].Omitted)
	}

	req.MessageBytes, req.TotalBytes = 100, 400
	res, _ = read(t, req)
	if n := size(res, 100); n > 400 || n == 0 {
		t.Errorf("total %d bytes, limit 400", n)
	}
	for i, s := range res.Sessions {
		// Each session gets its share: a long one does not take everything.
		if len(s.Messages) == 0 {
			t.Errorf("session %d got nothing", i)
		}
	}
	if s := res.Sessions[0]; s.Omitted == 0 || s.Omitted+len(s.Messages) != count {
		t.Errorf("omitted=%d kept=%d of %d", s.Omitted, len(s.Messages), count)
	}

	// Zero means the defaults.
	req.MessageBytes, req.TotalBytes = 0, 0
	res, _ = read(t, req)
	if n := size(res, 500); n > 40<<10 {
		t.Errorf("default total %d", n)
	}
}

// What the export asks: names of the tools without their input, a limit in
// characters and totals of megabytes.
func TestReadSessionForExport(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	req := d.readRequest(secRef, cxRef)
	req.MessageBytes, req.MessageChars, req.TotalBytes, req.ToolNamesOnly, req.MainOnly = 0, 20000, 20<<20, true, true
	res, raw := read(t, req)
	for _, s := range append(forbidden(), "TOOL-OK", "exec_command") {
		if strings.Contains(raw, s) {
			t.Errorf("response holds %q", s)
		}
	}
	tools := 0
	for _, s := range res.Sessions {
		for _, m := range s.Messages {
			if m.Role == "tool" {
				tools++
				if m.Text != "" || m.Tool == "" || m.Cut != 0 {
					t.Errorf("tool %+v", m)
				}
			}
		}
	}
	if tools != 5 || res.Sessions[0].Omitted != 0 {
		t.Errorf("tools=%d omitted=%d", tools, res.Sessions[0].Omitted)
	}

	// The limit counts characters, not bytes, and so does what was cut.
	long := strings.Repeat("ã", 70000)
	text, cut := clean(mustSanitizer(t), message(long), maxMessageBytes, 20000)
	if utf8.RuneCountInString(text) != 20000 || cut != 50000 || !utf8.ValidString(text) {
		t.Errorf("chars=%d cut=%d", utf8.RuneCountInString(text), cut)
	}
	req.MessageChars = 5
	res, _ = read(t, req)
	if m := res.Sessions[0].Messages[0]; m.Text != "PROMP" || m.Cut <= 0 {
		t.Errorf("first %+v", m)
	}
}

func mustSanitizer(t *testing.T) *privacy.Sanitizer {
	t.Helper()
	san, err := privacy.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return san
}

func message(text string) raw { return raw{role: "user", text: text} }

// Reading keeps nothing: the state of the page is untouched.
func TestReadSessionKeepsState(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	var s session
	req := d.request(config.PolicyMetadata)
	if _, err := s.run(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	state, err := s.save()
	if err != nil || state == nil {
		t.Fatal(err)
	}
	for _, text := range []string{"PROMPT-ONE", "REPLY-ONE", "TOOL-OK", "CODEX-PROMPT"} {
		if strings.Contains(string(state), text) {
			t.Errorf("state holds %q", text)
		}
	}
	read(t, d.readRequest(secRef, cxRef))
	if again, err := s.save(); err != nil || again != nil {
		t.Errorf("state changed by reading: %d bytes %v", len(again), err)
	}
}

func TestReadSessionWasm(t *testing.T) {
	d := newDirs(t)
	secretSession(t, d)
	req := d.readRequest(secRef, cxRef)
	req.MessageBytes, req.TotalBytes = 100, 600
	_, native := read(t, req)
	got := runWasm(t, d, []step{{Read: &req}})
	if a, b := canonical(t, []byte(native)), canonical(t, got[0]); a != b {
		t.Errorf("differs\nnative: %s\n  wasm: %s", a, b)
	}
}
