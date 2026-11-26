// Package collect polls the authorized source directories and runs the
// importers only when something in them changed.
//
// Polling only stats transcript files. Cursors, replay, partial lines,
// rotation and deduplication belong to the importers and the store.
package collect

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Snapshot describes the watched files without opening them.
type Snapshot struct {
	Signature string
	Files     int
	Bytes     int64
}

// Report counts one import run. Totals are increments and are accumulated;
// Coverage describes the latest run only.
type Report struct {
	Totals, Coverage map[string]int
}

// Source is one provider/account to follow.
type Source struct {
	Name   string
	Scan   func() (Snapshot, error)
	Import func(context.Context) (Report, error)
}

// SourceHealth is the state of one source: "pending", "ok" or "error".
type SourceHealth struct {
	Name        string         `json:"name"`
	State       string         `json:"state"`
	Files       int            `json:"files"`
	Bytes       int64          `json:"bytes"`
	Imports     int            `json:"imports"`
	Failures    int            `json:"consecutive_failures"`
	Errors      int            `json:"errors"`
	LastError   string         `json:"last_error,omitempty"`
	LastSuccess time.Time      `json:"last_success,omitzero"`
	NextRetry   time.Time      `json:"next_retry,omitzero"`
	LagSeconds  float64        `json:"lag_seconds"` // age of the oldest change not yet imported
	Totals      map[string]int `json:"totals,omitempty"`
	Coverage    map[string]int `json:"coverage,omitempty"`
}

// Health is the collector state since it started. Counters are not persisted.
type Health struct {
	State           string         `json:"state"` // "running" or "stopped"
	PID             int            `json:"pid"`
	Started         time.Time      `json:"started"`
	Updated         time.Time      `json:"updated"`
	IntervalSeconds float64        `json:"interval_seconds"`
	CPUSeconds      float64        `json:"cpu_seconds"`
	MaxRSSKiB       int64          `json:"max_rss_kib"`
	Sources         []SourceHealth `json:"sources"`
}

// Options configures the loop. Zero values mean the defaults.
type Options struct {
	Interval   time.Duration // default 5s
	MaxBackoff time.Duration // default 5m
	HealthPath string        // empty: no health file
	Now        func() time.Time
	OnPoll     func(Health)
}

type state struct {
	src      Source
	imported string    // signature covered by the last successful import
	pending  time.Time // first time an unimported change was seen
	health   SourceHealth
}

// Collector is not safe for concurrent use.
type Collector struct {
	o       Options
	sources []*state
	started time.Time
	status  string
}

// New creates a collector. The first poll always imports every source.
func New(sources []Source, o Options) *Collector {
	if o.Interval <= 0 {
		o.Interval = 5 * time.Second
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = 5 * time.Minute
	}
	o.MaxBackoff = max(o.MaxBackoff, o.Interval)
	if o.Now == nil {
		o.Now = time.Now
	}
	c := &Collector{o: o, started: o.Now().UTC(), status: "running"}
	for _, s := range sources {
		c.sources = append(c.sources, &state{src: s,
			health: SourceHealth{Name: s.Name, State: "pending", Totals: map[string]int{}}})
	}
	return c
}

// Poll checks every source once. A failing source does not affect the others.
func (c *Collector) Poll(ctx context.Context) Health {
	for _, s := range c.sources {
		if ctx.Err() != nil {
			break
		}
		c.poll(ctx, s)
	}
	return c.Health()
}

func (c *Collector) poll(ctx context.Context, s *state) {
	h, now := &s.health, c.o.Now().UTC()
	if now.Before(h.NextRetry) {
		return
	}
	snap, err := s.src.Scan()
	if err != nil {
		c.fail(s, now, err)
		return
	}
	h.Files, h.Bytes = snap.Files, snap.Bytes
	// The signature is taken before the import: a change made while it runs is
	// seen by the next poll.
	if h.State == "ok" && snap.Signature == s.imported {
		return
	}
	if s.pending.IsZero() {
		s.pending = now
	}
	r, err := s.src.Import(ctx)
	h.Imports++
	// Batches committed before a failure remain, so they are counted.
	for k, v := range r.Totals {
		h.Totals[k] += v
	}
	if r.Coverage != nil {
		h.Coverage = r.Coverage
	}
	if err != nil {
		if ctx.Err() == nil { // a shutdown is not a failure
			c.fail(s, now, err)
		}
		return
	}
	s.imported, s.pending = snap.Signature, time.Time{}
	h.State, h.Failures, h.LastError, h.NextRetry = "ok", 0, "", time.Time{}
	h.LastSuccess = c.o.Now().UTC()
}

// fail schedules a retry with a delay that doubles up to MaxBackoff.
func (c *Collector) fail(s *state, now time.Time, err error) {
	h := &s.health
	if s.pending.IsZero() {
		s.pending = now
	}
	delay := c.o.Interval
	for range h.Failures {
		if delay >= c.o.MaxBackoff {
			break
		}
		delay *= 2
	}
	h.State, h.LastError = "error", clip(err.Error())
	h.Failures++
	h.Errors++
	h.NextRetry = now.Add(min(delay, c.o.MaxBackoff))
}

func clip(s string) string {
	const limit = 500
	if len(s) > limit {
		return s[:limit] + "…"
	}
	return s
}

// Health returns a copy of the current state.
func (c *Collector) Health() Health {
	now := c.o.Now().UTC()
	h := Health{State: c.status, PID: os.Getpid(), Started: c.started, Updated: now,
		IntervalSeconds: c.o.Interval.Seconds()}
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		h.CPUSeconds = float64(ru.Utime.Nano()+ru.Stime.Nano()) / 1e9
		h.MaxRSSKiB = int64(ru.Maxrss)
	}
	for _, s := range c.sources {
		sh := s.health
		sh.Totals = map[string]int{}
		for k, v := range s.health.Totals {
			sh.Totals[k] = v
		}
		if !s.pending.IsZero() {
			sh.LagSeconds = now.Sub(s.pending).Seconds()
		}
		h.Sources = append(h.Sources, sh)
	}
	return h
}

// Run polls until the context is cancelled, which is a normal stop. It only
// fails if the health file cannot be written at start.
func (c *Collector) Run(ctx context.Context) error {
	if err := c.save(c.Health()); err != nil {
		return err
	}
	t := time.NewTicker(c.o.Interval)
	defer t.Stop()
	for ctx.Err() == nil {
		h := c.Poll(ctx)
		// Collection goes on if a later write fails; the stale timestamp shows it.
		_ = c.save(h)
		if c.o.OnPoll != nil {
			c.o.OnPoll(h)
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	return c.Stop()
}

// Stop records that the collector is no longer running.
func (c *Collector) Stop() error {
	c.status = "stopped"
	return c.save(c.Health())
}

// save replaces the health file atomically, readable by the owner only.
func (c *Collector) save(h Health) error {
	if c.o.HealthPath == "" {
		return nil
	}
	b, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.o.HealthPath), ".health-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	if err := errors.Join(werr, f.Close()); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), c.o.HealthPath); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}

// ReadHealth reads a health file.
func ReadHealth(path string) (Health, error) {
	var h Health
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return h, errors.New("no health file: the collector has not run")
	}
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal(b, &h)
}
