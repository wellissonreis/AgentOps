package claude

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

func (e *env) line(uuid, kind, message string) string {
	return fmt.Sprintf(`{"type":%q,"uuid":%q,"sessionId":"s","cwd":%q,"timestamp":"2026-11-20T10:00:00Z","message":%s}`+"\n",
		kind, uuid, e.root, message)
}

func (e *env) reply(uuid, id, block string) string {
	return e.line(uuid, "assistant", fmt.Sprintf(`{"id":%q,"model":"m","content":[%s],"usage":{"input_tokens":1,"output_tokens":2}}`, id, block))
}

// head is a large consumed prefix that leaves a call without result and a
// message.id that the next lines repeat.
func (e *env) head() string {
	var b strings.Builder
	for i := range 200 {
		b.WriteString(e.line(fmt.Sprint("u", i), "user", `{"content":"`+strings.Repeat("x", 1000)+`"}`))
	}
	b.WriteString(e.reply("a1", "msg_1", `{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":".env"}}`))
	return b.String()
}

func (e *env) tail() string {
	return e.reply("a2", "msg_1", `{"type":"text","text":"ok"}`) +
		e.line("r1", "user", `{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ENVSECRETBODY"}]}`)
}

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

func (e *env) checkTail() {
	e.t.Helper()
	for query, want := range map[string]int64{
		`SELECT count(*) FROM usage`: 1,
		`SELECT count(*) FROM events WHERE kind='tool.completed' AND json_extract(payload_metadata,'$.tool')='Read'
			AND json_extract(payload_metadata,'$.agentops_content_withheld')='auth_file'`: 1,
		`SELECT count(*) FROM contents WHERE text LIKE '%ENVSECRETBODY%'`: 0,
	} {
		if got := e.count(query); got != want {
			e.t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

func TestAppendReadsOnlyDelta(t *testing.T) {
	e := setup(t, "claude2")
	path := filepath.Join(e.proj, "s.jsonl")
	head, tail := e.head(), e.tail()
	e.write(path, head)
	e.run("claude2")
	n := countReads(t)

	// A partial line waits and costs only itself.
	appendFile(t, path, tail[:40])
	if s := e.run("claude2"); s.Inserted != 0 || s.Corrupt != 0 {
		t.Fatalf("partial %+v", s)
	}
	if limit := int64(40 + 2*window); *n > limit {
		t.Errorf("partial: read %d bytes, limit %d", *n, limit)
	}
	*n = 0
	appendFile(t, path, tail[40:])
	if s := e.run("claude2"); s.Inserted != 2 || s.Duplicates != 0 {
		t.Fatalf("append %+v", s)
	}
	if limit := int64(len(tail) + 4*window); *n > limit {
		t.Errorf("append: read %d bytes of %d, limit %d", *n, len(head+tail), limit)
	}
	e.checkTail()
}

// Without saved state (older database or purge) the prefix is read once again
// and nothing is emitted twice.
func TestMissingStateRereads(t *testing.T) {
	e := setup(t, "claude2")
	path := filepath.Join(e.proj, "s.jsonl")
	e.write(path, e.head())
	e.run("claude2")
	if _, err := e.store.DB().Exec(`DELETE FROM cursor_state`); err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, e.tail())
	n := countReads(t)
	if s := e.run("claude2"); s.Inserted != 2 || s.Duplicates != 0 {
		t.Fatalf("%+v", s)
	}
	if *n < int64(len(e.head())) {
		t.Errorf("read only %d bytes", *n)
	}
	e.checkTail()
}

func TestChangedFileRereadsAll(t *testing.T) {
	for name, change := range map[string]func(e *env, path string) string{
		"truncated": func(e *env, path string) string {
			data := e.line("n1", "user", `{"content":"new"}`)
			e.write(path, data)
			return data
		},
		"rewritten": func(e *env, path string) string {
			data := e.line("n1", "user", `{"content":"new"}`) + e.head()
			e.write(path, data)
			return data
		},
		"replaced": func(e *env, path string) string {
			data := e.head() + e.line("n1", "user", `{"content":"new"}`)
			e.write(path+".tmp", data)
			if err := os.Rename(path+".tmp", path); err != nil {
				e.t.Fatal(err)
			}
			return data
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, "claude2")
			path := filepath.Join(e.proj, "s.jsonl")
			e.write(path, e.head())
			e.run("claude2")
			n := countReads(t)
			data := change(e, path)
			if s := e.run("claude2"); s.Inserted != 1 {
				t.Fatalf("%+v", s)
			}
			if *n < int64(len(data)) {
				t.Errorf("read %d of %d bytes", *n, len(data))
			}
			if got := e.count(`SELECT count(*) FROM usage`); got != 1 {
				t.Errorf("usage rows %d", got)
			}
		})
	}
}
