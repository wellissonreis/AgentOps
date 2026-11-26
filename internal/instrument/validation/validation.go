// Package validation runs one build or test command and records its start and
// end as instrument/1 validation events. It runs the command exactly once.
package validation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"agentops/internal/config"
	"agentops/internal/instrument"
	"agentops/internal/instrument/git"
	"agentops/internal/privacy"
	"agentops/internal/store"
)

const (
	captureBytes = 64 << 10 // output tail kept in memory
	summaryBytes = 4 << 10  // sanitized failure summary
	summaryLines = 40
)

var labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Spec describes one validation. Command is executed directly, without shell.
type Spec struct {
	Task, Attempt, Agent   string
	CWD, Provider, Account string
	Name                   string // label, default: base name of the program
	Command                []string
	Timeout                time.Duration // 0 means none
	Output                 io.Writer     // live raw output; nil discards
}

// Result is the outcome of a validation. Summary is sanitized and only set
// when the command did not pass.
type Result struct {
	Run, Status, Reason string
	ExitCode            int
	Duration            time.Duration
	OutputBytes         int64
	Revision, State     string
	StateChanged        bool
	Summary             string
}

// tail keeps the last bytes written.
type tail struct {
	buf   []byte
	total int64
}

func (t *tail) Write(p []byte) (int, error) {
	t.total += int64(len(p))
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*captureBytes {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-captureBytes:]...)
	}
	return len(p), nil
}

// summary sanitizes the captured tail and only then shortens it, so that a cut
// cannot hide a secret from the rules.
func (t *tail) summary(san *privacy.Sanitizer) string {
	b := t.buf
	if len(b) > captureBytes {
		b = b[len(b)-captureBytes:]
	}
	if int64(len(b)) < t.total { // the first line is partial: drop it
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return "[output omitted: line too long]"
		}
		b = b[i+1:]
	}
	text := strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", ""), "?")
	r, err := san.Sanitize(text, 0)
	if err != nil {
		return "[output blocked by privacy rules]"
	}
	lines := strings.Split(strings.TrimRight(r.Text, "\n"), "\n")
	if len(lines) > summaryLines {
		lines = lines[len(lines)-summaryLines:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > summaryBytes {
		cut := len(out) - summaryBytes
		for cut < len(out) && !utf8.RuneStart(out[cut]) {
			cut++
		}
		out = out[cut:]
	}
	return out
}

// Run authorizes, records validation.started, runs the command and records
// validation.completed. Cancelling ctx interrupts the command and records it.
// An error means the validation could not be run or recorded; if Result.Status
// is set, the command did run.
func Run(ctx context.Context, st *store.Store, authz store.Authorizer, s Spec) (Result, error) {
	var res Result
	if len(s.Command) == 0 {
		return res, fmt.Errorf("%w: a command is required", instrument.ErrInvalid)
	}
	if s.Name == "" {
		s.Name = filepath.Base(s.Command[0])
	}
	if !labelRe.MatchString(s.Name) {
		return res, fmt.Errorf("%w: name must be a short label", instrument.ErrInvalid)
	}
	p, err := authz.Authorize(s.CWD, s.Provider, s.Account)
	if err != nil {
		return res, err
	}
	limits := config.Privacy{}.WithDefaults()
	if c, ok := authz.(interface{ PrivacySettings() config.Privacy }); ok {
		limits = c.PrivacySettings()
	}
	san, err := privacy.New(limits.Patterns)
	if err != nil {
		return res, err
	}

	// Code state is best effort: outside a repository it stays unknown.
	snapshot := func(ctx context.Context) git.State {
		_, root, err := git.Authorize(ctx, authz, s.CWD, s.Provider, s.Account)
		if err != nil {
			return git.State{}
		}
		state, err := git.Snapshot(ctx, root)
		if err != nil {
			return git.State{}
		}
		return state
	}
	before := snapshot(ctx)
	res.Revision, res.State = before.Revision, before.Fingerprint
	res.Run = fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())

	meta := map[string]any{"run": res.Run, "check": s.Name}
	if res.State != "" {
		meta["revision"], meta["state"], meta["dirty"] = res.Revision, res.State, len(before.Changes) > 0
	}
	record := func(ctx context.Context, kind, status string, extra map[string]any, content *store.Content) error {
		r := instrument.Record{Kind: kind, Task: s.Task, Attempt: s.Attempt, Agent: s.Agent, CWD: s.CWD,
			Provider: s.Provider, Account: s.Account, Origin: "script", Status: status, Key: res.Run}
		e, err := r.Event(p.Slug, time.Now())
		if err != nil {
			return err
		}
		for k, v := range meta {
			e.PayloadMetadata[k] = v
		}
		for k, v := range extra {
			e.PayloadMetadata[k] = v
		}
		e.Content = content
		_, err = st.Apply(ctx, store.Batch{Events: []store.Event{e}})
		return err
	}
	if err := record(ctx, "validation.started", "", nil, nil); err != nil {
		return Result{}, err
	}

	runCtx := ctx
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	captured := &tail{}
	var out io.Writer = captured
	if s.Output != nil {
		out = io.MultiWriter(captured, s.Output)
	}
	cmd := exec.CommandContext(runCtx, s.Command[0], s.Command[1:]...)
	cmd.Dir = s.CWD
	cmd.Stdout, cmd.Stderr = out, out // one writer: writes are serialized
	// The command gets its own process group so that children die with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	runErr := cmd.Run()
	res.Duration = time.Since(start)
	if cmd.Process != nil && runCtx.Err() != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // leftovers of the group
	}
	res.OutputBytes = captured.total

	ps := cmd.ProcessState
	signal := syscall.Signal(0)
	if ps != nil {
		res.ExitCode = ps.ExitCode()
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			signal = ws.Signal()
			res.ExitCode = 128 + int(signal)
		}
	}
	switch {
	case ctx.Err() != nil:
		res.Status, res.Reason = "unknown", "interrupted"
		if ps == nil || res.ExitCode == 0 {
			res.ExitCode = 130
		}
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		res.Status, res.Reason, res.ExitCode = "timeout", "timeout", 124
	case ps == nil:
		res.Status, res.Reason, res.ExitCode = "unknown", "start_error", 127
		fmt.Fprintln(captured, runErr)
	case signal == syscall.SIGINT || signal == syscall.SIGTERM || signal == syscall.SIGHUP:
		res.Status, res.Reason = "unknown", "interrupted"
	case res.ExitCode == 0:
		res.Status = "passed"
	default:
		res.Status, res.Reason = "failed", "exit_code"
	}

	// Recording must survive the interruption that ended the command.
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	extra := map[string]any{"duration_ms": res.Duration.Milliseconds(), "exit_code": res.ExitCode,
		"output_bytes": res.OutputBytes}
	if res.Reason != "" {
		extra["reason"] = res.Reason
	}
	if res.State != "" {
		if after := snapshot(done); after.Fingerprint != "" {
			res.StateChanged = after.Fingerprint != res.State
			extra["state_changed"] = res.StateChanged
		}
	}
	var content *store.Content
	if res.Status != "passed" {
		if res.Summary = captured.summary(san); res.Summary != "" {
			content = &store.Content{Text: res.Summary} // stored only under the content policy
		}
	}
	return res, record(done, "validation.completed", res.Status, extra, content)
}
