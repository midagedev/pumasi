package meter

import (
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

func processes() (map[int]process, error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	ps := make(map[int]process, len(ks))
	for _, k := range ks {
		const zombie = 5
		if k.Proc.P_stat == zombie {
			continue
		}
		ps[int(k.Proc.P_pid)] = process{ppid: int(k.Eproc.Ppid), group: int(k.Eproc.Pgid),
			born: k.Proc.P_starttime.Sec*1e6 + int64(k.Proc.P_starttime.Usec)}
	}
	return ps, nil
}

// Runs measures the trees under roots. Memory is the sum of footprints (what
// Activity Monitor shows), which counts what processes share once for each.
func Runs(roots []int) (map[int]Usage, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	ps, err := processes()
	if err != nil {
		return nil, err
	}
	out := map[int]Usage{}
	for root, pids := range trees(ps, roots) {
		var cpu, mem uint64
		for _, pid := range pids {
			if ri, err := procRusage(pid); err == nil {
				cpu += ri.UserTime + ri.SystemTime + ri.ChildUserTime + ri.ChildSystemTime
				mem += ri.PhysFootprint
			}
		}
		out[root] = Usage{CPUUsec: machTimeUsec(cpu), Mem: int64(mem)}
	}
	return out, nil
}

// ReadHost: macOS has no PSI. The kernel's own memory pressure level closes
// the host; what others use of the CPU shows in the host's CPU time.
func ReadHost() (Host, error) {
	var h Host
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return h, err
	}
	h.Mem = int64(total)
	// The percentage of memory the kernel considers free for use (what `memory_pressure` prints).
	if level, err := unix.SysctlUint32("kern.memorystatus_level"); err == nil {
		h.MemAvail = int64(total) / 100 * int64(min(level, 100))
	}
	if level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level"); err == nil {
		switch level {
		case 2:
			h.Closed = "memory pressure (warning)"
		case 4:
			h.Closed = "memory pressure (critical)"
		}
	}
	h.InputIdle = inputIdle()
	h.CPUUsec, err = hostCPUUsec()
	return h, err
}

var hidIdleRE = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)

// inputIdle asks the HID system how long ago a key or the pointer moved.
func inputIdle() *time.Duration {
	out, err := exec.Command("/usr/sbin/ioreg", "-c", "IOHIDSystem", "-d", "4").Output()
	if err != nil {
		return nil
	}
	m := hidIdleRE.FindSubmatch(out)
	if m == nil {
		return nil
	}
	ns, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		return nil
	}
	d := time.Duration(ns)
	return &d
}
