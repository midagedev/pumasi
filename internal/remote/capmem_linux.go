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

// capMem is the front of a command that systemd puts in a cgroup of its own
// with a memory limit: the kernel ends it at once, before the machine is
// short. Without systemd the supervisor looks twice a second.
func (h *Host) capMem(limit int64) []string {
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
		if out, err := exec.Command(a[0], append(a[1:], "-p", "MemoryMax=64M", "true")...).CombinedOutput(); err != nil {
			h.Log.Info("no memory limit by the kernel; it is looked at twice a second", "err", err, "out", string(out))
			return
		}
		scope.argv = a
	})
	if scope.argv == nil {
		return nil
	}
	n := strconv.FormatInt(limit, 10)
	return append(append([]string(nil), scope.argv...), "-p", "MemoryMax="+n, "-p", "MemorySwapMax=0", "--")
}
