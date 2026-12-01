// Package config holds the per-project allowlist and the canonicalization of
// authorized paths. Nothing outside it may be ingested.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"agentops/internal/privacy"
)

// Content policies. Metadata-only is the default.
const (
	PolicyMetadata = "metadata"
	PolicyContent  = "content"
)

// ErrUnauthorized is returned when a path/provider/account is not allowlisted.
var ErrUnauthorized = errors.New("not authorized by project allowlist")

// Source is an allowed provider and local account label.
type Source struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
}

// Project is one authorized project.
type Project struct {
	Slug          string   `json:"slug"`
	Roots         []string `json:"roots"`
	Sources       []Source `json:"sources"`
	ContentPolicy string   `json:"content_policy,omitempty"`
}

// Config is the on-disk configuration. Roots are canonical after Load.
type Config struct {
	Database string    `json:"database,omitempty"`
	Projects []Project `json:"projects"`
	Privacy  Privacy   `json:"privacy,omitzero"`
}

// Privacy holds content limits and retention. Zero values mean the defaults.
type Privacy struct {
	// MaxContentBytes truncates each sanitized content.
	MaxContentBytes int `json:"max_content_bytes,omitempty"`
	// MaxStoredContentBytes bounds the stored text of all contents; beyond it
	// new content is withheld. It does not bound metadata or the file size.
	MaxStoredContentBytes int64    `json:"max_stored_content_bytes,omitempty"`
	ContentRetentionDays  int      `json:"content_retention_days,omitempty"`
	MetadataRetentionDays int      `json:"metadata_retention_days,omitempty"`
	Patterns              []string `json:"patterns,omitempty"` // extra RE2 redactions
}

// WithDefaults fills unset limits.
func (p Privacy) WithDefaults() Privacy {
	if p.MaxContentBytes == 0 {
		p.MaxContentBytes = 64 << 10
	}
	if p.MaxStoredContentBytes == 0 {
		p.MaxStoredContentBytes = 512 << 20
	}
	if p.ContentRetentionDays == 0 {
		p.ContentRetentionDays = 30
	}
	if p.MetadataRetentionDays == 0 {
		p.MetadataRetentionDays = 180
	}
	return p
}

// PrivacySettings returns the effective limits.
func (c *Config) PrivacySettings() Privacy { return c.Privacy.WithDefaults() }

// Contains reports whether a canonical path is inside one of the project roots.
func (p Project) Contains(path string) bool {
	return slices.ContainsFunc(p.Roots, func(root string) bool { return within(root, path) })
}

// labelRe keeps e-mail addresses and free text out of identifiers.
var labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// DefaultPath returns $AGENTOPS_CONFIG or the XDG config location.
func DefaultPath() (string, error) {
	if p := os.Getenv("AGENTOPS_CONFIG"); p != "" {
		return p, nil
	}
	return xdgPath("XDG_CONFIG_HOME", ".config", "config.json")
}

// DefaultDatabase returns the XDG data location of the database.
func DefaultDatabase() (string, error) {
	return xdgPath("XDG_DATA_HOME", filepath.Join(".local", "share"), "agentops.db")
}

func xdgPath(env, fallback, file string) (string, error) {
	base := os.Getenv(env)
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, "agentops", file), nil
}

// New validates and canonicalizes a configuration built in memory, with the
// same rules as Load. The argument is not modified.
func New(c Config) (*Config, error) {
	c.Projects = slices.Clone(c.Projects)
	for i := range c.Projects {
		c.Projects[i].Roots = slices.Clone(c.Projects[i].Roots)
		c.Projects[i].Sources = slices.Clone(c.Projects[i].Sources)
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &c, nil
}

// Load reads, validates and canonicalizes a configuration file.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var c Config
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("parse config: trailing data")
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &c, nil
}

func (c *Config) normalize() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if home, err = Canonical(home); err != nil {
		return fmt.Errorf("home directory: %w", err)
	}
	if c.Database != "" {
		c.Database = expandHome(c.Database, home)
		if !filepath.IsAbs(c.Database) {
			return errors.New("database must be an absolute path")
		}
	}
	pv := c.Privacy
	if pv.MaxContentBytes < 0 || pv.MaxStoredContentBytes < 0 || pv.ContentRetentionDays < 0 ||
		pv.MetadataRetentionDays < 0 || pv.ContentRetentionDays > 36500 || pv.MetadataRetentionDays > 36500 {
		return errors.New("privacy limits out of range")
	}
	if _, err := privacy.New(pv.Patterns); err != nil {
		return err
	}
	if len(c.Projects) == 0 {
		return errors.New("no projects configured")
	}
	slugs := map[string]bool{}
	for i := range c.Projects {
		p := &c.Projects[i]
		if !labelRe.MatchString(p.Slug) || slugs[p.Slug] {
			return fmt.Errorf("project %d: slug missing, malformed or duplicated", i)
		}
		slugs[p.Slug] = true
		switch p.ContentPolicy {
		case "":
			p.ContentPolicy = PolicyMetadata
		case PolicyMetadata, PolicyContent:
		default:
			return fmt.Errorf("project %s: unknown content_policy", p.Slug)
		}
		if len(p.Roots) == 0 || len(p.Sources) == 0 {
			return fmt.Errorf("project %s: roots and sources are required", p.Slug)
		}
		for _, s := range p.Sources {
			if !labelRe.MatchString(s.Provider) || !labelRe.MatchString(s.Account) {
				return fmt.Errorf("project %s: provider/account must be short local labels", p.Slug)
			}
		}
		for j, r := range p.Roots {
			root, err := Canonical(expandHome(r, home))
			if err != nil {
				return fmt.Errorf("project %s: root %d: %w", p.Slug, j, err)
			}
			if within(root, home) || windowsBroad(root) { // root is $HOME or one of its ancestors
				return fmt.Errorf("project %s: root %d is too broad", p.Slug, j)
			}
			for _, other := range c.Projects[:i] {
				for _, o := range other.Roots {
					if within(o, root) || within(root, o) {
						return fmt.Errorf("projects %s and %s have overlapping roots", other.Slug, p.Slug)
					}
				}
			}
			p.Roots[j] = root
		}
	}
	return nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

// Canonical resolves symlinks in an absolute path. The tail may not exist (for
// example a removed worktree). ".." is rejected because cleaning it lexically
// can disagree with how the kernel resolves it after a symlink.
func Canonical(path string) (string, error) {
	_, windows := windowsPath(path)
	if windows && runtime.GOOS != "windows" {
		return path, nil // foreign paths cannot be resolved against this filesystem
	}
	if !windows && (strings.HasPrefix(path, `\\`) || drivePrefix.MatchString(path)) {
		return "", errors.New("invalid Windows path")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("path is not absolute")
	}
	if slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return "", errors.New(`path contains ".."`)
	}
	cur, tail := filepath.Clean(path), ""
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(resolved, tail), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// A dangling symlink could point anywhere: refuse it.
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", errors.New("path crosses a dangling symlink")
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return "", lerr
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = filepath.Dir(cur)
	}
}

var drivePrefix = regexp.MustCompile(`^[A-Za-z]:`)
var driveAbsolute = regexp.MustCompile(`^[A-Za-z]:/`)

// windowsPath is lexical: logs can originate on another machine or in WASM.
func windowsPath(p string) (string, bool) {
	s := strings.ReplaceAll(p, `\`, "/")
	unc := strings.HasPrefix(s, "//")
	if !driveAbsolute.MatchString(s) && !unc { return "", false }
	parts := strings.Split(s, "/")
	if slices.Contains(parts, "..") || strings.ContainsRune(s, 0) { return "", false }
	if unc {
		if len(parts) < 4 || parts[2] == "" || parts[3] == "" || parts[2] == "." || parts[3] == "." { return "", false }
		return "//" + strings.ToLower(strings.TrimPrefix(path.Clean(s), "/")), true
	}
	return strings.ToLower(path.Clean(s)), true
}

func windowsBroad(p string) bool {
	s, ok := windowsPath(p); if !ok { return false }
	var parts []string
	if strings.HasPrefix(s, "//") { parts = strings.Split(strings.TrimPrefix(s, "//"), "/"); parts = parts[2:] } else { parts = strings.Split(strings.TrimPrefix(s, s[:2]), "/"); if len(parts) > 0 && parts[0] == "" { parts = parts[1:] } }
	if len(parts) == 0 || (len(parts) == 1 && parts[0] == "") { return true }
	return parts[0] == "users" && len(parts) <= 2
}

// within reports whether path equals root or is inside it.
func within(root, path string) bool {
	r, rw := windowsPath(root)
	p, pw := windowsPath(path)
	if rw || pw { return rw && pw && (p == r || strings.HasPrefix(p, strings.TrimSuffix(r, "/")+"/")) }
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Authorize returns the project that allows this working directory for the
// given provider and account.
func (c *Config) Authorize(cwd, provider, account string) (Project, error) {
	path, err := Canonical(cwd)
	if err != nil {
		return Project{}, fmt.Errorf("%w: invalid cwd: %v", ErrUnauthorized, err)
	}
	for _, p := range c.Projects {
		for _, root := range p.Roots {
			if !within(root, path) {
				continue
			}
			if !slices.Contains(p.Sources, Source{Provider: provider, Account: account}) {
				return Project{}, fmt.Errorf("%w: provider/account not allowed for project %s", ErrUnauthorized, p.Slug)
			}
			return p, nil
		}
	}
	return Project{}, fmt.Errorf("%w: cwd outside authorized roots", ErrUnauthorized)
}
