//go:build darwin || linux

package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// timeoutName is the name this program has in $PUMASI_TIMEOUT.
const timeoutName = "pumasi-timeout"

// linkTimeout makes the program $PUMASI_TIMEOUT names, in the run's directory.
func linkTimeout(exe, dir string) (string, error) {
	at := filepath.Join(dir, timeoutName)
	return at, os.Symlink(exe, at)
}

// timeoutMain is `timeout [-k SECS] SECS COMMAND...` as GNU's, its process
// group and exit codes included (124 the time was up, 137 it had to be killed,
// 125 its own failure), but for one thing: it counts the time it runs itself.
// A pause stops it along with the command, so the pause does not count.
func timeoutMain(args []string) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, timeoutName+": "+format+"\n", a...)
		return 125
	}
	var kill time.Duration
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		a, v, has := strings.Cut(args[0], "=")
		args = args[1:]
		if a == "--" {
			break
		}
		if a != "-k" && a != "--kill-after" {
			return fail("unknown option %s (it has -k, --kill-after)", a)
		}
		if !has {
			if len(args) == 0 {
				return fail("%s needs a time", a)
			}
			v, args = args[0], args[1:]
		}
		d, err := seconds(v)
		if err != nil {
			return fail("%v", err)
		}
		kill = d
	}
	if len(args) < 2 {
		return fail("usage: %s [-k SECS] SECS COMMAND...", timeoutName)
	}
	left, err := seconds(args[0])
	if err != nil {
		return fail("%v", err)
	}

	_ = syscall.Setpgid(0, 0) // the command's group, with this process at its head
	sig := make(chan os.Signal, 8)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	cmd := exec.Command(args[1], args[2:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fail("%v", err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return 127
		}
		return 126
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()

	const tick = 50 * time.Millisecond
	ticks := time.NewTicker(tick)
	defer ticks.Stop()
	counting, up, sent := left > 0, false, false
	send := func(s syscall.Signal) {
		sent = true
		_ = cmd.Process.Signal(s)
		_ = syscall.Kill(0, s) // comes back here, too
		_ = syscall.Kill(0, syscall.SIGCONT)
		left, counting = kill, kill > 0
	}
	for last := time.Now(); ; {
		select {
		case <-ended:
			ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
			switch {
			case up:
				return 124
			case ws.Signaled():
				return 128 + int(ws.Signal())
			}
			return ws.ExitStatus()
		case s := <-sig:
			if !sent {
				send(s.(syscall.Signal))
			}
		case <-ticks.C:
			now := time.Now()
			// A longer gap is one in which this process did not run.
			left -= min(now.Sub(last), 20*tick)
			last = now
			if !counting || left > 0 {
				continue
			}
			if sent {
				_ = syscall.Kill(0, syscall.SIGKILL) // this one as well: 137
			}
			up = true
			send(syscall.SIGTERM)
		}
	}
}

// seconds reads a time as timeout does: 900, 1.5, 15m.
func seconds(s string) (time.Duration, error) {
	unit := time.Second
	n := s
	if s != "" {
		if u, ok := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}[s[len(s)-1]]; ok {
			unit, n = u, s[:len(s)-1]
		}
	}
	f, err := strconv.ParseFloat(n, 64)
	if err != nil || !(f >= 0 && f < 1e8) {
		return 0, fmt.Errorf("%q is not a time", s)
	}
	return time.Duration(f * float64(unit)), nil
}
