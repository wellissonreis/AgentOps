// Package metrics selects events and aggregates tokens, tool calls, observed
// sizes and coverage. Unavailable values stay nil, never zero.
package metrics

import (
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

// storedLayout matches the timestamps written by the store.
const storedLayout = "2006-01-02T15:04:05.000000000Z"

// Filter selects events of one project. Sources is the allowlist: data of any
// other provider/account is never read. Session matches the internal or the
// source session id.
type Filter struct {
	Project                    string
	Sources                    []config.Source
	Provider, Account, Session string
	Window                     Window
	Location                   *time.Location // nil means UTC
}

// SelectedSources applies the provider/account filters to the allowlist.
func (f Filter) SelectedSources() []config.Source {
	var out []config.Source
	for _, s := range f.Sources {
		if (f.Provider == "" || f.Provider == s.Provider) && (f.Account == "" || f.Account == s.Account) {
			out = append(out, s)
		}
	}
	return out
}

// Row is one event without its content text.
type Row struct {
	EventID         string         `json:"event_id"`
	Timestamp       string         `json:"ts,omitempty"` // empty means not observed
	IngestedAt      string         `json:"ingested_at"`
	Kind            string         `json:"kind"`
	Status          string         `json:"status,omitempty"`
	Quality         string         `json:"quality"`
	Source          string         `json:"source"`
	SourceVersion   string         `json:"source_version,omitempty"`
	Provider        string         `json:"provider"`
	Account         string         `json:"account"`
	SessionID       string         `json:"session_id,omitempty"`
	SourceSessionID string         `json:"source_session_id,omitempty"`
	TaskID          string         `json:"task_id,omitempty"`
	AttemptID       string         `json:"attempt_id,omitempty"`
	CorrelationID   string         `json:"correlation_id,omitempty"`
	ParentID        string         `json:"parent_id,omitempty"`
	Agent           string         `json:"agent,omitempty"`
	Model           string         `json:"model,omitempty"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
	ContentRef      string         `json:"content_ref,omitempty"`
	ObservedBytes   *int64         `json:"observed_bytes,omitempty"`
	Usage           *store.Usage   `json:"usage,omitempty"`
	// Derived by correlation (see AnalyzeTasks); never stored.
	AttributedTask    string `json:"attributed_task,omitempty"`
	AttributedAttempt string `json:"attributed_attempt,omitempty"`
	Attribution       string `json:"attribution,omitempty"`
}

// Dataset is a selection ordered by time and event id, undated events last.
type Dataset struct {
	Filter          Filter
	Rows            []Row
	UndatedExcluded int // matched everything but a bounded period
}

// observe sets the observed size: that of the stored content or, without it,
// the one reported in the metadata.
func (r *Row) observe(size *int64) {
	r.ObservedBytes = size
	for _, key := range []string{"agentops_content_bytes", "bytes", "output_bytes", "content_bytes"} {
		if v, ok := r.Metadata[key].(float64); ok && r.ObservedBytes == nil {
			n := int64(v)
			r.ObservedBytes = &n
		}
	}
}
