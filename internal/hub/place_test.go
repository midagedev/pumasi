//go:build darwin || linux

package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/remote"
)

const g = int64(1) << 30

// box is an idle connected server of 16 cores and 64 GB; f changes it.
func box(name string, f func(*view)) view {
	v := view{name: name, connected: true, state: &remote.State{OS: "linux", CPUs: 16, Mem: 64 * g, OthersMem: 4 * g,
		DiskFree: 500 * g, DiskTotal: 1000 * g, MaxSlots: 3, At: time.Now(), Slots: map[string][]remote.Slot{}, Pressure: map[string]float64{}}}
	if f != nil {
		f(&v)
	}
	return v
}

func running(v *view, repo string, cpus float64, mem int64) {
	v.state.Runs = append(v.state.Runs, remote.Run{Repo: repo, CPUs: cpus, Mem: mem, Slot: len(v.state.Runs) + 1})
}

func card(first string) func(Need) Need {
	return func(n Need) Need { n.Use, n.First = []string{"gpu"}, first; return n }
}

func hasCard(runs ...remote.Run) func(*view) {
	return func(v *view) {
		v.state.Resources = map[string]remote.ResourceState{"gpu": {Count: 1}}
		v.state.Runs = runs
	}
}

func TestPlace(t *testing.T) {
	idle := func(sec int64) func(*view) {
		return func(v *view) { v.desktop = true; v.state.IdleSec = &sec }
	}
	has := func(wts ...string) func(*view) {
		return func(v *view) { v.state.Slots["r"] = []remote.Slot{{N: 1, Worktrees: wts}} }
	}
	n := Need{Repo: "r", Worktree: "w", CPUs: 4, Mem: 8 * g}
	for name, c := range map[string]struct {
		need  func(Need) Need
		hosts []view
		want  string
		why   string // in a refusal, when want is ""
	}{
		"the most free cores":                 {hosts: []view{box("a", func(v *view) { running(v, "x", 6, g) }), box("b", nil)}, want: "b"},
		"where the repository is":             {hosts: []view{box("a", has("other")), box("b", nil)}, want: "a"},
		"where the worktree is":               {hosts: []view{box("a", has("other")), box("b", has("other", "w"))}, want: "b"},
		"no new checkout on a disk kept free": {hosts: []view{box("a", func(v *view) { v.state.DiskMin = 600 * g })}, why: "no new checkout below"},
		"an old checkout on a disk kept free": {hosts: []view{box("a", func(v *view) {
			v.state.DiskMin = 600 * g
			has("other")(v)
		})}, want: "a"},
		"beside the same tree, with every checkout in use": {need: func(n Need) Need { n.Commit = "c"; return n }, hosts: []view{box("a", func(v *view) {
			v.state.MaxSlots = 1
			v.state.Slots["r"] = []remote.Slot{{N: 1, Commit: "c", Worktrees: []string{"w"}, Busy: true}}
			running(v, "r", 2, g)
		}), box("b", has("w"))}, want: "a"},
		"a busy checkout is no reason": {hosts: []view{box("a", func(v *view) {
			v.state.Slots["r"] = []remote.Slot{{N: 1, Worktrees: []string{"w"}, Busy: true}}
			running(v, "r", 2, g)
		}), box("b", nil)}, want: "b"},
		"a server before a desktop":       {hosts: []view{box("a", idle(9999)), box("b", func(v *view) { running(v, "x", 8, g) })}, want: "b"},
		"a desktop nobody is at":          {hosts: []view{box("a", idle(9999))}, want: "a"},
		"a desktop someone is at":         {hosts: []view{box("a", idle(5))}, why: "someone is at it"},
		"memory held by a run not yet up": {hosts: []view{box("a", func(v *view) { running(v, "x", 1, 52*g) })}, why: "needs 8.0 GB of memory"},
		"memory a run took beyond its size": {hosts: []view{box("a", func(v *view) {
			running(v, "x", 1, g)
			v.state.Runs[0].MemNow = 52 * g
		})}, why: "needs 8.0 GB of memory"},
		"a place given and not yet used": {hosts: []view{box("a", func(v *view) { v.held = []Need{{CPUs: 14, Mem: g}} })}, why: "needs 4.0 cores"},
		"a finished run holds nothing": {hosts: []view{box("a", func(v *view) {
			running(v, "x", 16, 60*g)
			at := time.Now()
			v.state.Runs[0].EndedAt = &at
		})}, want: "a"},
		"what it lends":            {hosts: []view{box("a", func(v *view) { v.maxMem = 6 * g })}, why: "6.0 GB is free"},
		"more cores than half":     {need: func(n Need) Need { n.CPUs = 64; return n }, hosts: []view{box("a", nil)}, want: "a"},
		"more memory than it has":  {need: func(n Need) Need { n.Mem = 200 * g; return n }, hosts: []view{box("a", nil)}, want: "a"},
		"all checkouts in use":     {hosts: []view{box("a", func(v *view) { running(v, "r", 0, 0); running(v, "r", 0, 0); running(v, "r", 0, 0) })}, why: "all 3 checkouts"},
		"another system":           {need: func(n Need) Need { n.OS = "macos"; return n }, hosts: []view{box("a", nil)}, why: "runs linux"},
		"another architecture":     {need: func(n Need) Need { n.Arch = "arm64"; return n }, hosts: []view{box("a", func(v *view) { v.state.Arch = "amd64" })}, why: "is amd64"},
		"not one the user allows":  {need: func(n Need) Need { n.Hosts = []string{"b"}; return n }, hosts: []view{box("a", has("w")), box("b", nil)}, want: "b"},
		"none the user allows":     {need: func(n Need) Need { n.Hosts = []string{}; return n }, hosts: []view{box("a", nil)}, why: "not for this repository"},
		"a program it lacks":       {need: func(n Need) Need { n.Tools = []string{"node"}; return n }, hosts: []view{box("a", func(v *view) { v.lacks = map[string]bool{"node": true}; has("w")(v) }), box("b", nil)}, want: "b"},
		"much slower there":        {need: func(n Need) Need { n.secs = map[string]float64{"a": 100, "b": 40}; return n }, hosts: []view{box("a", has("w")), box("b", nil)}, want: "b"},
		"a little slower there":    {need: func(n Need) Need { n.secs = map[string]float64{"a": 50, "b": 40}; return n }, hosts: []view{box("a", has("w")), box("b", nil)}, want: "a"},
		"only one is known":        {need: func(n Need) Need { n.secs = map[string]float64{"a": 100}; return n }, hosts: []view{box("a", has("w")), box("b", nil)}, want: "a"},
		"away from its group":      {need: func(n Need) Need { n.Group = "g"; return n }, hosts: []view{box("a", func(v *view) { has("w")(v); v.held = []Need{{Needs: remote.Needs{Group: "g"}}} }), box("b", nil)}, want: "b"},
		"beside its group if must": {need: func(n Need) Need { n.Group = "g"; return n }, hosts: []view{box("a", func(v *view) { v.held = []Need{{Needs: remote.Needs{Group: "g"}}} })}, want: "a"},
		"the host asked for":       {need: func(n Need) Need { n.Host = "a"; return n }, hosts: []view{box("a", nil), box("b", has("w"))}, want: "a"},
		"not connected":            {hosts: []view{box("a", func(v *view) { v.connected = false; v.why = "gone" })}, why: "not connected (gone)"},
		"memory pressure":          {hosts: []view{box("a", func(v *view) { v.state.Pressure["memory"] = 30 })}, why: "short of memory"},
		"disk":                     {hosts: []view{box("a", func(v *view) { v.state.DiskFree = g })}, why: "1.0 GB of disk"},
		"kept for one that waited": {hosts: []view{box("a", func(v *view) { v.barred = true })}, why: "waited longer"},
		"others use every core":    {hosts: []view{box("a", func(v *view) { v.state.OthersCPU = 15.5 })}, why: "needs 4.0 cores"},
		"held by others":           {hosts: []view{box("a", func(v *view) { v.state.Hold = "lease is locked" })}, why: "lease is locked"},
		"a card":                   {need: card(""), hosts: []view{box("a", nil), box("b", hasCard())}, want: "b"},
		"no card":                  {need: card(""), hosts: []view{box("a", nil)}, why: "has no gpu"},
		"a card in use":            {need: card(""), hosts: []view{box("a", hasCard(remote.Run{ID: "r-1", Name: "w", Argv: []string{"bench"}, Phase: "main", UsualSec: 300, Needs: remote.Needs{Use: []string{"gpu"}}}))}, why: "gpu is in use: r-1 (w: bench)"},
		"a card in use by others": {need: card(""), hosts: []view{box("a", func(v *view) {
			v.state.Resources = map[string]remote.ResourceState{"gpu": {Count: 1, Busy: "card is locked by pid 1"}}
		})}, why: "gpu: card is locked by pid 1"},
		"a build before the card":        {need: card("build"), hosts: []view{box("a", hasCard(remote.Run{Phase: "main", Needs: remote.Needs{Use: []string{"gpu"}}}))}, want: "a"},
		"a card during its user's build": {need: card(""), hosts: []view{box("a", hasCard(remote.Run{Phase: "first", Needs: remote.Needs{First: "b", Use: []string{"gpu"}}}))}, want: "a"},
		"exclusive on an empty host":     {need: func(n Need) Need { n.Exclusive = true; return n }, hosts: []view{box("a", nil)}, want: "a"},
		"exclusive on a used host":       {need: func(n Need) Need { n.Exclusive = true; return n }, hosts: []view{box("a", func(v *view) { running(v, "x", 1, g) })}, why: "must be empty"},
		"beside an exclusive one":        {hosts: []view{box("a", func(v *view) { v.state.Runs = []remote.Run{{ID: "r-9", Needs: remote.Needs{Exclusive: true}}} })}, why: "has the machine to itself: r-9"},
		"asked memory is not shrunk":     {need: func(n Need) Need { n.Mem, n.MemAsked = 100*g, true; return n }, hosts: []view{box("a", nil)}, why: "has 64.0 GB of memory in all"},
		"alone where others use some":    {hosts: []view{box("a", func(v *view) { v.state.OthersCPU = 13 })}, want: "a"},
	} {
		t.Run(name, func(t *testing.T) {
			need := n
			if c.need != nil {
				need = c.need(n)
			}
			got, no := place(need, c.hosts)
			if got != c.want || (c.want == "" && !strings.Contains(reasons(no), c.why)) {
				t.Errorf("got %q (%s), want %q (%s)", got, reasons(no), c.want, c.why)
			}
		})
	}
}

func TestKey(t *testing.T) {
	for want, argv := range map[string][]string{
		"cargo test":     {"/x/bin/cargo", "+nightly", "--locked", "test", "-p", "a"},
		"sh -c a && b":   {"sh", "-c", "a && b"},
		"pnpm run build": {"pnpm", "run", "build", "--x"},
		"npm run":        {"npm", "run"},
		"make -j8 e2e":   {"make", "-j8", "e2e"},
		"true":           {"true"},
	} {
		if got := Key(argv); got != want {
			t.Errorf("%v: %q, want %q", argv, got, want)
		}
	}
}
