package meter

import (
	"encoding/binary"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB

// KillGroup kills what else is in this process's group, and waits for it to go.
func KillGroup() {
	for range 50 {
		left := false
		ps, _ := unix.SysctlKinfoProcSlice("kern.proc.pgrp", syscall.Getpgrp())
		for _, p := range ps {
			if pid := int(p.Proc.P_pid); pid != os.Getpid() && p.Proc.P_stat != zombie {
				left = true
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if !left {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Load is the one-minute load average.
func Load() float64 {
	b, err := unix.SysctlRaw("vm.loadavg") // struct loadavg: three uint32, then a long to divide by
	if err != nil || len(b) < 24 {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b)) / float64(binary.LittleEndian.Uint64(b[16:]))
}
