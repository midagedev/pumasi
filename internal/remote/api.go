// Package remote runs a command on another machine in the working tree as it
// is, uncommitted changes and new files included, and brings back its output
// and exit code.
//
// The tree travels as git objects. The client writes the working tree as a
// commit into an object directory of its own (nothing is written to the
// repository), and sends only the objects the host does not have. The host
// keeps checkouts ("slots") of each repository, and what builds left in them:
// a checkout changes only the files that differ, so the next build goes on
// from the last one.
//
// Everything is plain HTTP requests, so the same handler can be served on a
// unix socket or over the connection a joined host keeps to its hub.
package remote

import (
	"encoding/binary"
	"strings"
	"time"
)

// Tips is the answer to GET /v1/run/tips?repo=: the snapshots the host has.
type Tips struct {
	Commits []string `json:"commits"`
}

// StartRequest is POST /v1/run/start. The host must have Commit (PUT /v1/run/pack).
type StartRequest struct {
	Repo     string            `json:"repo"`     // Snapshot.Repo
	Worktree string            `json:"worktree"` // Snapshot.Worktree
	Name     string            `json:"name"`     // the worktree's directory name, for people
	Commit   string            `json:"commit"`
	Dir      string            `json:"dir,omitempty"` // where in the tree the command runs, slash-separated
	Argv     []string          `json:"argv"`
	As       string            `json:"as,omitempty"`  // what to call it, when argv says little (a wrapper)
	Env      map[string]string `json:"env,omitempty"` // added to the host's own few variables
	// Get: paths and globs from the top of the tree, kept for GET /v1/run/{id}/files when the command ends.
	Get []string `json:"get,omitempty"`
	// What the run was placed as.
	Key  string  `json:"key,omitempty"`
	CPUs float64 `json:"cpus,omitempty"`
	Mem  int64   `json:"mem,omitempty"`
	// UsualSec: how long it took before (0 = not known).
	UsualSec float64 `json:"usualSec,omitempty"`
	Needs
	// MemLimit ends it when it uses more (0 = the host's own limit).
	MemLimit int64 `json:"memLimit,omitempty"`
	// GiveUp ends it with ExitWaited when its command has not begun by then.
	GiveUp *time.Time `json:"giveUp,omitempty"`
}

// Shown is the command as people read it.
func (r Run) Shown() []string {
	if r.As != "" {
		return strings.Fields(r.As)
	}
	return r.Argv
}

// ExitWaited is the exit code when --wait was over before the command began.
const ExitWaited = 75

// Needs is what a command needs besides room.
type Needs struct {
	// First is a shell command run before, in the same checkout, without
	// what follows: a build that needs no card.
	First string `json:"first,omitempty"`
	// Use names resources of the host (Rules.Resources), held while the command runs.
	Use []string `json:"use,omitempty"`
	// Exclusive: no other run on the host meanwhile.
	Exclusive bool `json:"exclusive,omitempty"`
	Class     int  `json:"class"` // in the line: 0 before 1 before 2
	// Group is the same for commands started together (--each, --shards): they spread over the hosts.
	Group string `json:"group,omitempty"`
}

// Has is the answer to GET /v1/has?name=: which of the programs commands do not find on the host.
type Has struct {
	Lacks []string `json:"lacks"`
}

// Started is the answer to it.
type Started struct {
	ID   string `json:"id"`
	Slot int    `json:"slot"`
	// From says what the slot held before: "new", "same tree", "beside" (a run of the same tree that goes on), "same worktree" or "another worktree".
	From       string `json:"from"`
	CheckoutMs int64  `json:"checkoutMs"`
}

// Run is one run as its host knows it. A finished one is kept for a while.
type Run struct {
	ID        string     `json:"id"`
	Repo      string     `json:"repo"`
	Worktree  string     `json:"worktree"`
	Name      string     `json:"name"`
	Dir       string     `json:"dir,omitempty"`
	Argv      []string   `json:"argv"`
	As        string     `json:"as,omitempty"`
	Get       []string   `json:"get,omitempty"`
	Key       string     `json:"key,omitempty"`
	CPUs      float64    `json:"cpus"` // what it was placed as
	Mem       int64      `json:"mem"`
	Slot      int        `json:"slot"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	Exit      *int       `json:"exit,omitempty"` // nil in an ended run: it was killed
	CPUSec    float64    `json:"cpuSec"`
	CPUNow    float64    `json:"cpuNow"`
	MemNow    int64      `json:"memNow"`
	MemPeak   int64      `json:"memPeak"`
	MemLimit  int64      `json:"memLimit,omitempty"`
	OverMem   bool       `json:"overMem,omitempty"` // stopped at it
	Needs
	Phase      string    `json:"phase,omitempty"` // first | waiting | main; "" in an ended run
	PhaseSince time.Time `json:"phaseSince,omitzero"`
	Why        string    `json:"why,omitempty"` // what it waits for
	UsualSec   float64   `json:"usualSec,omitempty"`
	BusySec    float64   `json:"busySec,omitempty"` // of an ended run: its commands, without the waiting
	MainSec    float64   `json:"mainSec,omitempty"` // the main command
	// How quiet the machine was during the main command: its load average as
	// it began and ended, and the most cores others used (sampled).
	Load      [2]float64 `json:"load"`
	OthersMax float64    `json:"othersMax"`
}

// Slot is one checkout a host keeps.
type Slot struct {
	N         int       `json:"n"`
	Worktrees []string  `json:"worktrees"` // that ran in it, the last one first
	Commit    string    `json:"commit"`
	Busy      bool      `json:"busy"`
	UsedAt    time.Time `json:"usedAt"`
	Bytes     int64     `json:"bytes"` // 0 = not measured yet
}

// State is GET /v1/state: the machine, the checkouts and the runs.
type State struct {
	OS        string             `json:"os"` // linux | macos
	Arch      string             `json:"arch"`
	CPUs      float64            `json:"cpus"`
	Mem       int64              `json:"mem"`
	OthersCPU float64            `json:"othersCpu"` // cores used by everything but runs
	OthersMem int64              `json:"othersMem"`
	Pressure  map[string]float64 `json:"pressure,omitempty"`
	Closed    string             `json:"closed,omitempty"` // the system's own reason to take nothing now
	IdleSec   *int64             `json:"idleSec,omitempty"`
	DiskFree  int64              `json:"diskFree"`
	DiskTotal int64              `json:"diskTotal"`
	DiskCap   int64              `json:"diskCap"`
	DiskMin   int64              `json:"diskMin,omitempty"` // below this no new checkout is made
	// OpenHome: why commands may write anywhere in the user's home ("" = they may not).
	OpenHome string            `json:"openHome,omitempty"`
	MaxSlots int               `json:"maxSlots"`
	Slots    map[string][]Slot `json:"slots"` // by repository
	Runs     []Run             `json:"runs"`
	At       time.Time         `json:"at"`
	// Hold: something outside pumasi has the machine (Rules.Always).
	Hold      string                   `json:"hold,omitempty"`
	Resources map[string]ResourceState `json:"resources,omitempty"`
}

// ResourceState is a resource as others leave it.
type ResourceState struct {
	Count int    `json:"count"`
	Busy  string `json:"busy,omitempty"` // in use outside pumasi, by whom
}

// ArchName is an architecture as Go says it, of any of the names people use ("" = none of them).
func ArchName(s string) string {
	switch strings.ToLower(s) {
	case "amd64", "x86_64", "x86-64", "x64":
		return "amd64"
	case "arm64", "aarch64":
		return "arm64"
	}
	return ""
}

// OSName is a GOOS as people say it.
func OSName(goos string) string {
	if goos == "darwin" {
		return "macos"
	}
	return goos
}

// The output of GET /v1/run/{id}/follow is frames: one byte of kind, four of
// length (big endian), then the data. A client that lost the connection asks
// again from the bytes it has.
const (
	frameOut  = 'o' // data: stdout
	frameErr  = 'e' // data: stderr
	frameExit = 'x' // data: the exit code in decimal; the last frame
	frameLost = 'l' // data: why there is no exit code; the last frame
)

func frameHead(kind byte, n int) []byte {
	h := make([]byte, 5)
	h[0] = kind
	binary.BigEndian.PutUint32(h[1:], uint32(n))
	return h
}
