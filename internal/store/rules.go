package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"agentops/internal/config"
	"agentops/internal/privacy"
)

// rules decides what may be persisted, whatever the backend.
type rules struct {
	authz  Authorizer
	san    *privacy.Sanitizer
	limits config.Privacy
}

func newRules(authz Authorizer) (rules, error) {
	// Limits come from the configuration when the Authorizer provides them.
	limits := config.Privacy{}.WithDefaults()
	if p, ok := authz.(interface{ PrivacySettings() config.Privacy }); ok {
		limits = p.PrivacySettings()
	}
	san, err := privacy.New(limits.Patterns)
	if err != nil {
		return rules{}, err
	}
	return rules{authz: authz, san: san, limits: limits}, nil
}

// admitted is an authorized, validated and sanitized event.
type admitted struct {
	e         Event // a copy: the caller's event is never modified
	project   config.Project
	ts        any // normalized timestamp or nil
	metadata  map[string]any
	id        string
	sessionID string // empty without a source session
	quality   string
}

func (s *rules) admit(ev Event) (*admitted, error) {
	a := &admitted{e: ev}
	e := &a.e
	// Authorization comes first: nothing is derived from an unauthorized event.
	p, err := s.authz.Authorize(e.CWD, e.Provider, e.Account)
	if err != nil {
		return nil, err
	}
	if e.Project != "" && e.Project != p.Slug {
		return nil, invalid("declared project does not match cwd")
	}
	if a.ts, err = validate(e); err != nil {
		return nil, err
	}
	if a.metadata, err = s.sanitize(e); err != nil {
		return nil, err
	}
	a.project = p
	a.id = EventID(e.Source, e.Account, e.NativeID)
	if e.SourceSessionID != "" {
		a.sessionID = hash("session", p.Slug, e.Provider, e.Account, e.SourceSessionID)
	}
	if a.quality = e.Quality; a.quality == "" {
		a.quality = "unknown"
	}
	return a, nil
}

// content returns what may be stored of the content of a new event, or nil.
// When nothing may, the reason goes to the metadata and withheld is true.
// stored returns the content bytes already kept.
func (s *rules) content(a *admitted, stored func() (int64, error)) (kept *privacy.Result, withheld bool, err error) {
	if a.e.Content == nil {
		return nil, false, nil
	}
	r, reason := s.sanitizeContent(a.project, &a.e)
	if reason == "" {
		n, err := stored()
		if err != nil {
			return nil, false, err
		}
		if n+int64(len(r.Text)) > s.limits.MaxStoredContentBytes {
			reason = "storage_limit"
		}
	}
	if reason != "" {
		a.metadata[metaWithheld] = reason
		a.metadata[metaBytes] = len(a.e.Content.Text)
		return nil, true, nil
	}
	return &r, false, nil
}

// encodedMetadata returns the stored JSON, empty when there is no metadata.
func (a *admitted) encodedMetadata() (string, error) {
	if a.e.PayloadMetadata == nil && len(a.metadata) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(a.metadata)
	return string(raw), err
}

// Persistable reports whether none of the values looks like a secret, so that
// they may be kept in a cursor state as they are.
func (s *rules) Persistable(values ...string) bool {
	return !slices.ContainsFunc(values, s.san.HasSecret)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidEvent}, args...)...)
}

// validate checks the event and returns the normalized timestamp. Messages
// never echo field values.
func validate(e *Event) (ts any, err error) {
	if e.Source == "" || e.NativeID == "" {
		return nil, invalid("source and native_id are required")
	}
	if !KnownKind(e.Kind) {
		return nil, invalid("unknown kind")
	}
	if e.Quality != "" && !slices.Contains(qualities, e.Quality) {
		return nil, invalid("unknown quality")
	}
	for _, v := range []string{e.Source, e.SourceVersion, e.SourceSessionID, e.NativeID, e.TaskID, e.AttemptID,
		e.CorrelationID, e.ParentID, e.Agent, e.Model, e.ReasoningEffort, e.Status} {
		if len(v) > maxFieldBytes {
			return nil, invalid("field longer than %d bytes", maxFieldBytes)
		}
	}
	if e.Timestamp != nil {
		t, err := time.Parse(time.RFC3339Nano, *e.Timestamp)
		if err != nil || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
			return nil, invalid("timestamp is not RFC 3339")
		}
		ts = t.UTC().Format(timeLayout)
	}
	if e.PayloadMetadata != nil {
		for k, v := range e.PayloadMetadata {
			switch x := v.(type) {
			case nil, bool, float64, int, int64, json.Number:
			case string:
				if len(x) > maxFieldBytes {
					return nil, invalid("metadata string too long")
				}
			default:
				return nil, invalid("metadata must be flat scalars")
			}
			if len(k) > maxFieldBytes {
				return nil, invalid("metadata key too long")
			}
		}
		if raw, err := json.Marshal(e.PayloadMetadata); err != nil || len(raw) > maxMetadataBytes {
			return nil, invalid("metadata too large or not encodable")
		}
	}
	if u := e.Usage; u != nil {
		if e.Kind != "usage.reported" {
			return nil, invalid("usage is only allowed on usage.reported")
		}
		if u.RawSemantics == "" || len(u.RawSemantics) > maxFieldBytes ||
			(u.SampleKind != "delta" && u.SampleKind != "cumulative") || !slices.Contains(qualities, u.Quality) {
			return nil, invalid("usage needs raw_semantics, sample_kind and quality")
		}
		for _, n := range []*int64{u.InputTotal, u.InputUncached, u.CacheRead, u.CacheWrite, u.OutputTotal, u.ReasoningOutput} {
			if n != nil && *n < 0 {
				return nil, invalid("negative token count")
			}
		}
	}
	return ts, nil
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// sanitize rewrites the event copy so that no later statement sees a raw value.
// Identifiers that look like secrets reject the event: rewriting them would
// break deduplication and hashing them would keep a guessable trace.
func (s *rules) sanitize(e *Event) (map[string]any, error) {
	for _, id := range []string{e.Source, e.SourceVersion, e.SourceSessionID, e.NativeID,
		e.TaskID, e.AttemptID, e.CorrelationID, e.ParentID} {
		if s.san.HasSecret(id) {
			return nil, invalid("identifier looks like a secret")
		}
	}
	for _, f := range []*string{&e.Agent, &e.Model, &e.ReasoningEffort, &e.Status} {
		*f = s.san.String(*f)
	}
	if e.Usage != nil {
		u := *e.Usage
		u.RawSemantics = s.san.String(u.RawSemantics)
		e.Usage = &u
	}
	meta := map[string]any{}
	for k, v := range e.PayloadMetadata {
		meta[s.san.String(k)] = s.san.Field(k, v)
	}
	return meta, nil
}

// sanitizeContent returns the storable form of the content, or the reason why
// none of it may be stored.
func (s *rules) sanitizeContent(p config.Project, e *Event) (privacy.Result, string) {
	var none privacy.Result
	if p.ContentPolicy != config.PolicyContent {
		return none, "policy"
	}
	if path := e.Content.Path; path != "" {
		if privacy.SensitivePath(path) {
			return none, "auth_file"
		}
		if !filepath.IsAbs(path) {
			path = e.CWD + string(filepath.Separator) + path // not Join: ".." must be rejected
		}
		resolved, err := config.Canonical(path)
		if err != nil || !p.Contains(resolved) {
			return none, "outside_root"
		}
		if privacy.SensitivePath(resolved) { // symlink to an auth file
			return none, "auth_file"
		}
	}
	r, err := s.san.Sanitize(e.Content.Text, s.limits.MaxContentBytes)
	if err != nil {
		return none, "blocked"
	}
	return r, ""
}
