// Package tmux observes the state of one explicitly identified pane of an
// allowed session. It never captures pane text, titles or commands, and a live
// pane is not evidence of active work.
package tmux

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// Pane states, as stored in the status of tmux.observed.
const (
	Alive = "pane_alive"
	Dead  = "pane_dead" // kept by remain-on-exit
	Gone  = "pane_gone"
)

// ErrUnauthorized is returned for sessions or panes outside the allowlist.
var ErrUnauthorized = errors.New("tmux session or pane not authorized")

// Runner runs tmux and returns its standard output.
type Runner func(ctx context.Context, args ...string) (string, error)

// Exec runs the tmux found on PATH. Errors carry tmux's own message.
func Exec(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "tmux", args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("tmux: %s", strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), err
}

// State is what was observed about a pane.
type State struct {
	Status     string
	CWD        string // empty if the pane is gone
	ExitStatus *int64
}

// absent reports whether tmux failed because there is nothing to look at.
func absent(err error) bool {
	for _, m := range []string{"can't find session", "can't find window", "no server running",
		"error connecting to", "no sessions", "server exited unexpectedly"} {
		if strings.Contains(err.Error(), m) {
			return true
		}
	}
	return false
}

// Inspect reads one pane of an allowed session. Nothing runs for a session
// outside the allowlist. A pane that exists in another session is rejected.
func Inspect(ctx context.Context, run Runner, allowed []string, session, pane string) (State, error) {
	var none State
	if session == "" || !slices.Contains(allowed, session) {
		return none, fmt.Errorf("%w: session is not in the allowlist", ErrUnauthorized)
	}
	// The path is last because it may contain the separator.
	out, err := run(ctx, "list-panes", "-s", "-t", "="+session+":", "-F",
		"#{pane_id}|#{pane_dead}|#{pane_dead_status}|#{pane_current_path}")
	if err != nil && !absent(err) {
		return none, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "|", 4)
		if len(f) != 4 || f[0] != pane {
			continue
		}
		s := State{Status: Alive, CWD: f[3]}
		if f[1] == "1" {
			s.Status = Dead
			if n, err := strconv.ParseInt(f[2], 10, 64); err == nil {
				s.ExitStatus = &n
			}
		}
		return s, nil
	}
	// Only ids are listed, to tell a closed pane from somebody else's pane.
	ids, err := run(ctx, "list-panes", "-a", "-F", "#{pane_id}")
	if err != nil && !absent(err) {
		return none, err
	}
	if slices.Contains(strings.Fields(ids), pane) {
		return none, fmt.Errorf("%w: pane belongs to another session", ErrUnauthorized)
	}
	return State{Status: Gone}, nil
}
