//go:build darwin || linux

package remote

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/midagedev/pumasi/internal/meter"
)

// spec is what a run's supervisor needs to know: spec.json in the run's directory.
type spec struct {
	ID         string              `json:"id"`
	Root       string              `json:"root"` // Host.Root
	Top        string              `json:"top"`  // the checkout
	At         string              `json:"at"`   // where in it the command runs
	First      string              `json:"first,omitempty"`
	Argv       []string            `json:"argv"`
	Get        []string            `json:"get,omitempty"`
	Wrap       []string            `json:"wrap,omitempty"` // put in front of each command: confinement
	Cap        []string            `json:"cap,omitempty"`  // in front of that: the kernel's memory limit
	MemLimit   int64               `json:"memLimit,omitempty"`
	Class      int                 `json:"class"`
	Exclusive  *Locks              `json:"exclusive,omitempty"`
	Uses       map[string]Resource `json:"uses,omitempty"`
	Always     Waits               `json:"always"`
	Pause      bool                `json:"pause,omitempty"`
	KnownLocks []string            `json:"knownLocks,omitempty"`
	GiveUp     *time.Time          `json:"giveUp,omitempty"`
	Hold       *Hold               `json:"hold,omitempty"`
}

// phase is phase.json: where a run is now.
type phase struct {
	Phase string    `json:"phase"` // PhaseFirst, PhaseWaiting, PhaseMain
	Why   string    `json:"why,omitempty"`
	Since time.Time `json:"since"`
}

const (
	PhaseFirst   = "first"
	PhaseWaiting = "waiting"
	PhaseMain    = "main"
)

// outcome is done.json, written before the exit code.
type outcome struct {
	Exit    int        `json:"exit"`
	BusySec float64    `json:"busySec"` // both commands, without the waiting
	MainSec float64    `json:"mainSec"`
	CPUSec  float64    `json:"cpuSec"`
	Peak    int64      `json:"peak"` // of the largest process
	Load    [2]float64 `json:"load"` // the machine's load average as the main command began and ended
	OverMem bool       `json:"overMem,omitempty"`
}

type supervisor struct {
	spec
	dir     string
	stopped chan struct{} // closed at the first signal
	watch   watch
	out     outcome
	ticket  *os.File
	held    []*os.File
	alone   *os.File // the machine for this run alone
	hold    *os.File // a share of Hold
	ports   *os.File
	now     string // the phase
}

// Supervise is `pumasi supervise DIR`: the one process that sees a run
// through. It holds the slot's lock (fd 3), runs the first command, waits for
// what the main one needs, holds that while it runs, packs the files to bring
// back, and leaves the exit code. No agent and no hub is needed for any of it.
func Supervise(args []string) error {
	if len(args) != 1 {
		return errors.New("supervise: one directory")
	}
	adopt()
	syscall.CloseOnExec(3) // what the command leaves behind must not keep the slot
	s := &supervisor{dir: args[0], stopped: make(chan struct{}), watch: watch{}}
	var err error
	if s.spec, err = readJSON[spec](filepath.Join(s.dir, "spec.json")); err != nil {
		return err
	}
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		<-sig
		close(s.stopped)
		meter.Signal(os.Getpid(), syscall.SIGTERM) // those in groups of their own did not get it
		for range sig {
		}
	}()
	s.out.Exit = s.run()
	meter.KillOthers() // before the locks go: something left behind may still use the card
	s.release()
	if len(s.Get) > 0 {
		if err := s.pack(); err != nil {
			s.say("the files to bring back were not kept: %v", err)
		}
	}
	if err := writeJSON(filepath.Join(s.dir, "done.json"), s.out); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, "exit.tmp")
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(s.out.Exit)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "exit"))
}

// Inner runs the commands a host starts itself with, and does not return from them.
func Inner(args []string) {
	if filepath.Base(os.Args[0]) == timeoutName {
		os.Exit(timeoutMain(args))
	}
	if len(args) == 0 {
		return
	}
	var err error
	switch args[0] {
	case "supervise":
		err = Supervise(args[1:])
	case "reap":
		var code int
		if code, err = reap(args[1:]); err == nil {
			os.Exit(code)
		}
	case "confined":
		err = Confined(args[1:])
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pumasi:", err)
		os.Exit(125)
	}
	os.Exit(0)
}

func (s *supervisor) say(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "pumasi: "+format+"\n", a...)
}

func (s *supervisor) run() int {
	if err := os.Chdir(s.At); err != nil {
		s.say("%v", err)
		return 125
	}
	if os.Getenv("PUMASI_PORT") == "" { // --env and host.yaml may name one
		port, f, err := takePorts(filepath.Join(s.Root, "locks"))
		if err != nil {
			s.say("no $PUMASI_PORT: %v", err)
		} else {
			s.ports = f // until this process ends
			os.Setenv("PUMASI_PORT", strconv.Itoa(port))
			_ = os.WriteFile(filepath.Join(s.dir, "port"), []byte(strconv.Itoa(port)), 0o600) // for Host.port
		}
	}
	if s.First != "" {
		if c := s.acquire(false); c != 0 {
			return c
		}
		s.phase(PhaseFirst, "")
		code, _ := s.command([]string{"/bin/sh", "-c", s.First}, nil)
		meter.KillOthers()
		s.release()
		if code != 0 {
			s.say("the first command ended with %d; the main one was not started", code)
			return code
		}
	}
	if c := s.acquire(true); c != 0 {
		return c
	}
	s.phase(PhaseMain, "")
	env := map[string]string{}
	for _, r := range s.Uses {
		maps.Copy(env, r.Env)
	}
	s.out.Load[0] = meter.Load()
	code, sec := s.command(s.Argv, env)
	s.out.Load[1], s.out.MainSec = meter.Load(), sec
	return code
}

func (s *supervisor) phase(p, why string) {
	s.now = p
	_ = writeJSON(filepath.Join(s.dir, "phase.json"), phase{Phase: p, Why: why, Since: time.Now()})
}

// acquire waits until the run may use the machine and, for the main command,
// has what it asked for. Not 0: the exit code of a run that ends here.
func (s *supervisor) acquire(main bool) int {
	last, said := "", time.Time{}
	for i := 0; ; i++ {
		why, err := s.try(main)
		if err != nil {
			why = err.Error()
		}
		if why == "" {
			s.dropTicket()
			return 0
		}
		if i == 0 {
			s.takeTicket(main)
			continue // now with a place in the line
		}
		s.phase(PhaseWaiting, why)
		// Without the numbers in it: a line for each new reason, and one a minute.
		if what, _, _ := strings.Cut(why, ","); what != last || time.Since(said) > time.Minute {
			s.say("waiting: %s", why)
			last, said = what, time.Now()
		}
		code := 0
		if s.GiveUp != nil && time.Now().After(*s.GiveUp) {
			s.say("not started within --wait: %s", why)
			code = ExitWaited
		}
		select {
		case <-s.stopped:
			code = 143
		default:
		}
		if code != 0 {
			s.release()
			s.dropTicket()
			return code
		}
		select {
		case <-s.stopped:
		case <-time.After(time.Second):
		}
	}
}

func (s *supervisor) lockPath(name string) string { return filepath.Join(s.Root, "locks", name) }

// sign writes into a lock of pumasi's own who has it.
func (s *supervisor) sign(f *os.File) { _ = os.WriteFile(f.Name(), []byte(s.ID), 0o600) }

func (s *supervisor) holder(name string) string {
	if b, err := os.ReadFile(s.lockPath(name)); err == nil && len(b) > 0 {
		return string(b)
	}
	return "another command"
}

// try takes all or nothing, except the machine itself: a run whose turn it
// is to have it alone keeps others from starting while those there finish.
func (s *supervisor) try(main bool) (why string, err error) {
	defer func() {
		if why != "" || err != nil {
			s.drop()
		}
	}()
	exclusive := main && s.Exclusive != nil
	if w := s.before(main); w != "" {
		s.dropAlone()
		return w, nil
	}
	mine := filepath.Join(s.dir, "active")
	if exclusive {
		if s.alone == nil {
			f, w, err := takeLock(s.lockPath("machine"))
			if err != nil || w != "" {
				return orWhy(w, s.holder("machine")+" has this machine to itself"), err
			}
			s.alone = f
			s.sign(f)
		}
		// Each run marks itself active first and then looks whether the machine
		// is taken, and this one the other way round: one of two sees the other.
		if ids := s.active(mine); len(ids) > 0 {
			return "for the machine to itself: " + strings.Join(ids, ", ") + " must end first", nil
		}
	}
	f, _, err := takeLock(mine)
	if err != nil || f == nil {
		return "", errors.Join(err, errors.New("its own lock is taken"))
	}
	s.held = append(s.held, f)
	if !exclusive {
		if is, _ := lockBusy(s.lockPath("machine")); is {
			return s.holder("machine") + " has this machine to itself", nil
		}
	}
	if w := s.watch.busy(s.Always); w != "" {
		return w, nil
	}
	if !main {
		return s.takeHold()
	}
	if exclusive {
		if w, err := s.take(*s.Exclusive); w != "" || err != nil {
			return w, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Uses)) {
		r := s.Uses[name]
		got := false
		for i := range r.Count {
			f, w, err := takeLock(s.lockPath(name + "-" + strconv.Itoa(i)))
			if err != nil {
				return "", err
			}
			if w == "" {
				s.held, got = append(s.held, f), true
				s.sign(f)
				break
			}
		}
		if !got {
			return name + " is in use by " + s.holder(name+"-0"), nil
		}
		if w, err := s.take(r.Locks); w != "" || err != nil {
			return orWhy(w, name+": "+w), err
		}
	}
	return s.takeHold()
}

func orWhy(is, say string) string {
	if is == "" {
		return ""
	}
	return say
}

func (s *supervisor) take(l Locks) (string, error) {
	if w := s.watch.busy(l.Waits); w != "" {
		return w, nil
	}
	for _, p := range l.Locks {
		f, w, err := takeLock(p)
		if err != nil || w != "" {
			return w, err
		}
		s.held = append(s.held, f)
	}
	return "", nil
}

// active are the runs whose command goes on now.
func (s *supervisor) active(mine string) (ids []string) {
	files, _ := filepath.Glob(filepath.Join(s.Root, "runs", "*", "active"))
	for _, p := range files {
		if is, _ := lockBusy(p); is && p != mine {
			ids = append(ids, filepath.Base(filepath.Dir(p)))
		}
	}
	return ids
}

func (s *supervisor) drop() {
	s.dropHold()
	for _, f := range s.held {
		f.Close()
	}
	s.held = nil
}

func (s *supervisor) dropAlone() {
	if s.alone != nil {
		s.alone.Close()
		s.alone = nil
	}
}

func (s *supervisor) release() { s.drop(); s.dropAlone() }

// The line of the runs that wait: a file each in queue/, named so that they
// sort by class and then by time, saying what it waits for, and locked by the
// run, so that one whose run is gone counts for nothing.
type ticket struct {
	Exclusive bool     `json:"exclusive"`
	Uses      []string `json:"uses"`
}

func (s *supervisor) takeTicket(main bool) {
	t := ticket{Exclusive: main && s.Exclusive != nil}
	if main {
		t.Uses = slices.Sorted(maps.Keys(s.Uses))
	}
	if !t.Exclusive && len(t.Uses) == 0 {
		return // it only waits for the machine to be let go; so do all, together
	}
	p := filepath.Join(s.Root, "queue", fmt.Sprintf("%d-%d-%s", s.Class, time.Now().UnixNano(), s.ID))
	if err := writeJSON(p, t); err == nil {
		s.ticket, _, _ = takeLock(p)
	}
}

func (s *supervisor) dropTicket() {
	if s.ticket != nil {
		_ = os.Remove(s.ticket.Name())
		s.ticket.Close()
		s.ticket = nil
	}
}

// before names the runs whose turn comes before this one's.
func (s *supervisor) before(main bool) string {
	files, _ := filepath.Glob(filepath.Join(s.Root, "queue", "*-r-*"))
	slices.Sort(files)
	for _, p := range files {
		if s.ticket != nil && p >= s.ticket.Name() {
			break
		}
		t, err := readJSON[ticket](p)
		if err != nil {
			continue
		}
		if is, _ := lockBusy(p); !is {
			if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > time.Minute {
				_ = os.Remove(p)
			}
			continue
		}
		_, id, _ := strings.Cut(filepath.Base(p), "-r-")
		id = "r-" + strings.TrimSuffix(id, ".tmp")
		if t.Exclusive || (main && s.Exclusive != nil) {
			return id + " is before this one in the line for the machine"
		}
		for _, u := range t.Uses {
			if _, ok := s.Uses[u]; ok && main {
				return id + " is before this one in the line for " + u
			}
		}
	}
	return ""
}

// command runs one of the two commands and returns its exit code as a shell would.
func (s *supervisor) command(argv []string, env map[string]string) (code int, sec float64) {
	bin, err := exec.LookPath(argv[0])
	if err != nil && !errors.Is(err, exec.ErrDot) {
		if errors.Is(err, fs.ErrPermission) {
			s.say("%s: not executable", argv[0])
			return 126, 0
		}
		s.say("%s: not found on this host (PATH=%s)", argv[0], os.Getenv("PATH"))
		return 127, 0
	}
	argv = slices.Concat(s.Cap, reaped(), s.Wrap, []string{bin}, argv[1:])
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	select {
	case <-s.stopped:
		return 143, 0
	default:
	}
	began := time.Now()
	if err := cmd.Start(); err != nil {
		s.say("%v", err)
		return 126, 0
	}
	ended, guarded, rested := make(chan struct{}), make(chan struct{}), make(chan time.Duration, 1)
	if s.Pause {
		go func() { rested <- s.pauser(ended) }()
	} else {
		rested <- 0
	}
	go func() {
		defer close(guarded)
		if s.MemLimit > 0 {
			s.guardMem(cmd.Process.Pid, ended)
		}
	}()
	_ = cmd.Wait()
	close(ended)
	<-guarded
	sec = (time.Since(began) - <-rested).Seconds()
	s.out.BusySec += sec
	s.out.CPUSec += (cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()).Seconds()
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		s.out.Peak = max(s.out.Peak, maxRSS(ru))
	}
	ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ws.Signaled() {
		return ws.ExitStatus(), sec
	}
	if ws.Signal() == syscall.SIGKILL && s.MemLimit > 0 && !s.out.OverMem {
		s.say("the command was killed; its memory limit is %s", sizeText(s.MemLimit))
	}
	return 128 + int(ws.Signal()), sec
}

// guardMem ends the command when its processes together use more than the
// limit. Where the kernel has a limit of its own (Cap), that one is quicker.
func (s *supervisor) guardMem(pid int, ended <-chan struct{}) {
	for {
		select {
		case <-ended:
			return
		case <-time.After(500 * time.Millisecond):
		}
		us, err := meter.Runs([]int{pid})
		if err != nil {
			continue
		}
		if u := us[pid]; u.Mem > s.MemLimit {
			s.out.OverMem = true
			s.say("stopped: it uses %s of memory, and its limit is %s (--mem, or max_mem of the host)", sizeText(u.Mem), sizeText(s.MemLimit))
			meter.KillOthers()
			return
		}
	}
}

func sizeText(b int64) string { return fmt.Sprintf("%.1f GB", float64(b)/(1<<30)) }

// pack keeps the files of Get, while the slot is still this run's. Nothing
// outside the checkout is read, wherever links lead.
func (s *supervisor) pack() error {
	root, err := os.OpenRoot(s.Top)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := os.OpenFile(filepath.Join(s.dir, "files.tar"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := tar.NewWriter(f)
	tree := root.FS()
	done := map[string]bool{}
	for _, g := range s.Get {
		names, err := fs.Glob(tree, path.Clean(g))
		if err != nil {
			return fmt.Errorf("%s: %w", g, err)
		}
		if _, err := root.Lstat(g); err == nil && len(names) == 0 {
			names = []string{path.Clean(g)} // a name with a bracket in it, or a dangling link
		}
		for _, n := range names {
			err := fs.WalkDir(tree, n, func(p string, d fs.DirEntry, err error) error {
				if err != nil || done[p] {
					return err
				}
				if InGit(p) { // * takes it too, and a checkout's own is of no use elsewhere
					if d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				done[p] = true
				return packOne(w, root, p)
			})
			if err != nil {
				return err
			}
		}
	}
	return w.Close()
}

func packOne(w *tar.Writer, root *os.Root, p string) error {
	fi, err := root.Lstat(p)
	if err != nil {
		return err
	}
	link := ""
	if fi.Mode()&fs.ModeSymlink != 0 {
		if link, err = root.Readlink(p); err != nil {
			return err
		}
	} else if !fi.Mode().IsRegular() && !fi.IsDir() {
		return nil // a socket
	}
	h, err := tar.FileInfoHeader(fi, link)
	if err != nil {
		return err
	}
	h.Name, h.Uname, h.Gname, h.Uid, h.Gid = p, "", "", 0, 0
	if err := w.WriteHeader(h); err != nil || !fi.Mode().IsRegular() {
		return err
	}
	in, err := root.Open(p)
	if err != nil {
		return err
	}
	defer in.Close()
	// Something may still write to it: no more than the header said, and no less.
	n, err := io.Copy(w, io.LimitReader(in, fi.Size()))
	if err == nil && n < fi.Size() {
		err = fmt.Errorf("%s became shorter while it was read", p)
	}
	return err
}
