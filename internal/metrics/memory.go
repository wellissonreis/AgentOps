package metrics

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"agentops/internal/config"
	"agentops/internal/store"
)

// FromRecords selects from the records of a memory store (already ordered) what
// Load selects from the database.
func FromRecords(records []store.Record, f Filter) (*Dataset, error) {
	if f.Location == nil {
		f.Location = time.UTC
	}
	ds := &Dataset{Filter: f}
	sources := f.SelectedSources()
	ds.Rows = make([]Row, 0, len(records))
	for i := range records {
		e := &records[i]
		if e.Project != f.Project || !slices.Contains(sources, config.Source{Provider: e.Provider, Account: e.Account}) ||
			(f.Session != "" && (e.SessionID == "" || (f.Session != e.SessionID && f.Session != e.SourceSessionID))) {
			continue
		}
		if f.Window.Bounded() {
			if e.Timestamp == "" {
				ds.UndatedExcluded++
				continue
			}
			// storedLayout is fixed width: text order is time order.
			if (!f.Window.From.IsZero() && e.Timestamp < f.Window.From.UTC().Format(storedLayout)) ||
				(!f.Window.To.IsZero() && e.Timestamp >= f.Window.To.UTC().Format(storedLayout)) {
				continue
			}
		}
		r := Row{EventID: e.EventID, Timestamp: e.Timestamp, IngestedAt: e.IngestedAt, Kind: e.Kind, Status: e.Status,
			Quality: e.Quality, Source: e.Source, SourceVersion: e.SourceVersion, Provider: e.Provider, Account: e.Account,
			SessionID: e.SessionID, SourceSessionID: e.SourceSessionID, TaskID: e.TaskID, AttemptID: e.AttemptID,
			CorrelationID: e.CorrelationID, ParentID: e.ParentID, Agent: e.Agent, Model: e.Model,
			ReasoningEffort: e.ReasoningEffort, Usage: e.Usage}
		if m, ok := flatObject(e.Metadata); ok {
			r.Metadata = m
		} else if e.Metadata != "" {
			if err := json.Unmarshal([]byte(e.Metadata), &r.Metadata); err != nil {
				return nil, fmt.Errorf("event %s: metadata: %w", e.EventID, err)
			}
		}
		var size *int64
		if e.Content != nil {
			r.ContentRef = e.EventID
			n := int64(e.Content.OriginalSize)
			size = &n
		}
		r.observe(size)
		ds.Rows = append(ds.Rows, r)
	}
	return ds, nil
}
