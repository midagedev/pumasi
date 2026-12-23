//go:build darwin || linux

// Package meter measures a machine and the process trees of the runs on it.
package meter

import "time"

// Usage is what one run's processes use now, and the CPU time those that are
// there (and the children they waited for) have used so far.
type Usage struct {
	CPUUsec uint64
	Mem     int64
}

// Host is the machine as a whole.
type Host struct {
	Mem      int64 // physical memory
	MemAvail int64
	CPUUsec  uint64 // used by everything since boot
	// Pressure is avg10 of /proc/pressure "some", percent, by cpu|memory|io. nil on macOS.
	Pressure map[string]float64
	// Closed is the system's own sign that the machine is short right now. Empty = fine.
	Closed string
	// InputIdle: how long ago someone touched the keyboard or mouse. nil = not known.
	InputIdle *time.Duration
}

type process struct {
	ppid, group int // group: the process group (macOS) or session (Linux)
	born        int64
}

// trees sorts processes to the roots they belong to: the root's group, and
// every descendant of a member. A root is a run's shell, leader of its own
// session and process group.
func trees(ps map[int]process, roots []int) map[int][]int {
	children := map[int][]int{}
	groups := map[int][]int{}
	for pid, p := range ps {
		children[p.ppid] = append(children[p.ppid], pid)
		groups[p.group] = append(groups[p.group], pid)
	}
	out := map[int][]int{}
	for _, root := range roots {
		seen := map[int]bool{}
		queue := append([]int(nil), groups[root]...)
		if _, ok := ps[root]; ok {
			queue = append(queue, root)
		}
		for len(queue) > 0 {
			pid := queue[0]
			queue = queue[1:]
			if seen[pid] {
				continue
			}
			seen[pid] = true
			out[root] = append(out[root], pid)
			for _, c := range children[pid] {
				if ps[c].born >= ps[pid].born { // or the parent's pid is a reused one
					queue = append(queue, c)
				}
			}
		}
	}
	return out
}
