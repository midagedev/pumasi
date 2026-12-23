package remote

import (
	"os"
	"os/exec"
	"strconv"
	"sync"
)

var scope struct {
	sync.Once
	argv []string
}

// capRun is the front of a command that systemd puts in a cgroup of its own
// with a memory limit: the kernel ends it at once, before the machine is
// short. So it is for the cores, which cargo and others then count as theirs. Without systemd the supervisor looks twice a second.
func (h *Host) capRun(mem int64, cpus float64) []string {
	scope.Do(func() {
		a := []string{"systemd-run", "--scope", "--quiet", "--collect"}
		if os.Getuid() != 0 {
			a = append(a, "--user")
			for _, k := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
				if v := os.Getenv(k); v != "" {
					a = append([]string{k + "=" + v}, a...)
				}
			}
			a = append([]string{"env"}, a...)
		}
		if out, err := exec.Command(a[0], append(a[1:], "-p", "MemoryMax=64M", "-p", "CPUQuota=100%", "true")...).CombinedOutput(); err != nil {
			h.Log.Info("no memory limit by the kernel; it is looked at twice a second", "err", err, "out", string(out))
			return
		}
		scope.argv = a
	})
	if scope.argv == nil {
		return nil
	}
	a := append([]string(nil), scope.argv...)
	if mem > 0 {
		a = append(a, "-p", "MemoryMax="+strconv.FormatInt(mem, 10), "-p", "MemorySwapMax=0")
	}
	if cpus > 0 {
		a = append(a, "-p", "CPUQuota="+strconv.Itoa(int(cpus*100))+"%")
	}
	return append(a, "--")
}
