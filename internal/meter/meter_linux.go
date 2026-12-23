package meter

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const tick = 1e6 / 100 // microseconds of one clock tick (USER_HZ is 100 on every Linux Go runs on)

type stat struct {
	process
	usec uint64
	mem  int64
}

// parseStat reads /proc/<pid>/stat: "pid (comm) state ppid pgrp session …".
// comm may hold spaces and parentheses.
func parseStat(s string) (st stat, ok bool) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return st, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 22 || f[0] == "Z" {
		return st, false
	}
	n := func(i int) int64 { v, _ := strconv.ParseInt(f[i], 10, 64); return v }
	st.ppid, st.group, st.born = int(n(1)), int(n(3)), n(19)
	st.usec = uint64(n(11)+n(12)+n(13)+n(14)) * tick // its own and that of children it waited for
	st.mem = n(21) * int64(os.Getpagesize())
	return st, true
}

func stats() (map[int]stat, error) {
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	all := map[int]stat{}
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if b, err := os.ReadFile(filepath.Join("/proc", d.Name(), "stat")); err == nil {
			if st, ok := parseStat(string(b)); ok {
				all[pid] = st
			}
		}
	}
	return all, nil
}

func processes() (map[int]process, error) {
	all, err := stats()
	ps := map[int]process{}
	for pid, st := range all {
		ps[pid] = st.process
	}
	return ps, err
}

// own is the memory of a process that is not a file's: a model it maps is
// cache, which the kernel takes back when it is short.
func own(pid int) (int64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, false
	}
	return parseOwn(string(b))
}

func parseOwn(status string) (sum int64, ok bool) {
	for _, line := range strings.Split(status, "\n") {
		if f := strings.Fields(line); len(f) > 1 && (f[0] == "RssAnon:" || f[0] == "RssShmem:") {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			sum, ok = sum+n<<10, true
		}
	}
	return sum, ok
}

// Runs measures the trees under roots. Memory is the sum over the processes,
// which counts what they share once for each.
func Runs(roots []int) (map[int]Usage, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	all, err := stats()
	if err != nil {
		return nil, err
	}
	ps := map[int]process{}
	for pid, st := range all {
		ps[pid] = st.process
	}
	out, card := map[int]Usage{}, unifiedMem()
	for root, pids := range trees(ps, roots) {
		var u Usage
		for _, pid := range pids {
			u.CPUUsec += all[pid].usec
			u.Mem += card[pid]
			if m, ok := own(pid); ok {
				u.Mem += m
			} else {
				u.Mem += all[pid].mem
			}
		}
		out[root] = u
	}
	return out, nil
}

// ReadHost reads /proc. Pressure is left out where the kernel has none (PSI off).
func ReadHost() (Host, error) {
	var h Host
	mi, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return h, err
	}
	h.Mem, h.MemAvail = parseMeminfo(string(mi))
	if h.Mem == 0 {
		return h, errors.New("/proc/meminfo: no MemTotal")
	}
	st, err := os.ReadFile("/proc/stat")
	if err != nil {
		return h, err
	}
	h.CPUUsec = parseBusy(string(st))
	for _, res := range []string{"cpu", "memory", "io"} {
		if b, err := os.ReadFile("/proc/pressure/" + res); err == nil {
			if v, err := parsePressure(string(b)); err == nil {
				if h.Pressure == nil {
					h.Pressure = map[string]float64{}
				}
				h.Pressure[res] = v
			}
		}
	}
	if p, ok := h.Pressure["memory"]; ok {
		h.Pressure["memory"] = shortage(p, h.Mem, h.MemAvail)
	}
	h.InputIdle = inputIdle()
	return h, nil
}

// shortage is the memory pressure that says something about the machine. The
// kernel's number also counts processes that wait only for the limit of their
// own cgroup: one download service with MemoryHigh=4G kept a machine with 230
// GB available at 40%.
func shortage(pressure float64, total, avail int64) float64 {
	if avail > total/4 {
		return 0
	}
	return pressure
}

func parseMeminfo(s string) (total, avail int64) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n << 10
		case "MemAvailable:":
			avail = n << 10
		}
	}
	return total, avail
}

// parseBusy is the first line of /proc/stat without idle and iowait. guest
// time is within user time already.
func parseBusy(s string) uint64 {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	var busy uint64
	for i, v := range f {
		if i == 0 || i == 4 || i == 5 || i > 8 {
			continue
		}
		n, _ := strconv.ParseUint(v, 10, 64)
		busy += n * tick
	}
	return busy
}

// parsePressure is avg10 of the "some" line.
func parsePressure(s string) (float64, error) {
	for _, f := range strings.Fields(s) {
		if v, ok := strings.CutPrefix(f, "avg10="); ok {
			return strconv.ParseFloat(v, 64) // the "some" line comes first
		}
	}
	return 0, fmt.Errorf("no avg10 in %q", s)
}

var idle struct {
	sync.Mutex
	at  time.Time
	val *time.Duration
}

// inputIdle asks logind about the graphical sessions at this machine's own
// screen. Without one (a server, WSL) nothing is known. Asked a few times a minute.
func inputIdle() *time.Duration {
	idle.Lock()
	defer idle.Unlock()
	if time.Since(idle.at) < 20*time.Second {
		return idle.val
	}
	idle.at, idle.val = time.Now(), nil
	out, err := exec.Command("loginctl", "list-sessions", "--no-legend").Output()
	if err != nil {
		return nil
	}
	var shown []string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			if s, err := exec.Command("loginctl", "show-session", f[0], "-p", "Type", "-p", "Active", "-p", "Remote", "-p", "IdleHint", "-p", "IdleSinceHint").Output(); err == nil {
				shown = append(shown, string(s))
			}
		}
	}
	idle.val = sessionsIdle(shown, time.Now())
	return idle.val
}

// sessionsIdle reads `loginctl show-session` outputs: the shortest idle time
// among the active graphical sessions at the local screen. A desktop sets
// IdleHint only after minutes without input; until then the person counts as
// there right now.
func sessionsIdle(shown []string, now time.Time) *time.Duration {
	var best *time.Duration
	for _, s := range shown {
		kv := map[string]string{}
		for _, line := range strings.Split(s, "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				kv[k] = v
			}
		}
		if (kv["Type"] != "x11" && kv["Type"] != "wayland" && kv["Type"] != "mir") || kv["Active"] != "yes" || kv["Remote"] == "yes" {
			continue
		}
		d := time.Duration(0)
		if kv["IdleHint"] == "yes" {
			if usec, err := strconv.ParseInt(kv["IdleSinceHint"], 10, 64); err == nil && usec > 0 {
				d = max(0, now.Sub(time.UnixMicro(usec)))
			}
		}
		if best == nil || d < *best {
			best = &d
		}
	}
	return best
}
