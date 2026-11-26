package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

// All data here is a labelled fixture.
const (
	secret = "sk-abcdefghijklmnopqrstuvwxyz012345"
	host   = "127.0.0.1:8787"
)

type env struct {
	h   http.Handler
	st  *store.Store
	cfg *config.Config
	add func(...store.Event)
}

func setup(t *testing.T, policy string) env {
	t.Helper()
	root, err := config.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: []config.Project{{Slug: "FIXTURE", Roots: []string{root}, ContentPolicy: policy,
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}, {Provider: "codex", Account: "codex"}}}}}
	path := filepath.Join(t.TempDir(), "a.db")
	st, err := store.Open(context.Background(), path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	add := func(events ...store.Event) {
		t.Helper()
		for i := range events {
			e := &events[i]
			e.CWD, e.Quality = root, "observed"
			if e.Provider == "" {
				e.Provider, e.Account = "claude", "claude2"
			}
			e.Source = e.Provider
		}
		if _, err := st.Apply(context.Background(), store.Batch{Events: events}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(s string) *string { return &s }
	n := int64(42)
	usage := &store.Usage{InputTotal: &n, RawSemantics: "x", SampleKind: "delta", Quality: "observed"}
	add(
		store.Event{NativeID: "t0", SourceSessionID: "s1", Kind: "task.created", TaskID: "T1", AttemptID: "1",
			Timestamp: at("2026-11-26T10:00:00Z")},
		store.Event{NativeID: "m1", SourceSessionID: "s1", Kind: "message.user", Timestamp: at("2026-11-26T12:00:00Z"),
			Content: &store.Content{Text: "PROMPT-MARKER please"}},
		store.Event{NativeID: "u1", SourceSessionID: "s1", Kind: "usage.reported", Model: "m-a",
			Timestamp: at("2026-11-26T12:00:01Z"), Usage: usage},
		store.Event{NativeID: "r1", SourceSessionID: "s1", Kind: "tool.started", CorrelationID: "c1",
			Timestamp: at("2026-11-26T12:00:02Z"), PayloadMetadata: map[string]any{"tool": "Read", "level": "call"},
			Content: &store.Content{Text: `{"file_path":"/x/a.go"}`}},
		store.Event{NativeID: "m2", SourceSessionID: "s2", Kind: "message.agent", Provider: "codex", Account: "codex",
			Model: "m-b", Agent: "w1", Timestamp: at("2026-11-20T12:00:00Z"), Content: &store.Content{Text: "ANSWER-MARKER"}},
	)
	// A value that escaped earlier sanitization must still not be shown.
	if _, err := st.DB().Exec(`UPDATE contents SET text = text || ' key ' || ? WHERE text LIKE 'PROMPT%'`, secret); err != nil {
		t.Fatal(err)
	}
	ro, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)"}).String())
	if err != nil {
		t.Fatal(err)
	}
	ro.SetMaxOpenConns(1)
	t.Cleanup(func() { ro.Close() })
	h, err := New(Options{Config: cfg, DB: ro, Hosts: Hosts("8787"), Version: "test",
		Static: fstest.MapFS{"index.html": {Data: []byte("<title>fixture</title>")}},
		Now:    func() time.Time { return time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	return env{h, st, cfg, add}
}

func (e env) do(method, target, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+host+target, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(requestHeader, "1")
	}
	for k, v := range header {
		if k == "Host" {
			r.Host = v
		} else if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e env) get(t *testing.T, target string) (map[string]any, string) {
	t.Helper()
	w := e.do("GET", target, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", target, w.Code, w.Body)
	}
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v, w.Body.String()
}

// at walks decoded JSON by dot separated keys and list indexes.
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			var i int
			if _, err := fmt.Sscan(k, &i); err != nil || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func TestOverviewFilters(t *testing.T) {
	e := setup(t, "content")
	for query, want := range map[string]float64{
		"period=all":                       5,
		"period=today":                     4,
		"from=2026-11-20&to=2026-11-20":    1,
		"period=all&provider=codex":        1,
		"period=all&account=claude2":       4,
		"period=all&model=m-a":             1,
		"period=all&model=unknown":         3,
		"period=all&agent=w1":              1,
		"period=all&account=other-account": 0,
	} {
		v, body := e.get(t, "/api/overview?"+query)
		if got := at(v, "totals.events"); got != want {
			t.Errorf("%s: events=%v want %v", query, got, want)
		}
		if strings.Contains(body, "MARKER") {
			t.Errorf("%s: overview carries content", query)
		}
	}
	v, _ := e.get(t, "/api/overview?period=today")
	if at(v, "totals.tokens.input_total") != 42.0 || at(v, "totals.tokens.output_total") != nil {
		t.Error("tokens:", at(v, "totals.tokens"))
	}
	// The codex source has no data today: a declared gap.
	if at(v, "coverage.1.available") != false || at(v, "tasks.available") != true {
		t.Error("coverage/tasks:", at(v, "coverage"), at(v, "tasks.available"))
	}
	// Empty state: no instrumented task means no delivery metric.
	v, _ = e.get(t, "/api/overview?period=all&provider=codex")
	if at(v, "tasks.available") != false || at(v, "tasks.summary") != nil {
		t.Error("tasks without evidence:", at(v, "tasks"))
	}
	for _, bad := range []string{"period=week", "timezone=Nowhere/X", "from=26/11"} {
		if w := e.do("GET", "/api/overview?"+bad, "", nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := e.do("GET", "/api/overview?project=other", "", nil); w.Code != 404 {
		t.Error("unknown project:", w.Code)
	}
	v, _ = e.get(t, "/api/meta")
	if fmt.Sprint(v["models"]) != "[m-a m-b unknown]" || fmt.Sprint(v["agents"]) != "[unattributed w1]" {
		t.Error("meta:", v["models"], v["agents"])
	}
}

func TestSessionsAndDetail(t *testing.T) {
	e := setup(t, "content")
	v, body := e.get(t, "/api/sessions?period=all&page_size=1")
	if at(v, "pagination.total") != 2.0 || len(v["sessions"].([]any)) != 1 || at(v, "sessions.0.source_session_id") != "s1" {
		t.Fatal(body)
	}
	if strings.Contains(body, "MARKER") {
		t.Error("session list carries content")
	}
	id := at(v, "sessions.0.session_id").(string)
	v, _ = e.get(t, "/api/sessions?period=all&page_size=1&page=2")
	if at(v, "sessions.0.source_session_id") != "s2" {
		t.Error("second page:", v)
	}
	if w := e.do("GET", "/api/sessions?page=0", "", nil); w.Code != 400 {
		t.Error("page=0:", w.Code)
	}

	// Only the page's contents are read, sanitized again.
	v, body = e.get(t, "/api/sessions/"+id+"?period=all&page_size=1&page=2")
	if !strings.Contains(body, "PROMPT-MARKER") || strings.Contains(body, secret) || strings.Contains(body, "a.go") {
		t.Error("detail page:", body)
	}
	if at(v, "pagination.total") != 4.0 {
		t.Error("pagination:", v["pagination"])
	}
	if w := e.do("GET", "/api/sessions/"+id+"?from=2026-11-20&to=2026-11-20", "", nil); w.Code != 404 {
		t.Error("outside period:", w.Code)
	}

	// Returning the project to metadata hides content stored earlier.
	e.cfg.Projects[0].ContentPolicy = "metadata"
	v, body = e.get(t, "/api/sessions/"+id+"?period=all")
	if strings.Contains(body, "MARKER") || at(v, "events.1.content_withheld") != "policy" {
		t.Error("metadata policy:", body)
	}
}

func TestTaskAndContext(t *testing.T) {
	e := setup(t, "content")
	v, _ := e.get(t, "/api/tasks/T1?period=today")
	if at(v, "task.state") != "open" || at(v, "task.timeline.0.kind") != "task.created" || at(v, "task.lead_ms") != nil {
		t.Error("task:", v)
	}
	if w := e.do("GET", "/api/tasks/T9", "", nil); w.Code != 404 {
		t.Error("unknown task:", w.Code)
	}
	v, body := e.get(t, "/api/context?period=today")
	if at(v, "counts.file_reads") != 1.0 || v["response_tokens"] != nil || v["internal_context"] != "unavailable" {
		t.Error("context:", body)
	}
	if strings.Contains(body, "MARKER") {
		t.Error("context carries content")
	}
}

func TestLocalSecurity(t *testing.T) {
	e := setup(t, "content")
	for name, header := range map[string]map[string]string{
		"external origin":   {"Origin": "https://evil.example"},
		"null origin":       {"Origin": "null"},
		"other local port":  {"Origin": "http://127.0.0.1:5173"},
		"rebound host":      {"Host": "evil.example:8787"},
		"other port host":   {"Host": "127.0.0.1:9999"},
		"cross-site fetch":  {"Sec-Fetch-Site": "cross-site"},
		"same-site fetch":   {"Sec-Fetch-Site": "same-site"},
		"external via rbnd": {"Host": "evil.example:8787", "Origin": "http://evil.example:8787"},
	} {
		w := e.do("GET", "/api/overview", "", header)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, w.Code)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: CORS granted", name)
		}
	}
	for _, header := range []map[string]string{nil, {"Origin": "http://" + host, "Sec-Fetch-Site": "same-origin"},
		{"Host": "localhost:8787"}} {
		if w := e.do("GET", "/api/overview", "", header); w.Code != 200 {
			t.Errorf("%v: %d", header, w.Code)
		}
	}
	for name, header := range map[string]map[string]string{
		"form post":      {"Content-Type": "text/plain"},
		"missing header": {requestHeader: ""},
		"foreign post":   {"Origin": "https://evil.example"},
	} {
		if w := e.do("POST", "/api/export/preview", `{}`, header); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := e.do("OPTIONS", "/api/export", "", nil); w.Code == 200 || w.Code == 204 {
		t.Error("preflight granted:", w.Code)
	}
	w := e.do("GET", "/", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "fixture") || w.Header().Get("Content-Security-Policy") == "" {
		t.Error("static:", w.Code, w.Header())
	}
	if w := e.do("POST", "/", `{}`, nil); w.Code != 405 {
		t.Error("post static:", w.Code)
	}
	if w := e.do("GET", "/api/nothing", "", nil); w.Code != 404 {
		t.Error("unknown api:", w.Code)
	}
}

func TestExport(t *testing.T) {
	e := setup(t, "content")
	for _, forensic := range []bool{false, true} {
		body := fmt.Sprintf(`{"period":"all","forensic":%v`, forensic)
		w := e.do("POST", "/api/export/preview", body+"}", nil)
		var p struct {
			Token            string
			Events, Contents int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		if p.Events != 5 || (p.Contents > 0) != forensic || strings.Contains(w.Body.String(), "MARKER") {
			t.Error("preview:", w.Body)
		}
		for _, token := range []string{"", "wrong"} {
			if w := e.do("POST", "/api/export", body+`,"confirm":"`+token+`"}`, nil); w.Code != 409 {
				t.Errorf("token %q: %d", token, w.Code)
			}
		}
		w = e.do("POST", "/api/export", body+`,"confirm":"`+p.Token+`"}`, nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" ||
			!strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; filename=agentops-FIXTURE-") {
			t.Fatal(w.Code, w.Header(), w.Body)
		}
		z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, f := range z.File {
			names[f.Name] = true
		}
		if !names["manifest.json"] || names["interactions.jsonl"] != forensic {
			t.Error("files:", names)
		}
	}
	for _, body := range []string{`{"model":"m-a"}`, `{"agent":"w1"}`, `{"out":"/tmp"}`, `{}{}`, `nope`} {
		if w := e.do("POST", "/api/export/preview", body, nil); w.Code != 400 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	e.cfg.Projects[0].ContentPolicy = "metadata"
	if w := e.do("POST", "/api/export/preview", `{"forensic":true}`, nil); w.Code != 400 {
		t.Error("forensic under metadata:", w.Code)
	}
}

func TestReloadsAfterChange(t *testing.T) {
	e := setup(t, "metadata")
	before, _ := e.get(t, "/api/overview?period=all")
	v1, _ := e.get(t, "/api/version")
	ts := "2026-11-26T13:00:00Z"
	e.add(store.Event{NativeID: "new", SourceSessionID: "s1", Kind: "message.user", Timestamp: &ts})
	after, _ := e.get(t, "/api/overview?period=all")
	v2, _ := e.get(t, "/api/version")
	if at(after, "totals.events") != at(before, "totals.events").(float64)+1 || v1["data_version"] == v2["data_version"] {
		t.Error("stale:", at(before, "totals.events"), at(after, "totals.events"), v1, v2)
	}
}
