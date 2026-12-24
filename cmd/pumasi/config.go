//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// config is config.yaml: what the user of this machine says of all their
// repositories. A repository cannot change it (.pumasi.yaml is the repository's own).
type config struct {
	Repos []repoPlace `yaml:"repos"`
}

// repoPlace says where repositories may go. Of several that match, the first counts.
type repoPlace struct {
	Match []string  `yaml:"match"` // a directory (~/work), or a remote (github.com/acme); * is anything between slashes
	Hosts *[]string `yaml:"hosts"` // only these; [] = nowhere
}

func configFile() string { return filepath.Join(baseDir(), "config.yaml") }

// readConfig fails for a file with a mistake: a rule that is not understood
// must not let through what it was written to keep here.
func readConfig(p string) (c config, err error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("%s: %w", p, err)
	}
	for i, r := range c.Repos {
		if len(r.Match) == 0 || r.Hosts == nil {
			return c, fmt.Errorf("%s: entry %d of repos needs match and hosts ([] = nowhere)", p, i+1)
		}
		for _, m := range r.Match {
			if _, err := path.Match(m, ""); err != nil || m == "" {
				return c, fmt.Errorf("%s: %q is not a pattern", p, m)
			}
			if strings.HasPrefix(m, ".") || strings.Contains(m, "$") || (m[0] == '~' && m != "~" && m[1] != '/') {
				return c, fmt.Errorf("%s: %q: a directory begins with / or ~/, and a remote is like github.com/acme", p, m)
			}
		}
	}
	return c, nil
}

// repoNames is what a working tree can be matched by: where it is, where the
// repository it is a worktree of is, and the remotes.
func repoNames(ctx context.Context, top string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", top, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return nil, fmt.Errorf("where is the repository of %s? %w", top, err)
	}
	names := []string{top, strings.TrimSpace(string(out))}
	for _, n := range names {
		if r, err := filepath.EvalSymlinks(n); err == nil && r != n {
			names = append(names, r)
		}
	}
	out, err = exec.CommandContext(ctx, "git", "-C", top, "config", "--get-regexp", `^remote\..*url$`).Output()
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != 1) { // 1: it has none
		return nil, fmt.Errorf("which remotes has %s? %w", top, err)
	}
	for l := range strings.Lines(string(out)) {
		if _, u, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			names = append(names, remoteName(u))
		}
	}
	// And as git reads them, with the user's url.*.insteadOf.
	out, err = exec.CommandContext(ctx, "git", "-C", top, "remote", "-v").Output()
	if err != nil {
		return nil, fmt.Errorf("which remotes has %s? %w", top, err)
	}
	for l := range strings.Lines(string(out)) {
		_, u, _ := strings.Cut(l, "\t")
		if i := max(strings.LastIndex(u, " (fetch)"), strings.LastIndex(u, " (push)")); i > 0 {
			names = append(names, remoteName(u[:i]))
		}
	}
	return names, nil
}

// remoteName is host/owner/repository of a remote's address, however it is written.
func remoteName(u string) string {
	if _, rest, ok := strings.Cut(u, "://"); ok {
		u = rest
	} else if i := strings.IndexByte(u, ':'); i > 0 && !strings.Contains(u[:i], "/") { // git@host:owner/repo
		u = u[:i] + "/" + u[i+1:]
	}
	host, rest, _ := strings.Cut(u, "/")
	host = host[strings.LastIndexByte(host, '@')+1:]
	host, _, _ = strings.Cut(host, ":")
	return strings.ToLower(host + "/" + strings.Trim(strings.TrimSuffix(strings.Trim(rest, "/"), ".git"), "/"))
}

// under: name or something above it is what pattern says.
func under(pattern, name string) bool {
	if pattern == "~" || strings.HasPrefix(pattern, "~/") {
		home, _ := os.UserHomeDir()
		pattern = home + pattern[1:]
	}
	if strings.HasPrefix(pattern, "/") {
		if sameDir(pattern, name) {
			return true
		}
		if runtime.GOOS == "darwin" {
			pattern, name = strings.ToLower(pattern), strings.ToLower(name)
		}
	} else {
		pattern = remoteName(pattern) // it may be written as git has it
	}
	pattern = path.Clean(pattern)
	for {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
		up := path.Dir(name)
		if up == name || up == "." {
			return false
		}
		name = up
	}
}

// sameDir: name is in a directory of pattern, whichever way each is written:
// through links, or in another case where the file system does not care.
func sameDir(pattern, name string) bool {
	dirs, _ := filepath.Glob(pattern)
	var is []os.FileInfo
	for _, d := range dirs {
		if fi, err := os.Stat(d); err == nil {
			is = append(is, fi)
		}
	}
	for n := name; len(is) > 0 && strings.HasPrefix(n, "/"); n = path.Dir(n) {
		if fi, err := os.Stat(n); err == nil && slices.ContainsFunc(is, func(d os.FileInfo) bool { return os.SameFile(d, fi) }) {
			return true
		}
		if n == "/" {
			break
		}
	}
	return false
}

// allowed is where the working tree may go (nil = anywhere), and the pattern that says so.
func (c config) allowed(names []string) (hosts []string, by string) {
	for _, r := range c.Repos {
		for _, m := range r.Match {
			for _, n := range names {
				if under(m, n) {
					return append([]string{}, *r.Hosts...), m
				}
			}
		}
	}
	return nil, ""
}

// mayGo reads the configuration and asks it for a working tree.
func mayGo(ctx context.Context, top string) (hosts []string, err error) {
	c, err := readConfig(configFile())
	if err != nil || len(c.Repos) == 0 {
		return nil, err
	}
	names, err := repoNames(ctx, top)
	if err != nil {
		return nil, err
	}
	hosts, by := c.allowed(names)
	if hosts != nil && len(hosts) == 0 {
		return nil, fmt.Errorf("this repository %w (%s: %s)", errStays, configFile(), by)
	}
	return hosts, nil
}

var errStays = errors.New("stays on this machine")
