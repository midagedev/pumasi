package meter

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Tree is every process of the run under root: its session, whatever process
// groups were made in it (`timeout` makes one), and all descendants.
func Tree(root int) []int {
	ps, err := processes()
	if err != nil {
		return nil
	}
	pids := trees(ps, []int{root})[root]
	in := map[int]bool{}
	for _, pid := range pids {
		in[pid] = true
	}
	for pid := range ps {
		if pid <= 1 { // getsid(0) and kill(0) mean the caller
			continue
		}
		if sid, err := unix.Getsid(pid); err == nil && sid == root && !in[pid] {
			pids = append(pids, pid)
		}
	}
	return pids
}

// Signal sends sig to the tree under root, without root itself and this
// process, and says whether there was anything.
func Signal(root int, sig syscall.Signal) bool {
	any := false
	for _, pid := range Tree(root) {
		if pid > 1 && pid != os.Getpid() && pid != root {
			any = true
			_ = syscall.Kill(pid, sig)
		}
	}
	return any
}

// KillOthers kills everything of this process's session but itself, and waits
// for it to go.
func KillOthers() {
	for range 50 {
		if !Signal(os.Getpid(), syscall.SIGKILL) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
