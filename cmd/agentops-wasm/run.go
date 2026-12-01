// Command agentops-wasm is the portable core for the static web page: the same
// parsers, privacy rules and metrics as the local binary, with the allowlist
// and the events kept in memory. It reads files and sends nothing.
//
// Build with GOOS=js GOARCH=wasm. The host provides globalThis.fs and calls
// agentopsRun(requestJSON, done[, progress]), where done receives (error,
// responseJSON) and the optional progress receives a Progress as JSON, at most
// about every 200 ms and at the start and end of each source.
//
// So that a later visit reads only what changed, the host may keep the state:
// agentopsSaveState(done) gives (error, Uint8Array), or a null state when
// nothing changed since the last save or load; agentopsLoadState(bytes, done)
// hands it back before the next agentopsRun. A state saved under another
// allowlist or privacy setting is ignored. It holds the sanitized records, the
// read cursors, which include file paths, and the last reports.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"agentops/internal/config"
	"agentops/internal/ingest/claude"
	"agentops/internal/ingest/codex"
	"agentops/internal/metrics"
	"agentops/internal/store"
)

// Request is the allowlist and the selected source directories. A source with
// an empty directory is not read.
type Request struct {
	Projects      []config.Project `json:"projects"`
	Privacy       config.Privacy   `json:"privacy,omitzero"`
	ClaudeDir     string           `json:"claude_dir,omitempty"` // holds projects/
	ClaudeAccount string           `json:"claude_account,omitempty"`
	CodexHome     string           `json:"codex_home,omitempty"` // holds sessions/
	CodexAccount  string           `json:"codex_account,omitempty"`
	// IncludeEvents adds every stored event to the response.
	IncludeEvents bool `json:"include_events,omitempty"`
	// IncludeDetail adds the per-request and per-session metadata of everything stored.
	IncludeDetail bool `json:"include_detail,omitempty"`
}

// Response holds the counters of this run and the reports of everything stored.
// Errors are those of sources that failed; the others are still reported.
type Response struct {
	Claude  *claude.Summary           `json:"claude,omitempty"`
	Codex   *codex.Summary            `json:"codex,omitempty"`
	Errors  []string                  `json:"errors,omitempty"`
	Reports map[string]metrics.Report `json:"reports"` // by project slug
	Events  []store.Record            `json:"events,omitempty"`
	Detail  *Detail                   `json:"detail,omitempty"`
}

// session keeps the store between runs, so that reading again does not
// duplicate. Another allowlist or privacy setting starts an empty store.
type session struct {
	key    string
	cfg    *config.Config
	st     *store.Memory
	saved  uint64 // store version already held by the host
	loaded []byte // saved state waiting for the request that tells its allowlist

	reports   map[string]metrics.Report // of the store at version reportsAt
	detail    *Detail                   // computed with the reports
	reportsAt uint64

	dirs map[string]string // working directory by sessionKey
}

// savedReports spares an unchanged reimport the aggregation, the larger part of
// its time. Version is that of the code that computed them. Dirs is always
// saved; a state without it is from an older layout and is not used.
type savedReports struct {
	Version string                    `json:"version,omitempty"`
	Reports map[string]metrics.Report `json:"reports,omitempty"`
	Detail  *Detail                   `json:"detail,omitempty"`
	Dirs    map[string]string         `json:"dirs"`
}

// load keeps a saved state for the next run, which replaces what is in memory.
func (s *session) load(state []byte) error {
	if _, _, _, ok := splitState(state); !ok {
		return errors.New("invalid state")
	}
	s.loaded, s.st = state, nil
	return nil
}

// save returns the state to keep, or nil when the host already has it.
func (s *session) save() ([]byte, error) {
	if s.st == nil || s.st.Version() == s.saved {
		return nil, nil
	}
	data, err := s.st.MarshalBinary()
	if err != nil {
		return nil, err
	}
	kept := savedReports{Dirs: s.dirs}
	if s.reports != nil && s.reportsAt == s.st.Version() {
		kept.Version, kept.Reports, kept.Detail = derivedVersion(), s.reports, s.detail
	}
	reports, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	s.saved = s.st.Version()
	return append(appendBlock(appendBlock(nil, []byte(s.key)), reports), data...), nil
}

func appendBlock(b, block []byte) []byte {
	return append(binary.AppendUvarint(b, uint64(len(block))), block...)
}

func cutBlock(b []byte) (block, rest []byte, ok bool) {
	n, size := binary.Uvarint(b)
	if size <= 0 || n > uint64(len(b)-size) {
		return nil, nil, false
	}
	return b[size : size+int(n)], b[size+int(n):], true
}

// splitState separates the allowlist a state was saved under, its reports and
// its store.
func splitState(state []byte) (key string, reports, data []byte, ok bool) {
	k, rest, ok := cutBlock(state)
	if !ok {
		return "", nil, nil, false
	}
	reports, data, ok = cutBlock(rest)
	return string(k), reports, data, ok
}

func (s *session) open(req Request) error {
	b, err := json.Marshal(config.Config{Projects: req.Projects, Privacy: req.Privacy})
	if err != nil {
		return err
	}
	if s.st != nil && s.key == string(b) {
		return nil
	}
	cfg, err := config.New(config.Config{Projects: req.Projects, Privacy: req.Privacy})
	if err != nil {
		return err
	}
	st, err := store.NewMemory(cfg)
	if err != nil {
		return err
	}
	s.key, s.cfg, s.st, s.saved = string(b), cfg, st, 0
	s.reports, s.detail, s.reportsAt = nil, nil, 0
	s.dirs = map[string]string{}
	key, reports, data, ok := splitState(s.loaded)
	s.loaded = nil
	// A damaged state, or one from another layout, leaves the store empty:
	// everything is then read again.
	var kept savedReports
	if ok && key == s.key && json.Unmarshal(reports, &kept) == nil && kept.Dirs != nil && st.UnmarshalBinary(data) == nil {
		s.dirs = kept.Dirs
		if kept.Version != "" && kept.Version == derivedVersion() && kept.Detail != nil {
			s.reports, s.detail = kept.Reports, kept.Detail
		}
	}
	return nil
}

// run imports and reports. progress is optional and does not change the result.
func (s *session) run(ctx context.Context, req Request, progress func(Progress)) (Response, error) {
	var res Response
	if req.ClaudeDir == "" && req.CodexHome == "" {
		return res, errors.New("no source directory selected")
	}
	if err := s.open(req); err != nil {
		return res, err
	}
	var sink store.Sink = &dirSink{s.st, s.dirs}
	var t *tracker
	if progress != nil {
		t = newTracker(sink, s.cfg, req, progress)
		sink = t
	}
	fail := func(provider string, err error) {
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", provider, err))
		}
	}
	if req.ClaudeDir != "" {
		if t != nil {
			t.start(claude.Provider)
		}
		sum, err := claude.Import(ctx, sink, s.cfg, claude.Source{ConfigDir: req.ClaudeDir, Account: req.ClaudeAccount})
		if t != nil {
			t.done()
		}
		res.Claude = &sum
		fail(claude.Provider, err)
	}
	if req.CodexHome != "" {
		if t != nil {
			t.start("codex")
		}
		sum, err := codex.Import(ctx, sink, codex.Options{Home: req.CodexHome, Account: req.CodexAccount, Authorizer: s.cfg})
		if t != nil {
			t.done()
		}
		res.Codex = &sum
		fail("codex", err)
	}
	if t != nil {
		t.report()
	}
	var records []store.Record
	if version := s.st.Version(); s.reports == nil || s.reportsAt != version {
		records = s.st.Records()
		reports, detail := map[string]metrics.Report{}, newDetail(s.dirs)
		for _, p := range s.cfg.Projects {
			ds, err := metrics.FromRecords(records, metrics.Filter{Project: p.Slug, Sources: p.Sources})
			if err != nil {
				return res, err
			}
			reports[p.Slug] = metrics.Aggregate(ds)
			detail.add(ds)
		}
		s.reports, s.detail, s.reportsAt = reports, &detail.Detail, version
	}
	res.Reports = s.reports
	if req.IncludeDetail {
		res.Detail = s.detail
	}
	if req.IncludeEvents {
		if records == nil {
			records = s.st.Records()
		}
		res.Events = records
	}
	return res, nil
}
