//go:build darwin || linux

package main

import (
	"bytes"
	"cmp"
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
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

// hubClient talks to the hub on its socket.
func hubClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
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
	Rules []repoRule `yaml:"rules"`
	OS    string     `yaml:"os"`
	Arch  string     `yaml:"arch"`
	Tools []string   `yaml:"tools"` // programs every command needs
	With  []string   `yaml:"with"`  // sent when they are there
	Get   []string   `yaml:"get"`
	Env   []string   `yaml:"env"` // NAME (when it is set) or NAME=VALUE
}

// repoRule adds flags to the commands it matches, so that nobody forgets them.
type repoRule struct {
	Match     string   `yaml:"match"` // a glob over the whole command (and the first one): * is anything
	Use       []string `yaml:"use"`
	Exclusive bool     `yaml:"exclusive"`
	OS        string   `yaml:"os"`
	Arch      string   `yaml:"arch"`
	Tools     []string `yaml:"tools"`
	Host      string   `yaml:"host"`
	Mem       string   `yaml:"mem"`
	Env       []string `yaml:"env"`
	With      []string `yaml:"with"`
	Get       []string `yaml:"get"`
	// NeedEnv: refuse the command unless --env (or env here) sets these.
	NeedEnv []string `yaml:"need_env"`
}

func (r repoRule) matches(command string) bool {
	parts := strings.Split(r.Match, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(?s)^` + strings.Join(parts, ".*") + `$`).MatchString(command)
}

// apply puts what the repository says under what the command line says.
func (f repoFile) apply(o *runOpts) error {
	setEnv := func(list []string) {
		for _, e := range list {
			k, _, given := strings.Cut(e, "=")
			if _, dup := o.env[k]; dup {
				continue
			}
			if _, set := os.LookupEnv(k); given || set {
				_ = o.env.Set(e)
			}
		}
	}
	command := cmp.Or(o.as, strings.Join(o.argv, " "))
	for _, r := range f.Rules {
		if r.Match == "" || (!r.matches(command) && (o.need.First == "" || !r.matches(o.need.First))) {
			continue
		}
		for _, u := range r.Use {
			if !slices.Contains(o.need.Use, u) {
				o.need.Use = append(o.need.Use, u)
			}
		}
		o.need.Exclusive = o.need.Exclusive || r.Exclusive
		if o.need.Host == "" {
			o.need.Host = r.Host
		}
		if o.need.OS == "" {
			o.need.OS = r.OS
		}
		if o.need.Arch == "" {
			o.need.Arch = r.Arch
		}
		o.need.Tools = append(o.need.Tools, r.Tools...)
		if o.need.Mem == 0 {
			var err error
			if o.need.Mem, err = parseBytes(r.Mem); err != nil {
				return fmt.Errorf(".pumasi.yaml: %s: mem: %w", r.Match, err)
			}
		}
		setEnv(r.Env)
		o.repoWith, o.repoGet = append(o.repoWith, r.With...), append(o.repoGet, r.Get...)
		for _, k := range r.NeedEnv {
			if _, ok := o.env[k]; !ok {
				return fmt.Errorf("this repository wants --env %s=... with %q (.pumasi.yaml)", k, r.Match)
			}
		}
	}
	setEnv(f.Env)
	o.repoWith, o.repoGet = append(o.repoWith, f.With...), append(o.repoGet, f.Get...)
	if o.need.OS == "" && o.need.Host == "" {
		o.need.OS = f.OS
	}
	if o.need.Arch == "" && o.need.Host == "" {
		o.need.Arch = f.Arch
	}
	if a := o.need.Arch; a != "" {
		if o.need.Arch = remote.ArchName(a); o.need.Arch == "" {
			return fmt.Errorf("arch %s: amd64 (x86_64) or arm64 (aarch64)", a)
		}
	}
	o.need.Tools = append(o.need.Tools, f.Tools...)
	// The program itself, unless its place or its PATH is made by the command.
	if p := o.argv[0]; !strings.Contains(p, "/") && o.need.First == "" {
		if _, own := o.env["PATH"]; !own {
			o.need.Tools = append(o.need.Tools, p)
		}
	}
	slices.Sort(o.need.Tools)
	o.need.Tools = slices.Compact(o.need.Tools)
	for _, t := range o.need.Tools {
		if t == "" || strings.Contains(t, "/") {
			return fmt.Errorf("tool %q: the name of a program", t)
		}
	}
	o.need.MemAsked = o.need.Mem > 0
	return nil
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
	need              hub.Need
	env               envFlag
	with, get         listFlag
	wait              time.Duration
	waitSet           bool
	as                string
	orLocal           bool
	detach            bool
	verbose           bool
	argv              []string
	each              string // host, os or arch: once on each
	shards            int
	failover          time.Duration // start again elsewhere when the host is gone this long (0 = never)
	forward           listFlag
	ports             *forwards
	repoWith, repoGet []string  // of .pumasi.yaml, from the top of the tree
	say               io.Writer // for pumasi's own lines
}

// named is the command as rules match it and times are learned of it.
func (o runOpts) named() []string {
	if o.as != "" {
		return []string{"sh", o.as}
	}
	return o.argv
}

func runRun(args []string) error {
	fs := flag.NewFlagSet("pumasi run", flag.ContinueOnError)
	o := runOpts{env: envFlag{}, say: os.Stderr}
	fs.StringVar(&o.need.Host, "host", "", "only on this host")
	fs.StringVar(&o.need.OS, "os", "", "only on linux or macos")
	fs.StringVar(&o.need.Arch, "arch", "", "only on amd64 (x86_64) or arm64 (aarch64)")
	tools := listFlag{}
	fs.Var(&tools, "tool", "a program the host must have (repeatable; the command's own is looked for anyway)")
	fs.StringVar(&o.each, "each", "", "run it once on each host, os or arch, all at the same time")
	fs.IntVar(&o.shards, "shards", 0, "run it this many times at once, over the hosts with room; each finds its number in $PUMASI_SHARD, from 1, and how many in $PUMASI_SHARDS")
	fs.Float64Var(&o.need.CPUs, "cpus", 0, "cores to keep for it (default: as learned)")
	mem := fs.String("mem", "", "memory to keep for it, e.g. 6G, and to end it at when it uses more (default: as learned, no end)")
	use := listFlag{}
	fs.Var(&use, "use", "a resource of the host to hold while it runs, e.g. gpu (repeatable)")
	fs.BoolVar(&o.need.Exclusive, "exclusive", false, "only when no other command runs on the host, and none starts meanwhile (a benchmark)")
	fs.StringVar(&o.need.First, "first", "", "a shell command to run before it in the same checkout, without --use and --exclusive (the build)")
	priority := fs.String("priority", "normal", "high, normal or low: the place in the line")
	fs.Var(o.env, "env", "NAME or NAME=VALUE to set for the command (repeatable)")
	fs.Var(&o.with, "with", "a file or directory to send although .gitignore names it (repeatable)")
	fs.Var(&o.get, "get", "a file or glob to bring back when the command ends (repeatable)")
	fs.DurationVar(&o.wait, "wait", 0, "wait at most this long for room (default: until there is)")
	fs.BoolVar(&o.orLocal, "or-local", false, "run it here when there is no room, after --wait if given")
	fs.DurationVar(&o.failover, "failover", 0, "start the command again on another host when its own is gone for this long, or went down (default: wait for it)")
	fs.Var(&o.forward, "forward", "a port of this machine that leads to the command's $PUMASI_PORT; given again, to the port after it")
	fs.StringVar(&o.as, "as", "", "what the command is, when a wrapper hides it (`runs` shows it, times are learned by it, rules match it)")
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
	o.need.Use, o.need.Tools = use, tools
	if err := o.checkMany(); err != nil {
		return err
	}
	switch {
	case o.failover < 0 || (o.failover > 0 && o.failover < 10*time.Second):
		return errors.New("--failover: at least 10s; a host may lose its connection for a moment")
	case o.failover > 0 && (o.detach || o.need.Host != "" || o.each != ""):
		return errors.New("--failover does not go with -d (nobody would watch), --host or --each (there is no other host)")
	case len(o.forward) > 0 && o.orLocal:
		return errors.New("--forward does not go with --or-local: a command here has no $PUMASI_PORT")
	case len(o.forward) > 0 && (o.detach || o.each != "" || o.shards > 0):
		return errors.New("--forward does not go with -d, --each or --shards; `pumasi forward ID PORT` is for a command that runs")
	}
	var err error
	if o.ports, err = openPorts(o.forward); err != nil {
		return fmt.Errorf("--forward: %w", err)
	}
	defer o.ports.close()
	if o.need.Class = slices.Index([]string{"high", "normal", "low"}, *priority); o.need.Class < 0 {
		return fmt.Errorf("--priority %s: high, normal or low", *priority)
	}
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
			return
		}
		// A host that is making the checkout is waited for, to stop the command.
		for began := time.Now(); ; {
			select {
			case <-started:
				return
			case <-sig:
				if time.Since(began) >= twice {
					fmt.Fprintln(os.Stderr, "pumasi: the host was starting the command and may go on (pumasi runs)")
					os.Exit(130)
				}
			}
		}
	}()
	t, err := prepare(ctx, &o)
	if err == nil && (o.each != "" || o.shards > 0) {
		close(started)
		<-watching
		if ctx.Err() != nil {
			return exitCode(130)
		}
		return runMany(ctx, cancel, o, t, sig)
	}
	var r begun
	if err == nil {
		r, err = begin(ctx, o, t)
	}
	close(started)
	<-watching
	switch {
	case ctx.Err() != nil:
		if r.id != "" {
			_ = anyRun().Stop(context.Background(), r.id)
		}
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
	o.ports.serve(r.id, os.Stderr)
	return follow(ctx, r, sig, o, t)
}

var errRunHere = errors.New("run it here")

type begun struct {
	id, host string
	top      string // where its files go ("" = none are wanted)
}

// taken is the working tree, ready to be sent.
type taken struct {
	*remote.Snapshot
	get    []string // from the top of the tree
	took   time.Duration
	giveUp *time.Time
}

// prepare puts the repository's and the user's rules into o and takes the tree.
func prepare(ctx context.Context, o *runOpts) (taken, error) {
	wd, err := os.Getwd()
	if err != nil {
		return taken{}, err
	}
	top, prefix, err := remote.Top(ctx, wd)
	if err != nil {
		return taken{}, err
	}
	rf, err := readRepoFile(top)
	if err != nil {
		return taken{}, err
	}
	if err := rf.apply(o); err != nil {
		return taken{}, err
	}
	if o.orLocal && (len(o.need.Use) > 0 || o.need.Exclusive) {
		return taken{}, errors.New("--or-local does not go with --use or --exclusive: nothing here holds them")
	}
	if o.need.Hosts, err = mayGo(ctx, top); err != nil {
		if errors.Is(err, errStays) && o.orLocal {
			fmt.Fprintf(o.say, "pumasi: running it here: %v\n", err)
			return taken{}, errRunHere
		}
		if errors.Is(err, errStays) {
			err = fmt.Errorf("%w; run the command here, without pumasi", err)
		}
		return taken{}, err
	}
	var with, get []string
	for _, p := range o.with {
		with = append(with, path.Join(prefix, filepath.ToSlash(p)))
	}
	for _, p := range o.repoWith {
		if _, err := os.Lstat(filepath.Join(top, p)); err == nil {
			with = append(with, p)
		}
	}
	for _, p := range o.get {
		get = append(get, path.Join(prefix, filepath.ToSlash(p)))
	}
	get = append(get, o.repoGet...)
	for _, p := range get {
		if !filepath.IsLocal(p) {
			return taken{}, fmt.Errorf("--get %s: not inside the working tree", p)
		}
		if remote.InGit(p) {
			return taken{}, fmt.Errorf("--get %s: nothing is brought back into .git", p)
		}
	}
	t0 := time.Now()
	state := filepath.Join(baseDir(), "client")
	if err := os.MkdirAll(state, 0o700); err != nil {
		return taken{}, err
	}
	s, err := remote.Take(ctx, wd, state, with)
	if err != nil {
		return taken{}, err
	}
	o.need.Repo, o.need.Worktree, o.need.Commit, o.need.Key = s.Repo, s.Worktree, s.Commit, hub.Key(o.named())
	o.need.Cmd = hub.Exact(s.Dir, o.need.First, o.argv)
	t := taken{Snapshot: s, get: get, took: time.Since(t0)}
	if o.waitSet {
		at := time.Now().Add(o.wait)
		t.giveUp = &at
	}
	if o.need.First != "" {
		o.need.Key += " after " + hub.Key([]string{"sh", "-c", o.need.First})
	}
	return t, nil
}

// begin finds a place, sends the tree there and starts the command.
func begin(ctx context.Context, o runOpts, s taken) (begun, error) {
	t1 := time.Now()
again:
	p, release, err := findPlace(ctx, o)
	if err != nil {
		return begun{}, err
	}
	defer release()
	t2 := time.Now()
	c := &remote.Client{HTTP: hubClient(), Base: "http://hub/on/" + url.PathEscape(p.Host)}
	c.Locks = filepath.Join(baseDir(), "client", "sending", p.Host)
	c.Turn = func() {
		fmt.Fprintf(o.say, "pumasi: another command is sending this tree to %s; waiting for it\n", p.Host)
	}
	told := time.Now()
	c.Sent = func(n int64) {
		if time.Since(told) > 5*time.Second {
			told = time.Now()
			fmt.Fprintf(o.say, "pumasi: sending the tree to %s: %.0f MB so far (after this only what changes)\n", p.Host, float64(n)/1e6)
		}
	}
	n, err := c.Send(ctx, s.Snapshot)
	if err != nil {
		return begun{}, fmt.Errorf("send the tree to %s: %w", p.Host, err)
	}
	t3 := time.Now()
	// Broken off, it would start there all the same.
	st, err := c.Start(context.WithoutCancel(ctx), remote.StartRequest{Repo: s.Repo, Worktree: s.Worktree, Name: filepath.Base(s.Top), Commit: s.Commit, Dir: s.Dir,
		Argv: o.argv, As: o.as, Env: o.env, Get: s.get, Key: o.need.Key, CPUs: p.Size.CPUs, Mem: p.Size.Mem,
		UsualSec: p.Size.Sec, Needs: o.need.Needs, MemLimit: limit(o.need), GiveUp: s.giveUp})
	var no *remote.Refused
	if errors.As(err, &no) && no.Code == http.StatusConflict { // someone was quicker
		release()
		fmt.Fprintf(o.say, "pumasi: %s: %v; looking again\n", p.Host, err)
		time.Sleep(time.Second)
		goto again
	}
	if err != nil {
		return begun{}, fmt.Errorf("start on %s: %w", p.Host, err)
	}
	if ctx.Err() != nil {
		_ = c.Stop(context.WithoutCancel(ctx), st.ID)
		return begun{}, ctx.Err()
	}
	what := map[string]string{"new": "first checkout there", "same tree": "has this tree already", "beside": "beside this tree's other command", "same worktree": "goes on from this worktree's last run", "another worktree": "goes on from another worktree's run"}[st.From]
	fmt.Fprintf(o.say, "pumasi: %s on %s, %s\n", st.ID, p.Host, what)
	if o.verbose {
		fmt.Fprintf(o.say, "pumasi: snapshot %dms, place %dms (%.1f cores, %s: %s), send %dms (%.1f KB), checkout %dms, all %dms\n",
			s.took.Milliseconds(), t2.Sub(t1).Milliseconds(), p.Size.CPUs, hub.GB(p.Size.Mem), p.Size.From,
			t3.Sub(t2).Milliseconds(), float64(n)/1024, st.CheckoutMs, (s.took + time.Since(t1)).Milliseconds())
	}
	b := begun{id: st.ID, host: p.Host}
	if len(s.get) > 0 {
		b.top = s.Top
		if err := keepWanted(st.ID, s.get); err != nil {
			fmt.Fprintf(o.say, "pumasi: pumasi get will not know this run: %v\n", err)
		}
	}
	return b, nil
}

func limit(n hub.Need) int64 {
	if n.MemAsked {
		return n.Mem
	}
	return 0
}

var errNoRoom = errors.New("not started")

// findPlace waits for a host. release gives the place back; the run holds its
// own once it has started.
func findPlace(ctx context.Context, o runOpts) (hub.Placed, func(), error) {
	ctx, release := context.WithCancel(ctx)
	fail := func(err error) (hub.Placed, func(), error) {
		release()
		if o.orLocal {
			fmt.Fprintf(o.say, "pumasi: running it here: %v\n", err)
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
			return fail(fmt.Errorf("%w within %s: %s", errNoRoom, o.wait, why))
		case p := <-lines:
			switch {
			case p.Host != "":
				return p, release, nil
			case p.Error != "":
				p.Error = remote.Plain(p.Error)
				if strings.Contains(p.Error, ": has no ") {
					p.Error += "\npumasi: programs are looked for on the PATH of the shell a host joined from; after installing one elsewhere, run the invite line there again"
				}
				return fail(errors.New(p.Error))
			}
			why = remote.Plain(p.Wait)
			if o.orLocal && !o.waitSet {
				return fail(errors.New("no room: " + why))
			}
			fmt.Fprintln(o.say, "pumasi: waiting:", why)
		}
	}
}

// runHere is the command as if pumasi were not there.
func runHere(o runOpts) error {
	if o.need.First != "" {
		first := o
		first.need.First, first.argv = "", []string{"sh", "-c", o.need.First}
		if err := runHere(first); err != nil {
			return err
		}
	}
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

// twice: signals this close together are one. A wrapper passes on what the
// whole process group got already.
const twice = 2 * time.Second

// leave returns at a second signal, once the host was told of the first.
func leave(sig <-chan os.Signal, told <-chan struct{}, twice time.Duration) {
	for began := time.Now(); ; {
		<-sig
		if time.Since(began) >= twice {
			break
		}
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
	}
}

// follow prints a run's output until it ends, brings back its files and
// returns its exit code. The first signal stops the command, the second only
// this side.
func follow(ctx context.Context, r begun, sig <-chan os.Signal, o runOpts, t taken) error {
	c, w := anyRun(), &watched{now: r}
	go func() {
		<-sig
		fmt.Fprintln(os.Stderr, "pumasi: stopping the command (again: leave it to the host and quit)")
		told := make(chan struct{})
		go func() {
			defer close(told)
			if err := w.stop(ctx); err != nil {
				fmt.Fprintln(os.Stderr, "pumasi: the host was not told:", err)
			}
		}()
		leave(sig, told, twice)
		fmt.Fprintf(os.Stderr, "pumasi: to see it again: pumasi attach %s\n", w.run().id)
		os.Exit(130)
	}()
	code, err := w.watch(ctx, o, t, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	id, top := w.run().id, r.top
	if o.need.Exclusive || o.verbose {
		sayHowQuiet(id)
	}
	if top != "" {
		if err := bring(ctx, c, id, top, os.Stderr); err != nil {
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

// sayHowQuiet tells what else the machine did during a run.
func sayHowQuiet(id string) {
	var rs []hub.RunInfo
	for range 10 { // the host takes a moment to write it down
		if err := ask("GET", "/runs", &rs); err != nil {
			return
		}
		for _, r := range rs {
			if r.ID == id && r.EndedAt != nil {
				fmt.Fprintf(os.Stderr, "pumasi: %s took %s; load average %.1f when it began, %.1f at its end; others used at most %.1f cores meanwhile\n",
					r.Host, remote.Took(time.Duration(r.MainSec*float64(time.Second))), r.Load[0], r.Load[1], r.OthersMax)
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// wantedFile is where a run's --get is kept: what a host may send back is not
// for the host to say.
func wantedFile(id string) string {
	return filepath.Join(baseDir(), "client", "get", filepath.Base(id))
}

func keepWanted(id string, get []string) error {
	p := wantedFile(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	old, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range old { // a host keeps a run for a week
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 8*24*time.Hour {
			_ = os.Remove(filepath.Join(filepath.Dir(p), e.Name()))
		}
	}
	b, err := json.Marshal(get)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

func bring(ctx context.Context, c *remote.Client, id, top string, say io.Writer) error {
	var want []string
	b, err := os.ReadFile(wantedFile(id))
	if err == nil {
		err = json.Unmarshal(b, &want)
	}
	if err != nil {
		return fmt.Errorf("this machine does not know of a --get of %s", id)
	}
	names, err := c.Files(ctx, id, top, want)
	if err != nil {
		return err
	}
	switch n := len(names); {
	case n == 0:
		fmt.Fprintln(say, "pumasi: nothing to bring back: no file matched --get")
	case n <= 5:
		fmt.Fprintf(say, "pumasi: brought back %s\n", remote.Plain(strings.Join(names, ", ")))
	default:
		fmt.Fprintf(say, "pumasi: brought back %d files\n", n)
	}
	return nil
}
