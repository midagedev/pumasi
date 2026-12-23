//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

// hubClient talks to the hub on its socket.
func hubClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, "unix", hubSocket())
		if err != nil {
			return nil, errNoHub
		}
		return c, nil
	}}}
}

var errNoHub = errors.New("no hub is running here (`pumasi up`, or `pumasi service install` to keep it)")

// anyRun reaches a run by its id, whichever host has it.
func anyRun() *remote.Client { return &remote.Client{HTTP: hubClient(), Base: "http://hub"} }

func ask(method, p string, out any) error {
	req, err := http.NewRequest(method, "http://hub"+p, nil)
	if err != nil {
		return err
	}
	resp, err := hubClient().Do(req)
	if errors.Is(err, errNoHub) {
		return errNoHub
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return errors.New(strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type listFlag []string

func (l *listFlag) String() string     { return "" }
func (l *listFlag) Set(s string) error { *l = append(*l, s); return nil }

type envFlag map[string]string

func (e envFlag) String() string { return "" }
func (e envFlag) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok {
		if v, ok = os.LookupEnv(k); !ok {
			return fmt.Errorf("%s is not set here", k)
		}
	}
	e[k] = v
	return nil
}

// repoFile is .pumasi.yaml at the top of a working tree: flags every run of
// the repository has. Paths are from the top.
type repoFile struct {
	OS   string   `yaml:"os"`
	With []string `yaml:"with"` // sent when they are there
	Get  []string `yaml:"get"`
	Env  []string `yaml:"env"` // NAME (when it is set) or NAME=VALUE
}

func readRepoFile(top string) (repoFile, error) {
	var f repoFile
	b, err := os.ReadFile(filepath.Join(top, ".pumasi.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return f, fmt.Errorf(".pumasi.yaml: %w", err)
	}
	return f, nil
}

type runOpts struct {
	need      hub.Need
	env       envFlag
	with, get listFlag
	wait      time.Duration
	waitSet   bool
	orLocal   bool
	detach    bool
	verbose   bool
	argv      []string
}

func runRun(args []string) error {
	fs := flag.NewFlagSet("pumasi run", flag.ContinueOnError)
	o := runOpts{env: envFlag{}}
	fs.StringVar(&o.need.Host, "host", "", "only on this host")
	fs.StringVar(&o.need.OS, "os", "", "only on linux or macos")
	fs.Float64Var(&o.need.CPUs, "cpus", 0, "cores to keep for it (default: as learned)")
	mem := fs.String("mem", "", "memory to keep for it, e.g. 6G (default: as learned)")
	fs.Var(o.env, "env", "NAME or NAME=VALUE to set for the command (repeatable)")
	fs.Var(&o.with, "with", "a file or directory to send although .gitignore names it (repeatable)")
	fs.Var(&o.get, "get", "a file or glob to bring back when the command ends (repeatable)")
	fs.DurationVar(&o.wait, "wait", 0, "wait at most this long for room (default: until there is)")
	fs.BoolVar(&o.orLocal, "or-local", false, "run it here when there is no room, after --wait if given")
	fs.BoolVar(&o.detach, "d", false, "print the run's id and return")
	fs.BoolVar(&o.detach, "detach", false, "the same as -d")
	fs.BoolVar(&o.verbose, "v", false, "say how long each step took")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return exitCode(runFailed) // the flag package has said why
	}
	fs.Visit(func(f *flag.Flag) { o.waitSet = o.waitSet || f.Name == "wait" })
	o.argv = fs.Args()
	if len(o.argv) == 0 {
		return errors.New("what to run? pumasi run -- <command>")
	}
	if o.need.OS != "" && o.need.OS != "linux" && o.need.OS != "macos" {
		return fmt.Errorf("--os %s: linux or macos", o.need.OS)
	}
	var err error
	if o.need.Mem, err = parseBytes(*mem); err != nil {
		return fmt.Errorf("--mem: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	// Until the command runs, Ctrl-C only has this side to stop.
	started, watching := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watching)
		select {
		case <-sig:
			cancel()
		case <-started:
		}
	}()
	r, err := begin(ctx, o)
	close(started)
	<-watching
	switch {
	case ctx.Err() != nil:
		return exitCode(130)
	case errors.Is(err, errRunHere):
		signal.Stop(sig)
		return runHere(o)
	case err != nil:
		return err
	}
	if o.detach {
		fmt.Println(r.id)
		return nil
	}
	return follow(ctx, r.id, sig, r.top)
}

var errRunHere = errors.New("run it here")

type begun struct {
	id  string
	top string // where its files go ("" = none are wanted)
}

// begin takes the tree, finds a place, sends the tree there and starts the command.
func begin(ctx context.Context, o runOpts) (begun, error) {
	wd, err := os.Getwd()
	if err != nil {
		return begun{}, err
	}
	top, prefix, err := remote.Top(ctx, wd)
	if err != nil {
		return begun{}, err
	}
	rf, err := readRepoFile(top)
	if err != nil {
		return begun{}, err
	}
	var with, get []string
	for _, p := range o.with {
		with = append(with, path.Join(prefix, filepath.ToSlash(p)))
	}
	for _, p := range rf.With {
		if _, err := os.Lstat(filepath.Join(top, p)); err == nil {
			with = append(with, p)
		}
	}
	for _, p := range o.get {
		get = append(get, path.Join(prefix, filepath.ToSlash(p)))
	}
	get = append(get, rf.Get...)
	for _, p := range get {
		if !filepath.IsLocal(p) {
			return begun{}, fmt.Errorf("--get %s: not inside the working tree", p)
		}
	}
	for _, e := range rf.Env {
		k, _, given := strings.Cut(e, "=")
		if _, dup := o.env[k]; dup {
			continue
		}
		if _, set := os.LookupEnv(k); given || set {
			_ = o.env.Set(e)
		}
	}
	if o.need.OS == "" && o.need.Host == "" {
		o.need.OS = rf.OS
	}

	t0 := time.Now()
	state := filepath.Join(baseDir(), "client")
	if err := os.MkdirAll(state, 0o700); err != nil {
		return begun{}, err
	}
	s, err := remote.Take(ctx, wd, state, with)
	if err != nil {
		return begun{}, err
	}
	t1 := time.Now()
	o.need.Repo, o.need.Worktree, o.need.Key = s.Repo, s.Worktree, hub.Key(o.argv)
	p, release, err := findPlace(ctx, o)
	if err != nil {
		return begun{}, err
	}
	defer release()
	t2 := time.Now()
	c := &remote.Client{HTTP: hubClient(), Base: "http://hub/on/" + url.PathEscape(p.Host)}
	n, err := c.Send(ctx, s)
	if err != nil {
		return begun{}, fmt.Errorf("send the tree to %s: %w", p.Host, err)
	}
	t3 := time.Now()
	st, err := c.Start(ctx, remote.StartRequest{Repo: s.Repo, Worktree: s.Worktree, Name: filepath.Base(s.Top), Commit: s.Commit, Dir: s.Dir,
		Argv: o.argv, Env: o.env, Get: get, Key: o.need.Key, CPUs: p.Size.CPUs, Mem: p.Size.Mem})
	if err != nil {
		return begun{}, fmt.Errorf("start on %s: %w", p.Host, err)
	}
	what := map[string]string{"new": "first checkout there", "same worktree": "goes on from this worktree's last run", "another worktree": "goes on from another worktree's run"}[st.From]
	fmt.Fprintf(os.Stderr, "pumasi: %s on %s, %s\n", st.ID, p.Host, what)
	if o.verbose {
		fmt.Fprintf(os.Stderr, "pumasi: snapshot %dms, place %dms (%.1f cores, %s: %s), send %dms (%.1f KB), checkout %dms, all %dms\n",
			t1.Sub(t0).Milliseconds(), t2.Sub(t1).Milliseconds(), p.Size.CPUs, hub.GB(p.Size.Mem), p.Size.From,
			t3.Sub(t2).Milliseconds(), float64(n)/1024, st.CheckoutMs, time.Since(t0).Milliseconds())
	}
	b := begun{id: st.ID}
	if len(get) > 0 {
		b.top = s.Top
	}
	return b, nil
}

// findPlace waits for a host. release gives the place back; the run holds its
// own once it has started.
func findPlace(ctx context.Context, o runOpts) (hub.Placed, func(), error) {
	ctx, release := context.WithCancel(ctx)
	fail := func(err error) (hub.Placed, func(), error) {
		release()
		if o.orLocal {
			fmt.Fprintf(os.Stderr, "pumasi: running it here: %v\n", err)
			err = errRunHere
		}
		return hub.Placed{}, nil, err
	}
	body, _ := json.Marshal(o.need)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://hub/place", bytes.NewReader(body))
	if err != nil {
		return fail(err)
	}
	resp, err := hubClient().Do(req)
	if errors.Is(err, errNoHub) {
		err = errNoHub
	}
	if err != nil {
		return fail(err)
	}
	lines := make(chan hub.Placed)
	broke := make(chan error, 1)
	go func() {
		defer resp.Body.Close()
		for d := json.NewDecoder(resp.Body); ; {
			var p hub.Placed
			if err := d.Decode(&p); err != nil {
				broke <- err
				return
			}
			select {
			case lines <- p:
			case <-ctx.Done():
				return
			}
		}
	}()
	var over <-chan time.Time
	if o.waitSet {
		over = time.After(o.wait)
	}
	why := "no answer from the hub"
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case err := <-broke:
			return fail(fmt.Errorf("the hub ended (%w)", err))
		case <-over:
			return fail(fmt.Errorf("no room within %s: %s", o.wait, why))
		case p := <-lines:
			switch {
			case p.Host != "":
				return p, release, nil
			case p.Error != "":
				return fail(errors.New(p.Error))
			}
			why = p.Wait
			if o.orLocal && !o.waitSet {
				return fail(errors.New("no room: " + why))
			}
			fmt.Fprintln(os.Stderr, "pumasi: waiting:", why)
		}
	}
}

// runHere is the command as if pumasi were not there.
func runHere(o runOpts) error {
	cmd := exec.Command(o.argv[0], o.argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	for k, v := range o.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		for s := range sig {
			if s != os.Interrupt { // the terminal sends that to both
				_ = cmd.Process.Signal(s)
			}
		}
	}()
	err := cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return exitCode(128 + int(ws.Signal()))
		}
		return exitCode(ee.ExitCode())
	}
	return err
}

// follow prints a run's output until it ends, brings back its files and
// returns its exit code. The first signal stops the command, the second only
// this side.
func follow(ctx context.Context, id string, sig <-chan os.Signal, top string) error {
	c := anyRun()
	go func() {
		<-sig
		fmt.Fprintln(os.Stderr, "pumasi: stopping the command (again: leave it to the host and quit)")
		go func() {
			if err := c.Stop(ctx, id); err != nil {
				fmt.Fprintln(os.Stderr, "pumasi: the host was not told:", err)
			}
		}()
		<-sig
		fmt.Fprintf(os.Stderr, "pumasi: to see it again: pumasi attach %s\n", id)
		os.Exit(130)
	}()
	said := false
	code, err := c.Follow(ctx, id, os.Stdout, os.Stderr, func(err error) {
		if !said {
			fmt.Fprintf(os.Stderr, "pumasi: lost the host (%v); the command goes on there, trying again (later: pumasi attach %s)\n", err, id)
		}
		said = true
	})
	if err != nil {
		return err
	}
	if top != "" {
		if err := bring(ctx, c, id, top); err != nil {
			fmt.Fprintf(os.Stderr, "pumasi: the files were not brought back: %v (pumasi get %s tries again)\n", err, id)
			if code == 0 {
				return exitCode(runFailed)
			}
		}
	}
	if code != 0 {
		return exitCode(code)
	}
	return nil
}

func bring(ctx context.Context, c *remote.Client, id, top string) error {
	names, err := c.Files(ctx, id, top)
	if err != nil {
		return err
	}
	switch n := len(names); {
	case n == 0:
		fmt.Fprintln(os.Stderr, "pumasi: nothing to bring back: no file matched --get")
	case n <= 5:
		fmt.Fprintf(os.Stderr, "pumasi: brought back %s\n", strings.Join(names, ", "))
	default:
		fmt.Fprintf(os.Stderr, "pumasi: brought back %d files\n", n)
	}
	return nil
}
