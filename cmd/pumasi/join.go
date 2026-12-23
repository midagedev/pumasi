//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/join"
	"github.com/midagedev/pumasi/internal/remote"
)

// baseDir holds everything pumasi keeps on a machine: hub/, agent/ and client/.
func baseDir() string {
	if d := os.Getenv("PUMASI_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "pumasi")
}

// Where a joined host keeps its things. Everything pumasi puts on a host is
// the binary, this directory and the service.
type hostPaths struct {
	dir   string // <base>/agent
	conf  string // join.json: hub, pin, this host's id and secret
	state string // join.state: connected or not, written by the agent
	pid   string // join.pid: the process that restarts the agent, where no service manager does
	log   string
	rules string // host.yaml, written by the owner of the host (remote.Rules)
	work  string // the checkouts and runs (remote.Host.Root)
}

// installedBin is where the join script puts the binary.
func installedBin() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "pumasi")
}

// runningInstalled reports whether this process is the installed binary.
func runningInstalled() bool {
	exe, err := os.Executable()
	return err == nil && filepath.Clean(exe) == installedBin()
}

func workDir(p hostPaths, hc join.HostConfig) string {
	if hc.Work != "" {
		return hc.Work
	}
	return p.work
}

func paths() hostPaths {
	d := filepath.Join(baseDir(), "agent")
	return hostPaths{dir: d, conf: filepath.Join(d, "join.json"), state: filepath.Join(d, "join.state"),
		pid: filepath.Join(d, "join.pid"), log: filepath.Join(d, "agent.log"), rules: filepath.Join(baseDir(), "host.yaml"), work: filepath.Join(d, "work")}
}

type linkState struct {
	Connected bool      `json:"connected"`
	At        time.Time `json:"at"`
	Why       string    `json:"why,omitempty"`
}

func readLinkState(p hostPaths) (linkState, bool) {
	var s linkState
	b, err := os.ReadFile(p.state)
	return s, err == nil && json.Unmarshal(b, &s) == nil
}

var hostNameRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// runJoin attaches this host to a hub: check, register, run as a service.
func runJoin(args []string) error {
	hostname, _ := os.Hostname()
	fs := flag.NewFlagSet("pumasi join", flag.ContinueOnError)
	name := fs.String("name", strings.Trim(hostNameRE.ReplaceAllString(hostname, "-"), "-."), "the host's name at the hub")
	cpus := fs.Float64("cpus", 0, "the most cpus to lend (default: what is free)")
	memStr := fs.String("mem", "", "the most memory to lend, e.g. 6G (default: what is free)")
	desktop := fs.Bool("desktop", false, "someone works on this machine: it is used after the servers, and takes nothing new while they are at it")
	server := fs.Bool("server", false, "nobody works on this machine")
	work := fs.String("work", "", "directory for the checkouts and build output, on another disk (default: with the rest of pumasi in the home)")
	diskStr := fs.String("disk", "50G", "the most disk the checkouts and their build output may take")
	slots := fs.Int("slots", 3, "checkouts kept of one repository, and so its commands at once")
	openHome := fs.Bool("open-home", false, "let commands write anywhere in this user's home, not only to their checkout and tool caches")
	noService := fs.Bool("no-service", false, "only register; you keep `pumasi agent` running yourself (a container)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// The token comes in the environment, not as an argument: arguments show in ps.
	token := os.Getenv("PUMASI_TOKEN")
	os.Unsetenv("PUMASI_TOKEN") // the agent and what it runs do not inherit it
	if fs.NArg() != 2 || token == "" || (*desktop && *server) {
		return errors.New("usage: PUMASI_TOKEN=<token> pumasi join [--name NAME] [--cpus N] [--mem 6G] [--desktop|--server] <hub> <pin>\n(`pumasi invite` at the hub prints the whole line)")
	}
	p := paths()
	hc, err := join.LoadHostConfig(p.conf)
	first := err != nil || hc.ID == ""
	if first {
		hc.ID, hc.Secret = join.NewHostID() // a host that joins again keeps who it is
	}
	hc.Hub, hc.Pin = fs.Arg(0), fs.Arg(1)
	hc.Name, hc.CPUs = *name, *cpus
	kindWhy := ""
	switch {
	case *desktop:
		hc.Kind = "desktop"
	case *server:
		hc.Kind = "server"
	default:
		hc.Kind, kindWhy = defaultKind()
	}
	if hc.Mem, err = parseBytes(*memStr); err != nil {
		return fmt.Errorf("--mem: %w", err)
	}
	if hc.Disk, err = parseBytes(*diskStr); err != nil {
		return fmt.Errorf("--disk: %w", err)
	}
	if *work != "" {
		if hc.Work, err = filepath.Abs(*work); err != nil {
			return err
		}
		if err := os.MkdirAll(hc.Work, 0o700); err != nil {
			return fmt.Errorf("--work: %w", err)
		}
	}
	if *slots < 1 {
		return errors.New("--slots must be at least 1")
	}
	hc.Slots, hc.OpenHome, hc.ByHand, hc.Path = *slots, *openHome, *noService, os.Getenv("PATH")
	hc.Env = map[string]string{}
	for _, k := range remote.ToolVars {
		if v := os.Getenv(k); v != "" {
			hc.Env[k] = v
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if !preflight(ctx, os.Stdout, hc, token) {
		if first && runningInstalled() {
			removeBinary() // the line fetches it again; a host that did not join keeps nothing
		}
		return errors.New("not joined: fix the FAIL lines and run the invite line again")
	}
	if err := hc.Register(ctx, token, false); err != nil {
		return fmt.Errorf("the hub did not take the host: %w", err)
	}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	if err := hc.Save(p.conf); err != nil {
		return err
	}
	_ = os.Remove(p.state)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if *noService {
		fmt.Printf("registered as %s (%s); it is connected while `pumasi agent` runs here\n", hc.Name, hc.Kind)
		return nil
	}
	how, note, err := installService(p, exe)
	if err != nil {
		return fmt.Errorf("registered, but the agent could not be started: %w", err)
	}
	st, ok := linkState{}, false
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if st, ok = readLinkState(p); ok && st.Connected {
			break
		}
	}
	fmt.Println()
	if !ok || !st.Connected {
		why := "the agent has not reported yet"
		if ok {
			why = st.Why
		}
		return fmt.Errorf("registered as %s, but the agent is not connected: %s\nsee %s, then `pumasi doctor`", hc.Name, why, p.log)
	}
	lends := "what it has free"
	if hc.CPUs > 0 || hc.Mem > 0 {
		lends = "at most " + strings.Join(limits(hc), " and ")
	}
	fmt.Printf("joined as %s (%s): lends %s, runs as %s\n", hc.Name, hc.Kind, lends, how)
	if kindWhy != "" {
		fmt.Println(kindWhy)
	}
	if note != "" {
		fmt.Println(note)
	}
	fmt.Println("`pumasi doctor` checks the connection, `pumasi leave` removes everything.")
	return nil
}

// defaultKind is what a host is when the line does not say: a machine someone
// sits at is a desktop. It also returns the line that tells the person so.
func defaultKind() (kind, why string) {
	const server = "it joined as a server: commands are placed here whenever there is room; if someone works on this machine, run the line again with --desktop"
	const desktop = "it joined as a desktop (%s): it takes nothing new while someone is at it; if nobody works here, run the line again with --server"
	switch runtime.GOOS {
	case "darwin":
		return "desktop", fmt.Sprintf(desktop, "a Mac")
	}
	if screen := screenSession(); screen != "" {
		return "desktop", fmt.Sprintf(desktop, "it has a screen session, "+screen)
	}
	return "server", server
}

// screenSession names a graphical session on this Linux machine ("" = none):
// an X or Wayland socket. WSL with its desktop integration has one too, and a
// WSL host is someone's desktop.
func screenSession() string {
	for _, pat := range []string{"/tmp/.X11-unix/X*", filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "wayland-*"), "/run/user/*/wayland-*", "/mnt/wslg/runtime-dir/wayland-*"} {
		if m, _ := filepath.Glob(pat); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

// preflight checks one thing after the other and names what failed. token ""
// asks as a host that has already joined.
func preflight(ctx context.Context, w io.Writer, hc join.HostConfig, token string) bool {
	all := true
	say := func(ok bool, format string, a ...any) bool {
		mark := "ok   "
		if !ok {
			mark, all = "FAIL ", false
		}
		fmt.Fprintf(w, "%s %s\n", mark, fmt.Sprintf(format, a...))
		return ok
	}
	network := func() {
		host, _, err := net.SplitHostPort(hc.Hub)
		if err != nil {
			say(false, "hub address %q: want host:port", hc.Hub)
			return
		}
		if net.ParseIP(host) == nil {
			if _, err := net.DefaultResolver.LookupHost(ctx, host); err != nil {
				say(false, "resolve %s: this host's DNS does not know the name — use the hub's IP address in the invite line", host)
				return
			}
		}
		say(true, "resolve %s", host)
		began := time.Now()
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", hc.Hub)
		if err != nil {
			say(false, "tcp %s: %s — is `pumasi up` running there, and can this host reach that address and port (firewall, VPN)?", hc.Hub, tcpWhy(err))
			return
		}
		conn.Close()
		say(true, "tcp %s (%s)", hc.Hub, time.Since(began).Round(time.Millisecond))
		if err := hc.CheckPin(ctx); err != nil {
			if errors.Is(err, join.ErrPin) {
				say(false, "hub certificate: %s shows another key than the invite — copy the line from `pumasi invite` again", hc.Hub)
			} else {
				say(false, "hub certificate: no TLS answer from %s (%v) — is that port really pumasi's port?", hc.Hub, err)
			}
			return
		}
		say(true, "hub certificate matches the invite")
		err = hc.Register(ctx, token, true)
		var ref *join.Refused
		switch {
		case err == nil && token == "":
			say(true, "the hub knows this host as %s", hc.Name)
		case err == nil:
			say(true, "token accepted, the name %s is free", hc.Name)
		case errors.As(err, &ref) && ref.Code == 401 && token == "":
			say(false, "membership: %s — run the invite line again (`pumasi invite` at the hub)", ref.Why)
		case errors.As(err, &ref) && ref.Code == 401:
			say(false, "token: %s — run `pumasi invite` at the hub again", ref.Why)
		case errors.As(err, &ref) && ref.Code == 409:
			say(false, "name: %s", ref.Why)
		default:
			say(false, "hub: %v", err)
		}
	}
	network()
	note := func(format string, a ...any) { fmt.Fprintf(w, "note  %s\n", fmt.Sprintf(format, a...)) }
	if v, err := exec.Command("git", "--version").Output(); err != nil {
		say(false, "git: not installed (or not in PATH); the working trees arrive through it")
	} else {
		say(true, "%s", strings.TrimSpace(string(v)))
	}
	home, _ := os.UserHomeDir()
	if h := (&remote.Host{Root: workDir(paths(), hc), Private: baseDir(), OpenHome: hc.OpenHome, Log: slog.New(slog.DiscardHandler)}); h.Unconfined() != "" {
		note("commands could write anywhere in this user's home: %s", h.Unconfined())
	} else {
		say(true, "commands can write in this user's home only to their checkout and tool caches")
	}
	if free := diskFree(home); free > 0 && free < 10<<30 {
		say(false, "disk: %s free in %s; checkouts and build output need at least 10 GB", hub.GB(free), home)
	} else {
		say(true, "disk: %s free", hub.GB(free))
	}
	preflightHost(ctx, say, note)
	return all
}

func tcpWhy(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "no answer (timeout)"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}

func lastLineOf(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}

// runDoctor repeats join's checks on a joined host and adds how the agent is doing.
func runDoctor(args []string) error {
	if err := flag.NewFlagSet("pumasi doctor", flag.ContinueOnError).Parse(args); err != nil {
		return err
	}
	p := paths()
	hc, err := join.LoadHostConfig(p.conf)
	if err != nil {
		return fmt.Errorf("this host has not joined a hub (%s is missing); `pumasi invite` at the hub prints the line to run here", p.conf)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ok := preflight(ctx, os.Stdout, hc, "")
	mark := func(good bool) string {
		if good {
			return "ok   "
		}
		ok = false
		return "FAIL "
	}
	if running, how := serviceRunning(p); hc.ByHand {
		fmt.Printf("%s agent: you keep `pumasi agent` running yourself (join --no-service)\n", mark(true))
	} else if running {
		fmt.Printf("%s agent runs as %s\n", mark(true), how)
	} else {
		fmt.Printf("%s agent: not running (%s) — run the invite line again to start it; its log is %s\n", mark(false), how, p.log)
	}
	st, have := readLinkState(p)
	switch {
	case have && st.Connected:
		fmt.Printf("%s connected to %s since %s\n", mark(true), hc.Hub, st.At.Local().Format("01-02 15:04:05"))
	case have:
		fmt.Printf("%s not connected since %s: %s\n", mark(false), st.At.Local().Format("01-02 15:04:05"), st.Why)
	default:
		fmt.Printf("%s the agent has not reported a connection yet\n", mark(false))
	}
	if !ok {
		return errors.New("something is wrong on this host (see FAIL above)")
	}
	return nil
}

// openRuns are the runs of this host whose shell still lives.
func openRuns(work string) (ids []string, end func()) {
	h := &remote.Host{Root: work, OpenHome: true, Log: slog.New(slog.DiscardHandler)}
	h.Sample() // ends the records of those that are gone
	for _, r := range h.State().Runs {
		if r.EndedAt == nil {
			ids = append(ids, r.ID+"  "+strings.Join(r.Shown(), " "))
		}
	}
	return ids, h.StopAll
}

// runLeave removes this host from its hub and everything pumasi put here.
func runLeave(args []string) error {
	fs := flag.NewFlagSet("pumasi leave", flag.ContinueOnError)
	force := fs.Bool("force", false, "also stop the commands that are running")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p := paths()
	hc, err := join.LoadHostConfig(p.conf)
	if err != nil {
		return fmt.Errorf("this machine has not joined a hub (%s is missing)", p.conf)
	}
	up, end := openRuns(workDir(p, hc))
	if len(up) > 0 && !*force {
		return fmt.Errorf("%d commands are still running:\n  %s\nnothing was removed; `pumasi leave --force` stops them too", len(up), strings.Join(up, "\n  "))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	told := "the hub forgot this host"
	if err := hc.Leave(ctx); err != nil {
		told = fmt.Sprintf("the hub could not be told (%v); `pumasi hosts rm %s` there does it", err, hc.Name)
	}
	stopService(p, true)
	end()
	if hc.Work != "" { // someone may have named a directory with other things in it
		for _, r := range (&remote.Host{Root: hc.Work, Log: slog.New(slog.DiscardHandler)}).Repos() {
			_ = remote.RemoveTree(r)
		}
		for _, d := range []string{"runs", "locks", "queue"} {
			_ = remote.RemoveTree(filepath.Join(hc.Work, d))
		}
		_ = os.Remove(hc.Work)
	}
	fmt.Printf("left: agent stopped, %s; %s\n", removeFiles(p), told)
	return nil
}

func limits(hc join.HostConfig) (out []string) {
	if hc.CPUs > 0 {
		out = append(out, fmt.Sprintf("%g cores", hc.CPUs))
	}
	if hc.Mem > 0 {
		out = append(out, hub.GB(hc.Mem)+" of memory")
	}
	return out
}

func parseBytes(s string) (int64, error) { return remote.ParseBytes(s) }
