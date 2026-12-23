package remote

import (
	"errors"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// adopt: what the command detaches (setsid) comes to this process when its
// parent ends, not to init, and so is found and ended with the run.
func adopt() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

// reaped goes in front of a command, for init's other duty: a process that
// ended stays, as a zombie, until its parent asks how. The supervisor cannot
// ask for all of its children, some are waited for elsewhere in it. Without
// this a test that stops a daemon and looks whether it is gone fails here.
func reaped() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return []string{exe, "reap"}
}

// reap is `pumasi reap COMMAND...`: it runs the command, sees off whatever
// else ends below it, and ends as the command does. What is left then goes to
// the supervisor.
func reap(argv []string) (int, error) {
	if len(argv) == 0 {
		return 0, errors.New("reap: no command")
	}
	adopt()
	// A signal to the run reaches the command by itself; this one waits for it.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	child, err := syscall.ForkExec(argv[0], argv, &syscall.ProcAttr{Env: os.Environ(), Files: []uintptr{0, 1, 2}})
	if err != nil {
		return 0, err
	}
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		switch {
		case err == syscall.EINTR || err == nil && pid != child:
			continue
		case err != nil:
			return 0, err
		case !ws.Signaled():
			return ws.ExitStatus(), nil
		case ws.Signal() == syscall.SIGKILL:
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL) // the supervisor tells this from an exit
		}
		return 128 + int(ws.Signal()), nil
	}
}
