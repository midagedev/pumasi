//go:build darwin || linux

package remote

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/midagedev/pumasi/internal/meter"
)

// pauser stops the command while others have the machine (Rules.Pause) and
// lets it go on after. What someone may wait for is not stopped: a command
// with a resource or the machine to itself, one with a file open that says
// who has something (the locks of host.yaml), one that uses the card.
func (s *supervisor) pauser(ended <-chan struct{}) (paused time.Duration) {
	watch := watch{}
	var since time.Time // when it was stopped (zero = it runs)
	resume := func() {
		meter.Signal(os.Getpid(), syscall.SIGCONT)
		paused += time.Since(since)
		since = time.Time{}
	}
	for {
		select {
		case <-ended:
			if !since.IsZero() {
				resume()
			}
			return paused
		case <-s.stopped: // a stopped process does not see the TERM it got
			if !since.IsZero() {
				resume()
			}
			<-ended
			return paused
		case <-time.After(time.Second):
		}
		why := watch.busy(s.Always)
		if why != "" && since.IsZero() {
			if s.holdsSomething() {
				continue
			}
			since = time.Now()
			s.say("paused: %s", why)
			s.phase(s.now, "paused: "+why)
		}
		switch {
		case since.IsZero():
		case why == "":
			took := time.Since(since)
			resume()
			s.say("goes on after a pause of %s", Took(took))
			s.phase(s.now, "")
		default:
			meter.Signal(os.Getpid(), syscall.SIGSTOP) // again: one may have been born meanwhile
			if s.holdsSomething() {                    // it got the lock between the look and the stop
				resume()
			}
		}
	}
}

// holdsSomething: see pauser. Known on Linux only; elsewhere a command that
// takes a lock of host.yaml by itself is stopped with it.
func (s *supervisor) holdsSomething() bool {
	if s.now == PhaseMain && (s.Exclusive != nil || len(s.Uses) > 0) {
		return true
	}
	for _, pid := range meter.Tree(os.Getpid()) {
		if pid == os.Getpid() {
			continue
		}
		dir := "/proc/" + strconv.Itoa(pid) + "/fd"
		fds, _ := os.ReadDir(dir)
		for _, fd := range fds {
			to, err := os.Readlink(filepath.Join(dir, fd.Name()))
			if err != nil {
				continue
			}
			if waitedFor(to, s.KnownLocks) {
				return true
			}
		}
	}
	return false
}

// waitedFor: whether others may wait for the one who has this file open. Of
// cargo's two locks on its cache only the download lock counts, which it
// closes after use; .package-cache-mutate stays open for the whole build and
// keeps nobody but a cleaning from its work.
func waitedFor(file string, locks []string) bool {
	return slices.Contains(locks, file) || strings.HasSuffix(file, "/.package-cache") ||
		strings.HasPrefix(file, "/dev/nvidia") && file != "/dev/nvidiactl"
}

// knownLocks are all lock files host.yaml names.
func (r Rules) knownLocks() []string {
	all := slices.Concat(r.Always.WaitLocks, r.Exclusive.Locks, r.Exclusive.WaitLocks)
	for _, x := range r.Resources {
		all = slices.Concat(all, x.Locks.Locks, x.WaitLocks)
	}
	return all
}
