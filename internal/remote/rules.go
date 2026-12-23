//go:build darwin || linux

package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

// Rules is host.yaml: what the owner of a host says of it. It is read again
// when it changes; runs keep the rules they started with.
type Rules struct {
	// Always holds every command back while something outside pumasi has the machine.
	Always Waits `yaml:"always"`
	// Pause stops running commands, too, while Always is busy. Not those that
	// hold something themselves (pauser).
	Pause bool `yaml:"pause"`
	// Resources are things of which there are only so many, by name (gpu).
	Resources map[string]Resource `yaml:"resources"`
	// Exclusive is what a command that wants the machine to itself takes besides.
	Exclusive Locks `yaml:"exclusive"`
	// Hold is a file that is there while commands run, for others to see.
	Hold *Hold `yaml:"hold"`
	// Env is set for every command. Profile is a bash file whose exports are, too.
	Env     map[string]string `yaml:"env"`
	Profile string            `yaml:"profile"`
	// Write: more places in the home commands may write to (paths, globs).
	Write    []string `yaml:"write"`
	OpenHome bool     `yaml:"open_home"`
	// MaxMem ends a command that uses more, when it did not say --mem itself.
	MaxMem string `yaml:"max_mem"`

	// Nice of every command, 0 to 19. MaxCPUs is the most cores one gets (Linux with systemd).
	Nice    int     `yaml:"nice"`
	MaxCPUs float64 `yaml:"max_cpus"`
	// MinFree: with less of the disk free, checkouts are removed down to one and no new one is made.
	MinFree string `yaml:"min_free"`

	maxMem, minFree int64
}

// Waits are the signs of others at work.
type Waits struct {
	WaitLocks []string `yaml:"wait_locks" json:"waitLocks,omitempty"` // someone has a flock on it
	WaitFiles []string `yaml:"wait_files" json:"waitFiles,omitempty"` // it exists (globs)
	// WaitCmd is asked of bash; it prints what is in use, or nothing.
	WaitCmd string `yaml:"wait_cmd" json:"waitCmd,omitempty"`
	// Quiet: after they were busy they must have been free for this long.
	Quiet Duration `yaml:"quiet" json:"quiet,omitempty"`
}

// Locks: Locks are taken with flock for as long as the command runs, so that
// others see it. WaitLocks only have to be free when it starts: for a command
// that takes the lock itself.
type Locks struct {
	Locks []string `yaml:"locks" json:"locks,omitempty"`
	Waits `yaml:",inline"`
}

type Resource struct {
	Count int `yaml:"count" json:"count"` // how many commands at once (default 1)
	Locks `yaml:",inline"`
	Env   map[string]string `yaml:"env" json:"env,omitempty"`
}

type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	*d = Duration(v)
	return err
}

func readRules(path string) (Rules, error) {
	var r Rules
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || path == "" {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&r); err != nil && !errors.Is(err, io.EOF) {
		return r, err
	}
	if r.maxMem, err = ParseBytes(r.MaxMem); err != nil {
		return r, fmt.Errorf("max_mem: %w", err)
	}
	if r.minFree, err = ParseBytes(r.MinFree); err != nil {
		return r, fmt.Errorf("min_free: %w", err)
	}
	if r.Nice < 0 || r.Nice > 19 || r.MaxCPUs < 0 {
		return r, errors.New("nice is 0 to 19, and max_cpus not below 0")
	}
	fix := func(what string, ps []string) {
		for i, p := range ps {
			if q, ok := strings.CutPrefix(p, "~/"); ok {
				p = filepath.Join(home(), q)
			}
			if !filepath.IsAbs(p) {
				err = errors.Join(err, fmt.Errorf("%s: %q is not an absolute path", what, ps[i]))
			}
			ps[i] = filepath.Clean(p)
		}
	}
	waits := func(what string, w Waits) { fix(what+" wait_locks", w.WaitLocks); fix(what+" wait_files", w.WaitFiles) }
	waits("always", r.Always)
	waits("exclusive", r.Exclusive.Waits)
	fix("exclusive locks", r.Exclusive.Locks)
	fix("write", r.Write)
	if r.Hold != nil {
		p := []string{r.Hold.File}
		fix("hold file", p)
		r.Hold.File = p[0]
	}
	if r.Profile != "" {
		p := []string{r.Profile}
		fix("profile", p)
		r.Profile = p[0]
	}
	for name, x := range r.Resources {
		if x.Count == 0 {
			x.Count = 1
		}
		if x.Count < 0 || (x.Count > 1 && len(x.Locks.Locks) > 0) {
			err = errors.Join(err, fmt.Errorf("resource %s: a lock admits one command, so count must be 1", name))
		}
		if !nameRE.MatchString(name) {
			err = errors.Join(err, fmt.Errorf("resource %q: use letters, digits, '.', '_' or '-'", name))
		}
		fix(name+" locks", x.Locks.Locks)
		waits(name, x.Waits)
		r.Resources[name] = x
	}
	return r, err
}

// profileEnv is what the profile exports, asked of bash.
func (r Rules) profileEnv(base []string) (map[string]string, error) {
	if r.Profile == "" {
		return nil, nil
	}
	cmd := exec.Command("bash", "-c", `. "$1" >/dev/null </dev/null || exit; env -0`, "bash", r.Profile)
	cmd.Env = base
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w: %s", r.Profile, err, strings.TrimSpace(errs.String()))
	}
	env := map[string]string{}
	for _, kv := range strings.Split(string(out), "\x00") {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k != "PWD" && k != "SHLVL" && k != "_" && k != "OLDPWD" && !slices.Contains(base, kv) {
			env[k] = v
		}
	}
	return env, nil
}

// watch remembers when each thing was last seen busy, for Waits.Quiet.
type watch map[string]*seen

type seen struct{ since, last time.Time }

// busy says what of w is in use now, and by whom ("" = nothing).
func (s watch) busy(w Waits) string {
	now := time.Now()
	var why []string
	noteAs := func(key, p, how string, is bool) {
		x := s[key]
		switch {
		case is && (x == nil || (now.Sub(x.last) > time.Minute && now.Sub(x.last) > time.Duration(w.Quiet))):
			x = &seen{since: now}
			s[key] = x
			fallthrough
		case is:
			x.last = now
			line := strings.TrimSpace(p + " " + how)
			if d := now.Sub(x.since); d > time.Second {
				line += ", seen for " + Took(d)
			}
			why = append(why, line)
		case x != nil && now.Sub(x.last) < time.Duration(w.Quiet):
			why = append(why, fmt.Sprintf("%s was in use %s ago (it must be quiet for %s)", p, Took(now.Sub(x.last)), time.Duration(w.Quiet)))
		}
	}
	note := func(p, how string, is bool) { noteAs(p, p, how, is) }
	for _, p := range w.WaitLocks {
		is, who := lockBusy(p)
		how := "is locked"
		if who != "" {
			how += " by " + who
		}
		note(p, how, is)
	}
	for _, g := range w.WaitFiles {
		files, _ := filepath.Glob(g)
		for _, p := range files {
			how := "exists"
			if fi, err := os.Stat(p); err == nil {
				how += ", made " + Took(now.Sub(fi.ModTime())) + " ago"
			}
			note(p, how, true)
		}
		for p := range s { // of a glob: what was there
			if ok, _ := filepath.Match(g, p); ok && !slices.Contains(files, p) {
				note(p, "", false)
			}
		}
	}
	if w.WaitCmd != "" {
		said := askCmd(w.WaitCmd)
		is := said != ""
		if x := s[w.WaitCmd]; !is && x != nil {
			said = "what wait_cmd saw"
		}
		noteAs(w.WaitCmd, said, "", is)
	}
	return strings.Join(why, "; ")
}

// askCmd runs a wait_cmd. One that fails without a word is busy too: what it
// would have said is not known.
func askCmd(script string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	said := strings.Join(strings.Fields(string(out)), " ")
	if said == "" && err != nil {
		return "wait_cmd failed: " + err.Error()
	}
	return said
}

// lockBusy asks for a shared lock, which others asking do not refuse. It does
// not make the file: a lock nobody ever took is free.
func lockBusy(p string) (bool, string) {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, ""
	}
	if err != nil {
		return true, "something that cannot be asked: " + err.Error()
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
		return false, ""
	}
	return true, lockHolder(f)
}

// takeLock takes p exclusively, or says that and by whom it is held.
func takeLock(p string) (*os.File, string, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, "", err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		who := lockHolder(f)
		f.Close()
		if who != "" {
			who = " by " + who
		}
		return nil, p + " is locked" + who, nil
	}
	return f, "", nil
}

// Took is a duration as people read it.
func Took(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Hour:
		return d.Round(time.Second).String()
	}
	return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
}

// ParseBytes reads 6G, 512M, 1.5g ("" = 0).
func ParseBytes(s string) (int64, error) {
	n := strings.TrimSuffix(strings.TrimSpace(strings.ToUpper(s)), "B")
	if n == "" {
		return 0, nil
	}
	mult := int64(1)
	if i := strings.IndexByte("KMGT", n[len(n)-1]); i >= 0 {
		n, mult = n[:len(n)-1], 1<<(10*(i+1))
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%q is no size (6G, 512M)", s)
	}
	return int64(f * float64(mult)), nil
}
