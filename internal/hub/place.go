//go:build darwin || linux

package hub

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/midagedev/pumasi/internal/remote"
)

// Need is a command looking for a host.
type Need struct {
	Repo     string `json:"repo"`
	Worktree string `json:"worktree"`
	Commit   string `json:"commit"`         // the snapshot
	Key      string `json:"key"`            // Key(argv)
	OS       string `json:"os,omitempty"`   // linux | macos ("" = any)
	Arch     string `json:"arch,omitempty"` // amd64 | arm64 ("" = any)
	Host     string `json:"host,omitempty"` // only this one
	// Hosts: only these (nil = any). What the user allows for the repository.
	Hosts []string `json:"hosts,omitempty"`
	// Not: hosts it was on and lost.
	Not []string `json:"not,omitempty"`
	// Tools are programs the host must have.
	Tools []string `json:"tools,omitempty"`
	CPUs  float64  `json:"cpus,omitempty"` // 0 = as learned
	Mem   int64    `json:"mem,omitempty"`
	remote.Needs
	MemAsked bool `json:"memAsked,omitempty"` // Mem is the caller's own number, not to be shrunk to fit
	// Cmd is the very command (Exact); how long it took is compared between hosts by it.
	Cmd string `json:"cmd,omitempty"`

	secs map[string]float64 // by host: how long Cmd took there, where that is known
}

// view is a host as placement sees it.
type view struct {
	name      string
	desktop   bool
	maxCPUs   float64 // the most it lends (0 = what is free)
	maxMem    int64
	connected bool
	why       string // not connected: why
	state     *remote.State
	held      []Need          // placed there and not started yet
	barred    bool            // kept for a command that has waited long
	lacks     map[string]bool // programs it was asked for and does not have
}

const (
	personAway  = 15 * time.Minute // a desktop with input more recent than this has someone at it
	diskMin     = 5 << 30
	pressureCPU = 40 // percent of time some process waited (PSI avg10)
	pressureMem = 10
	pressureIO  = 50
)

// refusal is why a host does not take a command now. never: it never will.
type refusal struct {
	host, why string
	never     bool
	tell      bool // though never: the owner may want to change it
	room      bool // only for want of room: it will when runs end
}

// slower: a host that took this many times as long as the fastest is passed over.
const slower = 1.5

// place picks the host for n: of those with room, first the one with the
// fewest commands of its group, then one that has this very tree, then not one
// that is known to be much slower, then one with a checkout this worktree
// used, then one with a checkout of the repository, then a server before a
// desktop, then the one with the most free cores. It is a function of its
// arguments alone.
func place(n Need, hosts []view) (string, []refusal) {
	best, bestRank := "", []float64(nil)
	var no []refusal
	fastest := math.Inf(1)
	for _, s := range n.secs {
		fastest = min(fastest, s)
	}
	for _, h := range hosts {
		freeCPU, r := fits(n, h)
		if r != nil {
			r.host = h.name
			no = append(no, *r)
			continue
		}
		joins, warm, known := 0.0, 0.0, 0.0
		if h.joins(n) {
			joins = 1
		}
		for _, s := range h.state.Slots[n.Repo] {
			if s.Busy {
				continue
			}
			known = 1
			if slices.Contains(s.Worktrees, n.Worktree) {
				warm = 1
			}
		}
		server := 1.0
		if h.desktop {
			server = 0
		}
		slow := 0.0
		if s := n.secs[h.name]; s > slower*fastest {
			slow = s
		}
		rank := []float64{-h.together(n), joins, -slow, warm, known, server, freeCPU}
		if best == "" || slices.Compare(rank, bestRank) > 0 {
			best, bestRank = h.name, rank
		}
	}
	return best, no
}

// together is how many commands of n's group h has.
func (h view) together(n Need) (c float64) {
	if n.Group == "" {
		return 0
	}
	for _, o := range h.held {
		if o.Group == n.Group {
			c++
		}
	}
	for _, r := range h.state.Runs {
		if r.EndedAt == nil && r.Group == n.Group {
			c++
		}
	}
	return c
}

// joins: h has a checkout with this very tree of the worktree, in use or not;
// the command goes there and needs none of its own.
func (h view) joins(n Need) bool {
	return n.Commit != "" && (slices.ContainsFunc(h.held, func(o Need) bool { return o.Worktree == n.Worktree && o.Commit == n.Commit }) ||
		h.state != nil && slices.ContainsFunc(h.state.Slots[n.Repo], func(s remote.Slot) bool {
			return s.Commit == n.Commit && len(s.Worktrees) > 0 && s.Worktrees[0] == n.Worktree
		}))
}

func fits(n Need, h view) (freeCPU float64, r *refusal) {
	refuse := func(format string, a ...any) (float64, *refusal) {
		return 0, &refusal{why: fmt.Sprintf(format, a...)}
	}
	switch {
	case n.Host != "" && n.Host != h.name:
		return 0, &refusal{why: "not the host asked for", never: true}
	case n.Hosts != nil && !slices.Contains(n.Hosts, h.name):
		return 0, &refusal{why: "not for this repository (config.yaml)", never: true}
	case slices.Contains(n.Not, h.name):
		return 0, &refusal{why: "was lost with this command", never: true}
	case h.state != nil && n.OS != "" && n.OS != h.state.OS:
		return 0, &refusal{why: "runs " + h.state.OS, never: true}
	case h.state != nil && n.Arch != "" && n.Arch != h.state.Arch:
		return 0, &refusal{why: "is " + h.state.Arch, never: true}
	case !h.connected || h.state == nil || h.state.At.IsZero():
		why := h.why
		if why == "" {
			why = "waiting for it to dial in"
		}
		return refuse("not connected (%s)", why)
	}
	for _, t := range n.Tools {
		if h.lacks[t] {
			return 0, &refusal{why: "has no " + t, never: true, tell: true}
		}
	}
	s := h.state
	switch {
	case s.Closed != "":
		return refuse("%s", s.Closed)
	case h.desktop && s.IdleSec != nil && time.Duration(*s.IdleSec)*time.Second < personAway:
		return refuse("someone is at it")
	case s.DiskTotal > 0 && s.DiskFree < diskMin:
		return refuse("only %s of disk free", GB(s.DiskFree))
	case s.DiskFree < s.DiskMin && !h.joins(n) && !slices.ContainsFunc(s.Slots[n.Repo], func(x remote.Slot) bool { return !x.Busy }):
		return refuse("only %s of disk free, and it makes no new checkout below %s", GB(s.DiskFree), GB(s.DiskMin))
	case s.Pressure["memory"] > pressureMem:
		return refuse("short of memory (pressure %.0f%%)", s.Pressure["memory"])
	case s.Pressure["io"] > pressureIO:
		return refuse("its disk is busy (pressure %.0f%%)", s.Pressure["io"])
	case s.Pressure["cpu"] > pressureCPU:
		return 0, &refusal{why: fmt.Sprintf("its cores are busy (pressure %.0f%%)", s.Pressure["cpu"]), room: true}
	case s.Hold != "":
		return refuse("%s", s.Hold)
	case h.barred:
		return 0, &refusal{why: "kept for a command that has waited longer", room: true}
	}

	// What it lends, without what others use there and a reserve.
	lendCPU := s.CPUs - s.OthersCPU
	lendMem := s.Mem - s.OthersMem - max(s.Mem/20, 1<<30)
	if h.maxCPUs > 0 {
		lendCPU = min(lendCPU, h.maxCPUs)
	}
	if h.maxMem > 0 {
		lendMem = min(lendMem, h.maxMem)
	}
	if r := free(n, h); r != nil {
		return 0, r
	}
	running, inUse := 0, map[string]bool{}
	usedCPU, usedMem := 0.0, int64(0)
	hold := func(repo, checkout string, cpus float64, mem int64) {
		running++
		if repo == n.Repo {
			inUse[checkout] = true
		}
		usedCPU += cpus
		usedMem += mem
	}
	for _, r := range s.Runs {
		if r.EndedAt == nil {
			hold(r.Repo, fmt.Sprint(r.Slot), math.Max(r.CPUs, r.CPUNow), max(r.Mem, r.MemNow))
		}
	}
	for _, o := range h.held {
		hold(o.Repo, o.Worktree+" "+o.Commit, o.CPUs, o.Mem)
	}
	freeCPU = lendCPU - usedCPU
	freeMem := lendMem - usedMem
	// A build takes every core it finds and is only slower with fewer: it
	// asks for no more than half of a machine. Memory is not like that, but one
	// that used more elsewhere than this machine has may still try it alone.
	cpus := math.Min(n.CPUs, s.CPUs/2)
	mem := n.Mem
	if !n.MemAsked {
		mem = min(mem, s.Mem/10*7)
	}
	switch {
	case mem > s.Mem:
		return 0, &refusal{why: fmt.Sprintf("has %s of memory in all", GB(s.Mem)), never: true}
	case len(inUse) >= s.MaxSlots && !h.joins(n):
		return 0, &refusal{why: fmt.Sprintf("all %d checkouts of this repository are in use", s.MaxSlots), room: true}
	case mem > freeMem:
		return 0, &refusal{why: fmt.Sprintf("needs %s of memory, %s is free", GB(mem), GB(max(0, freeMem))), room: true}
	case cpus > freeCPU && (running > 0 || freeCPU < 1):
		return 0, &refusal{why: fmt.Sprintf("needs %.1f cores, %.1f are free", cpus, math.Max(0, freeCPU)), room: true}
	}
	return freeCPU, nil
}

// free says whether the resources n uses, and the machine if it wants it to
// itself, can be had: first by the runs there, then by what others hold.
func free(n Need, h view) *refusal {
	s := h.state
	used, there := map[string][]string{}, []string(nil)
	for _, r := range s.Runs {
		if r.EndedAt != nil {
			continue
		}
		// While its first command goes on, a run has none of it yet.
		main := r.First == "" || (r.Phase != "" && r.Phase != remote.PhaseFirst)
		if r.Exclusive && main {
			return &refusal{why: "has the machine to itself: " + Describe(r), room: true}
		}
		there = append(there, Describe(r))
		for _, u := range r.Use {
			if main {
				used[u] = append(used[u], Describe(r))
			}
		}
	}
	for _, o := range h.held {
		if o.Exclusive && o.First == "" {
			return &refusal{why: "a command that wants it to itself is being sent there", room: true}
		}
		there = append(there, "a command being sent there")
		for _, u := range o.Use {
			if o.First == "" {
				used[u] = append(used[u], "a command being sent there")
			}
		}
	}
	for _, u := range n.Use {
		r, ok := s.Resources[u]
		switch {
		case !ok:
			return &refusal{why: "has no " + u, never: true}
		case n.First != "": // the host has it wait when it comes to that
		case len(used[u]) >= r.Count:
			return &refusal{why: u + " is in use: " + strings.Join(used[u], ", ")}
		case r.Busy != "" && len(used[u]) == 0:
			return &refusal{why: u + ": " + r.Busy}
		}
	}
	if n.Exclusive && n.First == "" && len(there) > 0 {
		return &refusal{why: "must be empty for this one: " + strings.Join(there, ", "), room: true}
	}
	return nil
}

// Describe is a run in a few words: what, since when, and how long it usually takes.
func Describe(r remote.Run) string {
	d := fmt.Sprintf("%s (%s: %s)", r.ID, r.Name, Short(r.Shown(), 40))
	at := r.StartedAt
	if !r.PhaseSince.IsZero() {
		at = r.PhaseSince
	}
	switch r.Phase {
	case remote.PhaseWaiting:
		return d + " waits itself, for " + remote.Took(time.Since(at))
	case remote.PhaseFirst:
		d += " in its first command"
	}
	d += " for " + remote.Took(time.Since(at))
	if r.UsualSec >= 1 && r.Phase != remote.PhaseFirst {
		d += ", usually " + remote.Took(time.Duration(r.UsualSec*float64(time.Second)))
	}
	return d
}

// Short is a command on one line of at most n bytes.
func Short(argv []string, n int) string {
	c := strings.Join(strings.Fields(strings.Join(argv, " ")), " ")
	if len(c) > n {
		c = strings.ToValidUTF8(c[:n-3], "") + "..."
	}
	return c
}

// Key names what a command is, so that what one run used says something of
// the next: the program and its first word ("cargo test"), or the whole
// script of a shell.
func Key(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	prog := argv[0][strings.LastIndexByte(argv[0], '/')+1:]
	switch prog {
	case "sh", "bash", "zsh", "dash", "env", "nice", "time", "make", "just":
		k := strings.Join(append([]string{prog}, argv[1:]...), " ")
		if len(k) > 200 { // scripts may differ only far in
			return k[:180] + fmt.Sprintf(" %x", sha256.Sum256([]byte(k)))[:17]
		}
		return k
	}
	for i, a := range argv[1:] {
		if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+") {
			continue
		}
		// "npm run build", "pnpm --filter web test": the word after run says which.
		if (a == "run" || a == "exec") && i+2 < len(argv) {
			return prog + " " + a + " " + argv[i+2]
		}
		return prog + " " + a
	}
	return prog
}

// Exact names the very command, with where in the tree it runs.
func Exact(dir, first string, argv []string) string {
	b, _ := json.Marshal([]any{dir, first, argv})
	return fmt.Sprintf("%x", sha256.Sum256(b))[:16]
}

// GB is a size as people read it.
func GB(b int64) string {
	if b > 0 && b < 1<<30 {
		return fmt.Sprintf("%d MB", b>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
}
