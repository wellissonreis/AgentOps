package codex

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type counter struct {
	r io.ReaderAt
	n *int64
}

func (c counter) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	*c.n += int64(n)
	return n, err
}

func countReads(t *testing.T) *int64 {
	n, old := new(int64), wrapReader
	wrapReader = func(f io.ReaderAt) io.ReaderAt { return counter{f, n} }
	t.Cleanup(func() { wrapReader = old })
	return n
}

func line(kind, payload string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-20T10:00:00Z","type":%q,"payload":%s}`+"\n", kind, payload)
}

func count(total, last int) string {
	return line("event_msg", fmt.Sprintf(`{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d},"last_token_usage":{"input_tokens":%d}},"rate_limits":{"primary":{"used_percent":5}}}`, total, last))
}

// head leaves state behind: cumulative total, quota, model and a pending call.
func head(root string) string {
	var b strings.Builder
	b.WriteString(line("session_meta", fmt.Sprintf(`{"id":"s","cwd":%q,"agent_nickname":"nick"}`, root)))
	b.WriteString(line("turn_context", fmt.Sprintf(`{"cwd":%q,"model":"model-a","turn_id":"t1"}`, root)))
	for range 200 {
		b.WriteString(line("world_state", `{"x":"`+strings.Repeat("x", 1000)+`"}`))
	}
	b.WriteString(count(100, 100))
	b.WriteString(line("response_item", `{"type":"function_call","call_id":"c1","name":"shell","arguments":"cat x"}`))
	return b.String()
}

var tail = line("response_item", `{"type":"function_call_output","call_id":"c1","output":"SHELLBODY"}`) + count(130, 30)

func appendFile(t *testing.T, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
}

func deltaSetup(t *testing.T) (env, string) {
	e := setup(t)
	path := filepath.Join(e.home, "sessions", "2026", "11", "20", "rollout-s.jsonl")
	write(t, path, head(e.root))
	e.run(t)
	return e, path
}

func checkTail(t *testing.T, e env) {
	t.Helper()
	e.check(t, `SELECT concat_ws('|', count(*), sum(input_total)) FROM usage`, "2|130")
	e.check(t, `SELECT count(*) FROM events WHERE status='quota'`, "1")
	e.check(t, `SELECT concat_ws('|', model, agent, json_extract(payload_metadata,'$.content_omitted'))
		FROM events WHERE kind='tool.completed'`, "model-a|nick|command_output")
}

func TestAppendReadsOnlyDelta(t *testing.T) {
	e, path := deltaSetup(t)
	n := countReads(t)
	if s := e.run(t); s.Inserted != 0 || *n > 2*window {
		t.Fatalf("unchanged: %+v read %d", s, *n)
	}
	*n = 0
	appendFile(t, path, tail[:40])
	if s := e.run(t); s.Inserted != 0 || s.Corrupt != 0 {
		t.Fatalf("partial %+v", s)
	}
	if limit := int64(2*40 + 2*window); *n > limit {
		t.Errorf("partial: read %d bytes, limit %d", *n, limit)
	}
	*n = 0
	appendFile(t, path, tail[40:])
	if s := e.run(t); s.Inserted != 2 || s.Duplicates != 0 || s.Resets != 0 || s.Gaps != 0 {
		t.Fatalf("append %+v", s)
	}
	// The delta is read twice: record types first, then events.
	if limit := int64(2*len(tail) + 4*window); *n > limit {
		t.Errorf("append: read %d bytes, limit %d", *n, limit)
	}
	checkTail(t, e)
}

func TestMissingStateRereads(t *testing.T) {
	e, path := deltaSetup(t)
	if _, err := e.st.DB().Exec(`DELETE FROM cursor_state`); err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, tail)
	n := countReads(t)
	if s := e.run(t); s.Inserted != 2 || s.Duplicates != 0 {
		t.Fatalf("%+v", s)
	}
	if *n < int64(len(head(e.root))) {
		t.Errorf("read only %d bytes", *n)
	}
	checkTail(t, e)
}

func TestChangedFileRereadsAll(t *testing.T) {
	msg := line("event_msg", `{"type":"item_completed","item":{"type":"UserMessage","id":"new","content":[{"text":"new"}]}}`)
	for _, name := range []string{"truncated", "rewritten", "replaced"} {
		t.Run(name, func(t *testing.T) {
			e, path := deltaSetup(t)
			full := head(e.root)
			first := full[:strings.Index(full, "\n")+1]
			data, target := full+msg, path
			switch name {
			case "truncated":
				data = first + msg
			case "rewritten":
				data = strings.Replace(full, "cat x", "cat y", 1) + msg // same size, new tail
			case "replaced":
				target = path + ".tmp"
			}
			n := countReads(t)
			write(t, target, data)
			if target != path {
				if err := os.Rename(target, path); err != nil {
					t.Fatal(err)
				}
			}
			if s := e.run(t); s.Inserted != 1 {
				t.Fatalf("%+v", s)
			}
			if *n < int64(len(data)) {
				t.Errorf("read %d of %d bytes", *n, len(data))
			}
			e.check(t, `SELECT concat_ws('|', count(*), sum(input_total)) FROM usage`, "1|100")
		})
	}
}
