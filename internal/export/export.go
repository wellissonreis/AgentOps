// Package export writes versioned diagnostic ZIP packages. Compact packages
// hold metadata and aggregations only; forensic ones add sanitized content and
// require the confirmation token of a preview. Nothing is ever transmitted.
package export

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentops/internal/collect/memory"
	"agentops/internal/config"
	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
	"agentops/internal/privacy"
)

const (
	schemaName    = "agentops-export"
	schemaVersion = 2
)

// ErrUnconfirmed means a forensic export lacks the token of its preview.
var ErrUnconfirmed = errors.New("forensic export needs the confirmation token of the current preview")

// Limits bound each package. Zero means the default.
type Limits struct {
	MaxEvents       int   `json:"max_records_per_jsonl"`
	MaxBytes        int64 `json:"max_bytes_per_jsonl"` // uncompressed
	MaxContentBytes int   `json:"max_bytes_per_content"`
}

func (l Limits) withDefaults() Limits {
	if l.MaxEvents <= 0 {
		l.MaxEvents = 500_000
	}
	if l.MaxBytes <= 0 {
		l.MaxBytes = 256 << 20
	}
	if l.MaxContentBytes <= 0 {
		l.MaxContentBytes = 64 << 10
	}
	return l
}

// Options selects what to export.
type Options struct {
	Config                              *config.Config
	DB                                  *sql.DB
	Project, Provider, Account, Session string
	PeriodLabel                         string
	Window                              metrics.Window
	Location                            *time.Location
	Forensic                            bool
	Confirm                             string
	Split                               string // "", "day" or "session"
	OutDir                              string
	Limits                              Limits
	Now                                 time.Time
	Version                             string
	// Memory and Injections are optional AI-Memory evidence collected by the
	// caller from sources the user opted into; nil means not collected.
	Memory     *memory.Report
	Injections []memory.Injection
}

// Preview summarizes what a package would hold, without writing anything.
type Preview struct {
	Token          string
	Packages       []string // file names
	Events         int
	Sessions       int
	Contents       int
	ContentBytes   int64
	RedactionFlags map[string]int // contents carrying each flag
	Withheld       map[string]int
	First, Last    string
	Tasks          int // instrumented tasks
	Instructions   int // instruction file snapshots
	Injections     int // AI-Memory hook injections (size and hash only)
}

// Result is one written package.
type Result struct {
	Path     string
	Size     int64
	Manifest Manifest
}

// File describes one packaged file.
type File struct {
	Name    string `json:"name"`
	Bytes   int64  `json:"bytes"`
	Records int    `json:"records,omitempty"` // JSONL lines
	SHA256  string `json:"sha256"`
}

// Unavailable names data that the package does not hold and why.
type Unavailable struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Manifest describes a package. It is not covered by its own checksums.
type Manifest struct {
	Schema        string    `json:"schema"`
	SchemaVersion int       `json:"schema_version"`
	ToolVersion   string    `json:"tool_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	Mode          string    `json:"mode"`
	Filters       struct {
		Project  string `json:"project"`
		Provider string `json:"provider,omitempty"`
		Account  string `json:"account,omitempty"`
		Session  string `json:"session,omitempty"`
		Segment  string `json:"segment,omitempty"`
	} `json:"filters"`
	Period struct {
		Label      string `json:"label"`
		From       string `json:"from_utc,omitempty"`
		To         string `json:"to_utc_exclusive,omitempty"`
		Timezone   string `json:"timezone"`
		FirstEvent string `json:"first_event_utc,omitempty"`
		LastEvent  string `json:"last_event_utc,omitempty"`
	} `json:"period"`
	Coverage       []metrics.Coverage `json:"coverage"`
	Events         int                `json:"events_selected"`
	Sessions       int                `json:"sessions_selected"`
	Limits         Limits             `json:"limits"`
	Omitted        map[string]int     `json:"omitted_records"`
	RedactionFlags map[string]int     `json:"content_redaction_flags,omitempty"`
	Files          []File             `json:"files"`
	Unavailable    []Unavailable      `json:"unavailable"`
}

type segment struct {
	name    string // empty when not split
	file    string
	ds      *metrics.Dataset
	tasks   metrics.TaskReport
	context ctxdiag.Diagnosis
}

type plan struct {
	opts     Options
	project  config.Project
	san      *privacy.Sanitizer
	segments []segment
	preview  Preview

	history      []metrics.Row // all periods, for correlation
	context      []ctxdiag.Event
	injections   []memory.Injection
	instructions []snapshot
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func prepare(ctx context.Context, tx *sql.Tx, o Options) (*plan, error) {
	if o.Config == nil || o.DB == nil {
		return nil, errors.New("export: config and database are required")
	}
	i := slices.IndexFunc(o.Config.Projects, func(p config.Project) bool { return p.Slug == o.Project })
	if i < 0 {
		return nil, fmt.Errorf("%w: project %q is not configured", config.ErrUnauthorized, o.Project)
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	o.Limits = o.Limits.withDefaults()
	p := &plan{opts: o, project: o.Config.Projects[i]}
	// The policy is checked again: content stored under an earlier opt-in does
	// not leave after the project returns to metadata.
	if o.Forensic && p.project.ContentPolicy != config.PolicyContent {
		return nil, fmt.Errorf("forensic export needs content_policy %q for project %s", config.PolicyContent, o.Project)
	}
	var err error
	if p.san, err = privacy.New(o.Config.PrivacySettings().Patterns); err != nil {
		return nil, err
	}
	filter := metrics.Filter{Project: o.Project, Sources: p.project.Sources, Provider: o.Provider,
		Account: o.Account, Session: o.Session, Window: o.Window, Location: o.Location}
	ds, err := metrics.Load(ctx, tx, filter)
	if err != nil {
		return nil, err
	}
	for i := range ds.Rows {
		p.scrub(&ds.Rows[i])
	}
	if err := p.analyze(ctx, tx, filter, ds); err != nil {
		return nil, err
	}
	if o.Forensic {
		if p.instructions, err = p.snapshots(); err != nil {
			return nil, err
		}
	}

	switch o.Split {
	case "":
		p.segments = []segment{{ds: ds}}
	case "day", "session":
		parts := map[string][]metrics.Row{}
		for _, r := range ds.Rows {
			key := r.SessionID
			if o.Split == "day" {
				key = metrics.Day(r.Timestamp, o.Location)
			}
			if key == "" {
				key = "unknown"
			}
			parts[key] = append(parts[key], r)
		}
		for _, key := range slices.Sorted(maps.Keys(parts)) {
			part := *ds
			part.Rows = parts[key]
			p.segments = append(p.segments, segment{name: key, ds: &part})
		}
		if len(p.segments) == 0 {
			p.segments = []segment{{ds: ds}}
		}
	default:
		return nil, fmt.Errorf("unknown split %q (day, session)", o.Split)
	}

	mode := mode(o.Forensic)
	label := unsafeName.ReplaceAllString(o.PeriodLabel, "-")
	stamp := o.Now.UTC().Format("20060102T150405Z")
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q %q %q %q %v %v %+v\n", o.Project, o.Provider, o.Account, o.Session, o.Split,
		o.Location, mode, o.Window.From.UTC(), o.Window.To.UTC(), o.Limits)
	pv := &p.preview
	pv.RedactionFlags, pv.Withheld = map[string]int{}, map[string]int{}
	sessions := map[string]bool{}
	for i := range p.segments {
		s := &p.segments[i]
		suffix := ""
		if s.name != "" {
			suffix = "-" + o.Split + "-" + s.name[:min(len(s.name), 16)]
		}
		s.file = fmt.Sprintf("agentops-%s-%s-%s%s-%s.zip", o.Project, mode, label, suffix, stamp)
		pv.Packages = append(pv.Packages, s.file)
		for _, r := range s.ds.Rows {
			pv.Events++
			if r.SessionID != "" {
				sessions[r.SessionID] = true
			}
			if r.Timestamp != "" {
				if pv.First == "" || r.Timestamp < pv.First {
					pv.First = r.Timestamp
				}
				pv.Last = max(pv.Last, r.Timestamp)
			}
			fmt.Fprintln(h, r.EventID, r.ContentRef)
			if !o.Forensic {
				continue
			}
			if reason := withheld(r); reason != "" {
				pv.Withheld[reason]++
			}
			if r.ContentRef == "" {
				continue
			}
			var size int64
			var flags sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT length(CAST(text AS BLOB)), redaction_flags FROM contents WHERE id=?`,
				r.ContentRef).Scan(&size, &flags); err != nil {
				return nil, err
			}
			pv.Contents++
			pv.ContentBytes += size
			for _, f := range strings.Split(flags.String, ",") {
				if f != "" {
					pv.RedactionFlags[f]++
				}
			}
		}
	}
	pv.Sessions = len(sessions)
	// Analyses may include evidence outside the selection: the token covers it.
	tasks := map[string]bool{}
	for i := range p.segments {
		s := &p.segments[i]
		p.segmentAnalysis(s)
		for _, t := range s.tasks.Tasks {
			tasks[t.ID] = true
			for _, step := range t.Timeline {
				fmt.Fprintln(h, "task", step.EventID)
			}
			fmt.Fprintln(h, "tokens", t.ID, t.Tokens.Samples)
		}
	}
	pv.Tasks = len(tasks)
	if o.Forensic {
		pv.Instructions, pv.Injections = len(p.instructions), len(p.injections)
		for _, in := range p.instructions {
			fmt.Fprintln(h, "instructions", in.Name, in.SHA256)
		}
		for _, in := range p.injections {
			fmt.Fprintln(h, "injection", in.NativeID, in.SHA256)
		}
		if o.Memory != nil {
			fmt.Fprintln(h, "memory", o.Memory.Status)
		}
	}
	pv.Token = hex.EncodeToString(h.Sum(nil))[:16]
	return p, nil
}

// scrub applies the current redaction rules to every free field, so that data
// stored before a rule existed does not leave unchecked.
func (p *plan) scrub(r *metrics.Row) {
	for _, f := range []*string{&r.Agent, &r.Model, &r.ReasoningEffort, &r.Status} {
		*f = p.san.String(*f)
	}
	for _, f := range []*string{&r.SourceVersion, &r.SourceSessionID, &r.TaskID, &r.AttemptID, &r.CorrelationID, &r.ParentID} {
		if p.san.HasSecret(*f) {
			*f = "[REDACTED:identifier]"
		}
	}
	if r.Metadata != nil {
		clean := map[string]any{}
		for k, v := range r.Metadata {
			clean[p.san.String(k)] = p.san.Field(k, v)
		}
		r.Metadata = clean
	}
}

func mode(forensic bool) string {
	if forensic {
		return "forensic"
	}
	return "compact"
}

func withheld(r metrics.Row) string {
	for _, k := range []string{"agentops_content_withheld", "content_omitted"} {
		if v, ok := r.Metadata[k].(string); ok {
			return v
		}
	}
	return ""
}

// MakePreview reads the selection and returns its summary and token.
func MakePreview(ctx context.Context, o Options) (Preview, error) {
	tx, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return Preview{}, err
	}
	defer tx.Rollback()
	p, err := prepare(ctx, tx, o)
	if err != nil {
		return Preview{}, err
	}
	return p.preview, nil
}

// Write creates the packages (owner-only, never overwriting) from one
// consistent read of the database.
func Write(ctx context.Context, o Options) ([]Result, error) {
	if o.DB == nil {
		return nil, errors.New("export: database is required")
	}
	tx, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() // nothing is changed
	p, err := prepare(ctx, tx, o)
	if err != nil {
		return nil, err
	}
	if o.Forensic && o.Confirm != p.preview.Token {
		return nil, ErrUnconfirmed
	}
	if err := os.MkdirAll(o.OutDir, 0o700); err != nil {
		return nil, err
	}
	for _, s := range p.segments {
		if _, err := os.Lstat(filepath.Join(o.OutDir, s.file)); !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("package %s already exists", s.file)
		}
	}
	var out []Result
	for _, s := range p.segments {
		res, err := p.write(ctx, tx, s)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	return out, nil
}

func (p *plan) write(ctx context.Context, tx *sql.Tx, s segment) (Result, error) {
	var res Result
	tmp, err := os.CreateTemp(p.opts.OutDir, ".agentops-*.tmp") // mode 0600
	if err != nil {
		return res, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	w := &writer{zip: zip.NewWriter(tmp), now: p.opts.Now.UTC()}
	if res.Manifest, err = p.fill(ctx, tx, w, s); err != nil {
		return res, err
	}
	if err := w.zip.Close(); err != nil {
		return res, err
	}
	fi, err := tmp.Stat()
	if err != nil {
		return res, err
	}
	res.Size = fi.Size()
	if err := tmp.Close(); err != nil {
		return res, err
	}
	res.Path = filepath.Join(p.opts.OutDir, s.file)
	return res, os.Link(tmp.Name(), res.Path) // fails if it appeared meanwhile
}

// writer adds files to the ZIP and records their size and checksum.
type writer struct {
	zip   *zip.Writer
	now   time.Time
	files []File
}

type counter struct{ n int64 }

func (c *counter) Write(b []byte) (int, error) { c.n += int64(len(b)); return len(b), nil }

func (w *writer) add(name string, body func(io.Writer) (records int, err error)) error {
	f, err := w.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: w.now})
	if err != nil {
		return err
	}
	h, c := sha256.New(), &counter{}
	records, err := body(io.MultiWriter(f, h, c))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	w.files = append(w.files, File{Name: name, Bytes: c.n, Records: records, SHA256: hex.EncodeToString(h.Sum(nil))})
	return nil
}

func (w *writer) text(name, body string) error {
	return w.add(name, func(out io.Writer) (int, error) {
		_, err := io.WriteString(out, body)
		return 0, err
	})
}

func (w *writer) json(name string, v any) error {
	return w.add(name, func(out io.Writer) (int, error) {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return 0, enc.Encode(v)
	})
}

// jsonl streams one record per row until a limit is reached; the rest is
// counted in omitted. A nil record skips the row.
func (w *writer) jsonl(name string, rows []metrics.Row, l Limits, omitted map[string]int,
	record func(metrics.Row) (any, error)) error {
	return w.add(name, func(out io.Writer) (int, error) {
		var n int
		var size int64
		full := false
		for _, r := range rows {
			v, err := record(r)
			if err != nil {
				return n, err
			}
			if v == nil {
				continue
			}
			var line strings.Builder
			enc := json.NewEncoder(&line)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(v); err != nil {
				return n, err
			}
			// Once full, nothing later is added: the kept part is a prefix.
			if full = full || n >= l.MaxEvents || size+int64(line.Len()) > l.MaxBytes; full {
				omitted[name]++
				continue
			}
			if _, err := io.WriteString(out, line.String()); err != nil {
				return n, err
			}
			n++
			size += int64(line.Len())
		}
		return n, nil
	})
}

type content struct {
	Text          string   `json:"text"`
	OriginalBytes int      `json:"original_bytes"`
	OmittedBytes  int      `json:"omitted_bytes,omitempty"`
	Redactions    []string `json:"redactions,omitempty"`
	SHA256        string   `json:"sha256"`
}

type interaction struct {
	EventID       string   `json:"event_id"`
	Timestamp     string   `json:"ts,omitempty"`
	SessionID     string   `json:"session_id,omitempty"`
	Provider      string   `json:"provider"`
	Account       string   `json:"account"`
	Kind          string   `json:"kind"`
	Status        string   `json:"status,omitempty"`
	CorrelationID string   `json:"correlation_id,omitempty"`
	Agent         string   `json:"agent,omitempty"`
	Tool          any      `json:"tool,omitempty"`
	Level         any      `json:"level,omitempty"`
	Origin        any      `json:"origin,omitempty"`
	Content       *content `json:"content,omitempty"`
	Withheld      string   `json:"content_withheld,omitempty"`
}

func (p *plan) interaction(ctx context.Context, tx *sql.Tx, r metrics.Row, flags map[string]int) (any, error) {
	// Validations carry content only as the sanitized summary of a failure.
	if !strings.HasPrefix(r.Kind, "message.") && !strings.HasPrefix(r.Kind, "tool.") &&
		!(strings.HasPrefix(r.Kind, "validation.") && r.ContentRef != "") {
		return nil, nil
	}
	v := interaction{EventID: r.EventID, Timestamp: r.Timestamp, SessionID: r.SessionID, Provider: r.Provider,
		Account: r.Account, Kind: r.Kind, Status: r.Status, CorrelationID: r.CorrelationID, Agent: r.Agent,
		Tool: r.Metadata["tool"], Level: r.Metadata["level"], Origin: r.Metadata["origin"], Withheld: withheld(r)}
	if r.ContentRef == "" {
		return v, nil
	}
	var text, policy string
	var original, cut sql.NullInt64
	var stored sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT text, original_size, truncated, redaction_flags, policy FROM contents WHERE id=?`,
		r.ContentRef).Scan(&text, &original, &cut, &stored, &policy)
	if err != nil {
		return nil, err
	}
	if policy != config.PolicyContent {
		v.Withheld = "policy"
		return v, nil
	}
	clean, err := p.san.Sanitize(text, p.opts.Limits.MaxContentBytes)
	if errors.Is(err, privacy.ErrBlocked) {
		v.Withheld = "blocked"
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	all := clean.Flags
	if stored.String != "" {
		all = append(all, strings.Split(stored.String, ",")...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	for _, f := range all {
		flags[f]++
	}
	v.Content = &content{Text: clean.Text, OriginalBytes: int(original.Int64), OmittedBytes: int(cut.Int64) + clean.Omitted,
		Redactions: all, SHA256: clean.SHA256}
	return v, nil
}
