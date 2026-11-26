// Package memory observes AI-Memory without calling it: the SQLite file is
// opened read-only and injections are measured in claude transcripts. Titles,
// bodies, queries and injected text are never returned. See docs/memory.md.
package memory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver
)

// Availability of the integration.
const (
	OK          = "ok"
	Unavailable = "unavailable"
)

// Report is what AI-Memory itself recorded about one repository.
type Report struct {
	Status string `json:"status"`
	// Reason never carries driver messages, only a fixed explanation.
	Reason        string    `json:"reason,omitempty"`
	SchemaVersion int       `json:"schema_version,omitempty"`
	Sessions      []Session `json:"sessions,omitempty"`
	// Changes counts audit operations of the project. They have no session and
	// cover the whole history of the database.
	Changes map[string]int `json:"changes,omitempty"`
}

// Session is one harness session known to AI-Memory.
type Session struct {
	SourceSessionID  string   `json:"source_session_id"`
	Agent            string   `json:"agent"`
	MemoryToolIDs    []string `json:"memory_tool_ids,omitempty"` // equal to the transcript tool_use ids
	HandoffsAccepted int      `json:"handoffs_accepted"`
	PreCompactHooks  int      `json:"pre_compact_hooks"`
}

// ReadStore reads the database of the repository at repoPath. It never fails:
// any problem is reported as unavailable, so that collection is not blocked.
func ReadStore(ctx context.Context, dbPath, repoPath string) Report {
	off := func(reason string) Report { return Report{Status: Unavailable, Reason: reason} }
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return off("invalid database path")
	}
	if _, err := os.Stat(abs); errors.Is(err, fs.ErrNotExist) {
		return off("database not found")
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: url.Values{
		"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(2000)"}}.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return off("database cannot be opened")
	}
	defer db.Close()
	r, err := read(ctx, db, filepath.Clean(repoPath))
	if errors.Is(err, sql.ErrNoRows) {
		return off("repository is not a project of this database")
	}
	if err != nil {
		return off("database unreadable or schema not supported")
	}
	return r
}

func read(ctx context.Context, db *sql.DB, repo string) (Report, error) {
	r := Report{Status: OK, Changes: map[string]int{}}
	var project []byte
	if err := db.QueryRowContext(ctx, `SELECT id FROM projects WHERE repo_path=?`, repo).Scan(&project); err != nil {
		return r, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM refinery_schema_history`).Scan(&r.SchemaVersion); err != nil {
		return r, err
	}
	sessions := map[string]*Session{}
	each := func(query string, f func(*sql.Rows) error) error {
		rows, err := db.QueryContext(ctx, query, project)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := f(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := each(`SELECT id, agent_kind FROM sessions WHERE project_id=?`, func(rows *sql.Rows) error {
		var id []byte
		var s Session
		if err := rows.Scan(&id, &s.Agent); err != nil {
			return err
		}
		s.SourceSessionID = uuid(id)
		sessions[s.SourceSessionID] = &s
		return nil
	})
	if err != nil {
		return r, err
	}
	// count runs a query returning (session id, text or count) per row.
	perSession := func(query string, f func(*Session, string, int)) error {
		return each(query, func(rows *sql.Rows) error {
			var id []byte
			var text string
			var n int
			if err := rows.Scan(&id, &text, &n); err != nil {
				return err
			}
			if s := sessions[uuid(id)]; s != nil {
				f(s, text, n)
			}
			return nil
		})
	}
	if err := errors.Join(
		perSession(`SELECT DISTINCT t.session_id, t.tool_id, 0 FROM token_call_tools t JOIN sessions s ON s.id=t.session_id
			WHERE s.project_id=? AND t.tool_name LIKE 'mcp\_\_ai-memory\_\_%' ESCAPE '\' ORDER BY t.tool_id`,
			func(s *Session, id string, _ int) { s.MemoryToolIDs = append(s.MemoryToolIDs, id) }),
		perSession(`SELECT accepted_by_session, '', COUNT(*) FROM handoffs WHERE project_id=? AND accepted_by_session IS NOT NULL GROUP BY 1`,
			func(s *Session, _ string, n int) { s.HandoffsAccepted = n }),
		perSession(`SELECT session_id, '', COUNT(*) FROM observations WHERE project_id=? AND kind='pre-compact' GROUP BY 1`,
			func(s *Session, _ string, n int) { s.PreCompactHooks = n }),
		each(`SELECT op, COUNT(*) FROM audit_log WHERE project_id=? GROUP BY op`, func(rows *sql.Rows) error {
			var op string
			var n int
			err := rows.Scan(&op, &n)
			r.Changes[op] = n
			return err
		}),
	); err != nil {
		return r, err
	}
	for _, s := range sessions {
		r.Sessions = append(r.Sessions, *s)
	}
	slices.SortFunc(r.Sessions, func(a, b Session) int { return strings.Compare(a.SourceSessionID, b.SourceSessionID) })
	return r, nil
}

// uuid renders a 16 byte id as the harness writes it.
func uuid(b []byte) string {
	if len(b) != 16 {
		return hex.EncodeToString(b)
	}
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Injection is context added by an AI-Memory hook. Only its size and hash are
// kept. Bytes are not tokens.
type Injection struct {
	SourceSessionID string    `json:"source_session_id"`
	NativeID        string    `json:"native_id"`
	Timestamp       time.Time `json:"ts,omitzero"`
	HookEvent       string    `json:"hook_event"`
	Bytes           int       `json:"bytes"`
	SHA256          string    `json:"sha256"`
}

const maxLine = 16 << 20

// ScanInjections reads a claude transcript. Only records whose cwd is inside
// root count. skipped counts unreadable or oversized lines.
func ScanInjections(r io.Reader, root string) (out []Injection, skipped int, err error) {
	br := bufio.NewReader(r)
	out = []Injection{} // empty means scanned; nil means not collected
	seen := map[string]bool{}
	var line []byte
	long := false
	for {
		part, err := br.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			long, line = true, line[:0]
		}
		if !long {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return out, skipped, err
		}
		if long {
			skipped++
		} else if len(bytes.TrimSpace(line)) > 0 {
			if in, ok, bad := injection(line, root); bad {
				skipped++
			} else if ok && !seen[in.NativeID] {
				seen[in.NativeID] = true
				out = append(out, in)
			}
		}
		if err != nil {
			return out, skipped, nil
		}
		line, long = line[:0], false
	}
}

func injection(line []byte, root string) (in Injection, ok, bad bool) {
	var r struct {
		UUID       string    `json:"uuid"`
		SessionID  string    `json:"sessionId"`
		CWD        string    `json:"cwd"`
		Timestamp  time.Time `json:"timestamp"`
		Attachment *struct {
			Type      string          `json:"type"`
			HookEvent string          `json:"hookEvent"`
			Content   json.RawMessage `json:"content"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &r) != nil {
		return in, false, true
	}
	a := r.Attachment
	if a == nil || a.Type != "hook_additional_context" || r.UUID == "" {
		return in, false, false
	}
	if rel, err := filepath.Rel(root, r.CWD); err != nil || !filepath.IsLocal(rel) {
		return in, false, false
	}
	var text string
	var list []string
	if json.Unmarshal(a.Content, &list) == nil {
		text = strings.Join(list, "")
	} else if json.Unmarshal(a.Content, &text) != nil {
		return in, false, true
	}
	if !strings.Contains(text, "ai-memory") { // another hook's context
		return in, false, false
	}
	sum := sha256.Sum256([]byte(text))
	return Injection{SourceSessionID: r.SessionID, NativeID: r.UUID, Timestamp: r.Timestamp.UTC(),
		HookEvent: a.HookEvent, Bytes: len(text), SHA256: hex.EncodeToString(sum[:])}, true, false
}
