// Package git reads commit and worktree metadata of an authorized repository.
// It never changes the repository and never reads commit bodies into events.
package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentops/internal/privacy"
)

// ErrNotRepository means the directory is not inside a Git work tree.
var ErrNotRepository = errors.New("not a git work tree")

// maxHashBytes bounds the files whose content enters the state fingerprint.
const maxHashBytes = 8 << 20

// Change is one changed path, relative to the repository root.
type Change struct{ Status, Path string }

// Commit is the metadata of one commit. Task is empty when unattributed.
type Commit struct {
	Hash    string
	Time    time.Time
	Parents int
	Changes []Change
	Task    string // from a documented trailer only
}

// State identifies the code as it is in the work tree.
type State struct {
	Revision    string // empty before the first commit
	Fingerprint string // changes with HEAD, status or content of changed files
	Changes     []Change
}

// run executes a read-only git command: no optional locks (index refresh), no
// fsmonitor or hooks, and no inherited GIT_* redirection.
func run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "--no-pager",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-C", dir}, args...)...)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil { // stderr is not echoed: it may carry paths or URLs
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

// Root returns the top directory of the work tree containing dir.
func Root(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", ErrNotRepository
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func head(ctx context.Context, root string) string {
	out, err := run(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Snapshot reads the current state of the work tree at root.
func Snapshot(ctx context.Context, root string) (State, error) {
	s := State{Revision: head(ctx, root)}
	out, err := run(ctx, root, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return s, err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s", s.Revision, out)
	for _, rec := range strings.Split(string(out), "\x00") {
		if len(rec) < 4 {
			continue
		}
		c := Change{Status: strings.TrimSpace(rec[:2]), Path: rec[3:]}
		s.Changes = append(s.Changes, c)
		hashFile(h, filepath.Join(root, c.Path), c.Path)
	}
	s.Fingerprint = hex.EncodeToString(h.Sum(nil))[:16]
	return s, nil
}

// hashFile adds a changed file to the fingerprint. Authentication files, links
// and large files are represented by metadata and are not read.
func hashFile(w io.Writer, path, rel string) {
	fi, err := os.Lstat(path)
	if err != nil {
		return
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		target, _ := os.Readlink(path)
		fmt.Fprintf(w, "\x00L%s", target)
	case !fi.Mode().IsRegular() || fi.Size() > maxHashBytes || privacy.SensitivePath(rel):
		fmt.Fprintf(w, "\x00M%d:%d", fi.Size(), fi.ModTime().UnixNano())
	default:
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		sum := sha256.New()
		io.Copy(sum, f)
		fmt.Fprintf(w, "\x00C%x:%o", sum.Sum(nil), fi.Mode().Perm())
	}
}

// trailerRe is the documented evidence of association: a commit trailer
// "AgentOps-Task: ID" or "Ficha: ID". Subjects, branches and paths are not
// evidence.
var trailerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func taskFromTrailers(values string) string {
	task := ""
	for _, v := range strings.Split(values, "\n") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if !trailerRe.MatchString(v) || (task != "" && task != v) {
			return "" // malformed or ambiguous: unattributed
		}
		task = v
	}
	return task
}

// Log returns up to max commits of revRange (default HEAD), newest first.
func Log(ctx context.Context, root, revRange string, max int) ([]Commit, error) {
	if revRange == "" {
		if head(ctx, root) == "" {
			return nil, nil
		}
		revRange = "HEAD"
	}
	// Each commit: \x01 hash \x00 time \x00 parents \x00 trailers \x00 then
	// name-status pairs, all NUL separated.
	out, err := run(ctx, root, "log", "--no-show-signature", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--diff-merges=first-parent", "--name-status", "-z", "--max-count="+strconv.Itoa(max),
		"--format=%x01%H%x00%cI%x00%P%x00%(trailers:key=AgentOps-Task,key=Ficha,valueonly)%x00",
		"--end-of-options", revRange, "--")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, block := range bytes.Split(out, []byte{1}) {
		f := strings.Split(string(block), "\x00")
		if len(f) < 4 {
			continue
		}
		t, err := time.Parse(time.RFC3339, f[1])
		if err != nil {
			return nil, errors.New("git log: unexpected date")
		}
		c := Commit{Hash: f[0], Time: t, Parents: len(strings.Fields(f[2])), Task: taskFromTrailers(f[3])}
		rest := slices.DeleteFunc(f[4:], func(s string) bool { return strings.Trim(s, "\n") == "" })
		for i := 0; i+1 < len(rest); i += 2 {
			c.Changes = append(c.Changes, Change{Status: strings.TrimLeft(rest[i], "\n"), Path: rest[i+1]})
		}
		commits = append(commits, c)
	}
	return commits, nil
}
