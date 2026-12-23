// Package size turns what a command used the last times it ran into what it is
// expected to use the next time. Nobody keeps these numbers by hand: a build
// that grows is seen growing, and the next placement is made with the new size.
package size

import (
	"fmt"
	"math"
	"slices"
)

// Sample is one finished run.
type Sample struct {
	CPUs float64 `json:"cpus"`          // cores used on average
	Mem  int64   `json:"mem"`           // the most memory seen
	Sec  float64 `json:"sec,omitempty"` // how long it took
}

// Estimate is what the next run is expected to use.
type Estimate struct {
	CPUs float64 `json:"cpus"`
	Mem  int64   `json:"mem"`
	Sec  float64 `json:"sec,omitempty"` // how long it takes, half the times (0 = not known)
	From string  `json:"from"`          // where the numbers come from, for people
}

const (
	// Window: the newest runs that count. A command that shrank is believed
	// after this many smaller runs; one that grew is believed at once.
	Window = 10
	// Margin over the largest run of the window: runs differ, and a sample
	// every few seconds misses short peaks.
	Margin = 1.2

	minCPUs = 0.1
	minMem  = 256 << 20
)

// First is the guess for a command nothing is known of.
var First = Estimate{CPUs: 2, Mem: 4 << 30, From: "a guess, nothing like it has run yet"}

// Learn is the estimate for a command from its own newest runs (at most
// Window), or without any from the newest runs of the repository's other
// commands, whose largest it is taken to be like, or else First.
func Learn(own, others []Sample) Estimate {
	switch {
	case len(own) > 0:
		e := top(own)
		secs := make([]float64, len(own))
		for i, r := range own {
			secs[i] = r.Sec
		}
		slices.Sort(secs)
		e.Sec = secs[len(secs)/2]
		e.From = fmt.Sprintf("learned from %d runs", len(own))
		if len(own) == 1 {
			e.From = "learned from 1 run"
		}
		return e
	case len(others) > 0:
		e := top(others)
		e.CPUs, e.Mem = math.Max(e.CPUs, First.CPUs), max(e.Mem, First.Mem)
		e.From = "not run before, taken to be like the largest of this repository"
		return e
	}
	return First
}

func top(runs []Sample) Estimate {
	var cpu, mem float64
	for _, r := range runs {
		cpu, mem = math.Max(cpu, r.CPUs), math.Max(mem, float64(r.Mem))
	}
	return Estimate{CPUs: math.Max(minCPUs, math.Ceil(cpu*Margin*10)/10), // to a tenth of a core
		Mem: max(minMem, int64(math.Ceil(mem*Margin/(64<<20)))<<26)} // to 64M
}
