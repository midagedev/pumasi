// Package decide holds the placement rule: a pure function from a snapshot of
// hosts, classes, demand and runners to a plan, with a reason for every action.
package decide

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

type Class struct {
	Name string
	// OS the class's jobs need: linux | macos | windows. Empty = linux.
	OS string
	// What a job of the class is taken to need while nothing is known of it:
	// the first estimate. A job with finished runs comes with its own size.
	CPUs       float64
	MemBytes   int64
	MaxRunners int
	Hosts      []string // empty = every host
	// Reserve: room for this many runners of the class is kept from other classes.
	Reserve int
	// Native: the runner is a process of the host's user, not a container.
	Native bool
	// Paths the host must have (the class's mounts).
	Paths []string
	// MaxDuration stops a runner whose job has run this long (0 = never).
	MaxDuration time.Duration
	// Overflow: the plan says how many more jobs of the class could be placed
	// right now (Plan.Room), each taken to be NextCPUs/NextMem large.
	Overflow bool
	// NextCPUs/NextMem: what the class's next job is taken to need before it
	// is known which job that is: the largest of its recent jobs (0 = the
	// first estimate). Room offered for it (Overflow) and a runner kept up
	// for it (Warm) hold this much.
	NextCPUs float64
	NextMem  int64
	// Warm: runners of the class kept up without a job, so that its next
	// jobs need not wait for one to come up (see WarmCount). They are
	// started only from room no waiting job wants, give it up to one that
	// does, and leave a host that stops taking the class. Not for an
	// overflow class.
	Warm int
	// WarmMin: of Warm, those the class keeps whatever its jobs did lately
	// (config warmMin), for the reason.
	WarmMin int
	// Soon: jobs of the class expected to come within the time a runner
	// takes to come up — jobs that need one running now, which is expected
	// to end (see Coming). A runner is kept up for each, as for Warm, held
	// at SoonCPUs/SoonMem (the largest of them) when the class keeps none
	// warm. SoonFor says which job and after what, for the reason: one
	// for each, in the order they are expected.
	Soon     int
	SoonCPUs float64
	SoonMem  int64
	SoonFor  []string
	// MayBeHigh: some priority rule can make a job of the class high. While
	// only high jobs are placed (Snapshot.HighOnly), an overflow class offers
	// room only then, or for an expedited job of its own: a job it took
	// otherwise would only wait.
	MayBeHigh bool
}

type Host struct {
	Name string
	Kind string // server | desktop
	// OS as the host's agent reports it. Empty = linux, or not known yet while the host is down.
	OS string
	Up bool
	// How long the agent has been unreachable (0 while Up).
	DownFor  time.Duration
	CPUs     float64
	MemBytes int64
	// Effective budget (0 = none): what pumasi may lend on this host.
	BudgetCPUs   float64
	BudgetMem    int64
	NonRunnerCPU float64
	NonRunnerMem int64
	// KeepMem is left free on the machine whatever the budget says: memory
	// does not stretch, and what the others use is a sample a few seconds old.
	KeepMem int64
	PSICPU  float64
	PSIMem  float64
	PSIIO   float64
	// CPUPressureKnown: the host measures cpu pressure (Linux PSI), so that
	// PSICPU 0 means no pressure and not "not measured".
	CPUPressureKnown bool
	// Pressed names what the host was over its threshold for at the last look
	// ("cpu", "memory", "io"): it opens again only well under, see Over.
	Pressed []string
	// PressedFor: how long the host has been over a pressure threshold
	// without a break (0 = not over, or only since this look).
	PressedFor time.Duration
	// Closed: why the host takes no new runners although it is up
	// ("quarantined", "disk 4% free"). Empty = open.
	Closed string
	// NoNative: why the host cannot run process runners. Empty = it can.
	NoNative string
	// Paths: of the paths classes ask for, those this host has.
	Paths []string
}

// Runner joins the ledger row with what the host's agent reports.
type Runner struct {
	Name  string
	Class string
	Host  string
	// What the runner holds of its host's room: what its job is expected to
	// use, or what it uses now when that is more (0 = the class's first estimate).
	CPUs     float64
	MemBytes int64
	// MeasuredCPUs: the cpu it holds counting its job's measured cores, not
	// the margin over them (0 = nothing measured: CPUs). Counted instead of
	// CPUs where MeasuredCores.
	MeasuredCPUs float64
	// Ledger state: starting | idle | busy | done. Empty = not in the ledger (orphan).
	State string
	// JobKnown: GitHub's JobStarted message has named this runner's job. Until then
	// the runner counts against a waiting job even when it already runs one, because
	// that job's demand closes only with the message.
	JobKnown    bool
	CreatedAt   time.Time
	ListeningAt time.Time // zero until the runner listens for jobs
	// Agent view: "" when the agent (up) does not report it, else starting | created | running | exited.
	Container string
	ExitCode  int
	// Working: the agent sees this container running a job right now.
	Working bool
	// JobStartedAt: when the runner took its job (zero = no job yet).
	JobStartedAt time.Time
	// Lost: the agent's reason why the container cannot have finished ("host rebooted").
	Lost string
	// Watched: its job was placed blind and has not yet run long enough to
	// show its size. Its charge already holds the extra room.
	Watched bool
	// UsedMem: the memory it uses now, as its host's agent last measured it
	// (0 = not measured). Only memShared reads it.
	UsedMem int64
}

// Demand is one job waiting for a runner of its class.
type Demand struct {
	ID        string
	Class     string
	FirstSeen time.Time
	// What the job is expected to use (0 = the class's first estimate), and
	// where that comes from, for the reason of its start.
	CPUs     float64
	MemBytes int64
	Sized    string
	// MeasuredCPUs: the cores its runs used, without the margin CPUs has
	// over them (0 = not measured). Counted instead of CPUs where
	// MeasuredCores.
	MeasuredCPUs float64
	// Over: what it would need past its class's hard memory limit, at
	// which it is held instead (size.Estimate.Over). Not used to place.
	Over int64
	// Name is the job's name for people ("" = not known).
	Name string
	// Level is the job's place in line while room is short: 1 high, 0 normal,
	// -1 low. Ranked says which rule gave it ("" = none).
	Level  int
	Ranked string
	// Blind: nothing is measured of the job or of its workflow; its size is a guess.
	Blind bool
	// Expedite: an operator put the job before every other one: 1 is the
	// first of those, 2 the next (0 = not expedited). It is a place, not a
	// level: it does not age, and it ends when the job starts.
	Expedite int
	// Pending: an expedited job its class has not been given yet: GitHub
	// still holds it (an overflow class takes only what fits). It keeps the
	// hosts it could go to as a waiting job does, and no runner is started
	// for it: a runner is handed only a job its scale set holds.
	Pending bool
}

type Snapshot struct {
	Now             time.Time
	Hosts           []Host
	Classes         []Class
	Demand          []Demand
	Runners         []Runner
	PSICPUThreshold float64
	PSIMemThreshold float64
	// PSIIOThreshold: a host whose disk makes its work wait this much gets no
	// new runner: a job's first minutes are its checkout and install.
	PSIIOThreshold float64
	// MaxStarting: at most this many runners come up on one host at a time
	// (0 = any number). Jobs that waited together would otherwise all start
	// in the tick the room came, and the disk shows it only after.
	MaxStarting int
	// HeadStart: a job of level L is placed as if it had come L*HeadStart earlier.
	HeadStart time.Duration
	// BlindHold: a blind job holds this many times its memory while it is
	// watched, and where a watched runner already is the next blind job needs
	// that much free (0 or 1 = blind jobs are placed like any other).
	BlindHold float64
	// HighOnly: while set, only expedited and high jobs (and the jobs ahead
	// of them in their class) get new runners; the others wait with it as
	// the reason. Running jobs go on.
	HighOnly string
	// CPUOvercommit: on a server that measures cpu pressure and lends its
	// cores without a budget, the cpu its runners hold may add up to this many
	// times its cores (less what the rest of the machine uses); cpu pressure
	// over PSICPUThreshold stops placing there when the cores are in fact
	// short. 0 or 1 = no overcommit. See cpuShared.
	CPUOvercommit float64
	// MemOvercommit: on a server that measures memory pressure, the memory
	// its runners hold may add up to this many times what it lends, while a
	// new job's whole estimate fits in what is really free. 0 or 1 = none.
	// See memShared.
	MemOvercommit    float64
	ProvisionTimeout time.Duration
	IdleTimeout      time.Duration
	HostLostAfter    time.Duration
	// PressureGrace: a pressure over its threshold stops new runners on a
	// host at once, but runners already up without a job leave only once it
	// has lasted this long (see keeps). 0 = at once.
	PressureGrace time.Duration
}

type Start struct {
	Class, Host, Reason string
	// The job the runner is started for and the room taken for it: CPUs its
	// estimate's, and MeasuredCPUs the cores placement counted instead where
	// MeasuredCores (0 = CPUs).
	Job          string
	CPUs         float64
	MemBytes     int64
	MeasuredCPUs float64
}

// Stop removes a runner. State is the ledger state to set ("" = keep).
type Stop struct {
	Runner, Host, State, Reason string
}

type Defer struct {
	Class  string
	Count  int
	Reason string
	// Priority: why the class's next job stands where it does in line
	// ("" = by its age alone). Defers come in the order of the line.
	Priority string
}

type Plan struct {
	Start []Start
	Stop  []Stop
	Defer []Defer
	// Room: for each overflow class, how many more jobs it could start now,
	// after this plan's starts and with the class's waiting jobs served first.
	Room map[string]int
	// Line: each job that waited for room at the start of the plan, in the
	// order it was given room, and what came of it.
	Line []Lined
	// GiveWay: the runners up without a job, after this plan, that would
	// step aside for a job that comes: their room counts as free for it.
	GiveWay []string
}

// Lined is one job in the line and what the plan did for it.
type Lined struct {
	ID, Class, Name string
	// Level and Expedite as the job stands: a job ahead of a higher one in
	// its class has that one's (see Line).
	Level    int
	Expedite int
	Pending  bool
	Ranked   string // why it stands where it does ("" = by its age)
	Host     string // where a runner starts for it ("" = none)
	Reason   string // why it waits ("" = a runner starts for it)
}

// Decide is deterministic: the same snapshot always gives the same plan.
func Decide(s Snapshot) Plan {
	var p Plan
	classes := map[string]Class{}
	for _, c := range s.Classes {
		classes[c.Name] = c
	}
	hosts := map[string]Host{}
	for _, h := range s.Hosts {
		hosts[h.Name] = h
	}

	runners := slices.Clone(s.Runners)
	sort.Slice(runners, func(i, j int) bool { return runners[i].Name < runners[j].Name })
	for i, r := range runners {
		if r.MeasuredCPUs > 0 && MeasuredCores(hosts[r.Host]) {
			runners[i].CPUs = r.MeasuredCPUs
		}
	}

	// 1. Runners to remove, and what the rest occupy.
	alloc := map[string][2]float64{} // host -> cpus, mem
	live := map[string]int{}         // class -> runners holding capacity
	covering := map[string]int{}     // class -> runners not yet matched to a job by GitHub
	watched := map[string]int{}      // host -> runners of jobs nobody has measured, still watched
	starting := map[string]int{}     // host -> runners coming up
	warm := warmKept(s, runners, classes, hosts)
	for _, r := range runners {
		if st, ok := stopRule(s, hosts[r.Host], classes[r.Class], r, warm[r.Name]); ok {
			p.Stop = append(p.Stop, st)
			continue
		}
		if r.Container == "exited" {
			continue
		}
		cpus, mem := r.CPUs, float64(r.MemBytes)
		if c, ok := classes[r.Class]; ok && cpus == 0 && mem == 0 {
			cpus, mem = c.CPUs, float64(c.MemBytes)
		}
		a := alloc[r.Host]
		alloc[r.Host] = [2]float64{a[0] + cpus, a[1] + mem}
		live[r.Class]++
		if !r.JobKnown {
			covering[r.Class]++
		}
		if r.Watched {
			watched[r.Host]++
		}
		if r.State == "starting" {
			starting[r.Host]++
		}
	}

	// Runners up or coming up without a job beyond the jobs GitHub holds for
	// their class are spare: no job is theirs yet. A spare runner of a warm
	// class on a host that has stopped taking the class leaves: GitHub would
	// hand it the class's next job there, unasked.
	sp := spares(s, runners, p.Stop, classes, covering)
	drop := func(r Runner, reason string) {
		p.Stop = append(p.Stop, Stop{Runner: r.Name, Host: r.Host, Reason: reason})
		c := charged(r, classes)
		a := alloc[r.Host]
		alloc[r.Host] = [2]float64{a[0] - c[0], a[1] - c[1]}
		live[r.Class]--
		covering[r.Class]--
		sp.take(r)
	}
	for _, r := range sp.all() {
		h, c := hosts[r.Host], classes[r.Class]
		if ok, why := keeps(s, c, h); c.up() > 0 && sp.n[r.Class] > 0 && !ok && why != "" && h.Up {
			drop(r, "spare runner leaves: "+why+"; it would take the class's next job there unasked")
		}
	}

	// 2. Demand not covered by a runner that is starting or idle: the newest jobs of each class.
	open := Line(s.Demand, covering, s.HeadStart)

	// 3. Oldest job first; a smaller class may fill a gap a bigger one cannot use.
	hostNames := make([]string, 0, len(hosts))
	for n := range hosts {
		hostNames = append(hostNames, n)
	}
	sort.Strings(hostNames)
	deferIdx := map[string]int{}
	var d Demand
	// wait records that d gets no runner in this plan. A pending job is not
	// its class's yet, so it is no defer of the class.
	wait := func(reason string) {
		p.Line = append(p.Line, lined(d, "", reason))
		if d.Pending {
			return
		}
		if i, ok := deferIdx[d.Class]; ok {
			p.Defer[i].Count++
			return
		}
		deferIdx[d.Class] = len(p.Defer)
		p.Defer = append(p.Defer, Defer{Class: d.Class, Count: 1, Reason: reason, Priority: d.Ranked})
	}
	// kept: hosts where a job waits for room. No job that stands lower is
	// started there meanwhile: it would take the room the other waits for.
	// Running jobs are never touched for it.
	type keep struct {
		rank  int
		class string
		what  string // the job it is kept for, for the reason of the others
	}
	kept := map[string]keep{}
	// behind: classes with a job that waits for room. GitHub gives a class's
	// jobs to its runners oldest first, whichever job a runner was started
	// for: a runner started for a later, smaller job would be handed the one
	// that waits, on a host that has no room for it.
	behind := map[string]bool{}
	// pendingRoom: classes with an expedited job GitHub still holds and room
	// kept for it: the class takes a job now (Room), and GitHub sends the next
	// of its labels. pendingFor: classes with such a job at all.
	pendingRoom := map[string]bool{}
	pendingFor := map[string]bool{}
	for _, d = range open {
		if d.Pending {
			pendingFor[d.Class] = true
		}
		c, ok := classes[d.Class]
		if !ok {
			wait("unknown class")
			continue
		}
		if behind[d.Class] {
			wait("behind an older job of its class that waits for room")
			continue
		}
		if s.HighOnly != "" && d.Expedite == 0 && d.Level <= 0 {
			wait(s.HighOnly)
			behind[d.Class] = true
			continue
		}
		if c.MaxRunners > 0 && live[c.Name] >= c.MaxRunners {
			wait(fmt.Sprintf("at maxRunners %d", c.MaxRunners))
			continue
		}
		// The job's own size where it is known; the class's first estimate otherwise.
		needCPU, needMem := c.CPUs, float64(c.MemBytes)
		if d.CPUs > 0 && d.MemBytes > 0 {
			needCPU, needMem = d.CPUs, float64(d.MemBytes)
		}
		// A job nobody has measured holds more than its guess while it is watched.
		// A host that watches none takes one on the guess alone, so that such a
		// job always gets measured somewhere; the next one there needs the hold.
		holdMem := needMem
		if d.Blind && s.BlindHold > 1 {
			holdMem = needMem * s.BlindHold
		}
		// A job larger than any host of the class could ever lend would wait
		// for good: where it is, it is sized at what a host lends with no
		// runner on it, and runs there alone (see sizeOn).
		ceil := ceiling(s, c)
		on := func(h Host) (cpu, mem, hold float64, capped, ok bool) {
			fit := needCPU
			if d.MeasuredCPUs > 0 && MeasuredCores(h) {
				fit = math.Min(needCPU, d.MeasuredCPUs)
			}
			cpu, mem, capped, ok = sizeOn(h, fit, needMem, ceil)
			hold = holdMem
			if capped {
				hold = mem
			}
			return cpu, mem, hold, capped, ok
		}
		best, bestSlots := "", -1.0
		var bestYield []Runner
		var bestCPU, bestMem, bestHold float64
		capped := false
		var why, short []string
		lacking := ""       // a path no host that could otherwise take the class has
		measuredOn := false // some host counted the job's measured cores
		for _, hn := range c.Hosts {
			if _, ok := hosts[hn]; !ok {
				why = append(why, hn+" has not joined")
			}
		}
		for _, hn := range hostNames {
			h := hosts[hn]
			freeCPU, freeMem := s.free(h, alloc[hn])
			ok, reason := takes(s, c, h)
			switch {
			case !ok && reason == "":
				continue
			case !ok && strings.HasPrefix(reason, lacks):
				lacking = strings.TrimPrefix(reason, lacks)
				continue
			case !ok:
				why = append(why, reason)
				continue
			case s.MaxStarting > 0 && starting[hn] >= s.MaxStarting:
				why = append(why, fmt.Sprintf("%s has %d runners coming up; the next when they are", hn, starting[hn]))
				continue
			}
			hCPU, hMem, hHold, hCapped, lends := on(h)
			if d.MeasuredCPUs > 0 && MeasuredCores(h) {
				measuredOn = true
			}
			if !lends {
				why = append(why, fmt.Sprintf("%s %.1fcpu/%s", hn, freeCPU, gib(freeMem)))
				continue
			}
			needMem := hMem
			if watched[hn] > 0 {
				needMem = hHold
			}
			// Spare runners of other classes give up their room when the job
			// fits with it: they have no job, it has waited for one.
			var yield []Runner
			if freeCPU+1e-9 < hCPU || freeMem < needMem {
				yield = sp.yieldFor(s, h, alloc[hn], d.Class, hCPU, needMem, classes)
				if yield != nil {
					a := alloc[hn]
					for _, r := range yield {
						c := charged(r, classes)
						a = [2]float64{a[0] - c[0], a[1] - c[1]}
					}
					freeCPU, freeMem = s.free(h, a)
				}
			}
			switch {
			case yield != nil:
			case freeCPU+1e-9 < hCPU || (freeMem < hMem && (watched[hn] == 0 || hHold == hMem)):
				why = append(why, fmt.Sprintf("%s %.1fcpu/%s", hn, freeCPU, gib(freeMem)))
				short = append(short, hn)
				continue
			case watched[hn] > 0 && freeMem < hHold:
				why = append(why, fmt.Sprintf("%s %.1fcpu/%s: it watches %d unmeasured job there and takes the next with %s free or when that one has shown its size",
					hn, freeCPU, gib(freeMem), watched[hn], gib(hHold)))
				short = append(short, hn)
				continue
			}
			if k, ok := kept[hn]; ok && k.rank > rank(d) {
				why = append(why, hn+" kept for "+k.what)
				continue
			}
			if r := reservedFor(s, c, hn, hCPU, hMem, hosts, alloc, live); r != "" {
				why = append(why, hn+" reserved for "+r)
				continue
			}
			slots := math.Min(freeCPU/hCPU, freeMem/hMem)
			if hCapped {
				slots = hMem + hCPU // it runs alone wherever it goes: the most room first
			}
			// A host where nothing has to give way first.
			switch {
			case best != "" && yield != nil && bestYield == nil:
				continue
			case best == "" || yield == nil && bestYield != nil || better(h, slots, hosts[best], bestSlots):
				best, bestSlots, bestYield = hn, slots, yield
				bestCPU, bestMem, bestHold, capped = hCPU, hMem, hHold, hCapped
			}
		}
		if best == "" {
			if len(why) == 0 && lacking != "" {
				wait("no host has " + lacking)
				continue
			}
			if lacking != "" {
				why = append(why, "the others lack "+lacking)
			}
			if len(why) == 0 {
				why = append(why, "no allowed host")
			}
			showCPU, showMem, alone := needCPU, needMem, ""
			if ceil[0] > 0 && needCPU > ceil[0]+1e-9 || ceil[1] > 0 && needMem > ceil[1] {
				showCPU, showMem = math.Min(needCPU, ceil[0]), math.Min(needMem, ceil[1])
				alone = "; " + tooBig(c, needCPU, needMem, ceil) + ": it runs alone on one once one is empty"
			}
			if measuredOn && alone == "" {
				alone = fmt.Sprintf("; %.1f measured cores where only those count", d.MeasuredCPUs)
			}
			wait(fmt.Sprintf("no host with %.1fcpu/%s free (%s)%s", showCPU, gib(showMem), strings.Join(why, ", "), alone))
			behind[c.Name] = true
			for _, hn := range short {
				// A host the job would not fit even with every runner gone is not
				// kept for it: nothing would come of the wait.
				hCPU, hMem, _, _, _ := on(hosts[hn])
				if ec, em := Free(hosts[hn], 0, 0); ec+1e-9 < hCPU || em < hMem {
					continue
				}
				if k, ok := kept[hn]; !ok || rank(d) > k.rank {
					kept[hn] = keep{rank(d), c.Name, keptFor(d)}
				}
			}
			continue
		}
		if d.Pending {
			// GitHub still holds the job. The room is kept, and its class offers
			// it (Room), so that GitHub hands over the next job of its labels.
			kept[best] = keep{rank(d), c.Name, keptFor(d)}
			pendingRoom[c.Name] = true
			p.Line = append(p.Line, lined(d, "", fmt.Sprintf("GitHub still holds it; room kept on %s until GitHub gives class %s the next job of its labels", best, c.Name)))
			continue
		}
		h := hosts[best]
		for _, r := range bestYield {
			drop(r, fmt.Sprintf("gives its room to %s of %s: it had no job", cmp.Or(d.Name, "a job"), d.Class))
		}
		freeCPU, freeMem := s.free(h, alloc[best])
		reason := fmt.Sprintf("takes %.1fcpu/%s of the free %.1fcpu/%s", bestCPU, gib(bestMem), freeCPU, gib(freeMem))
		if len(bestYield) > 0 {
			reason += fmt.Sprintf(" once %d spare runner(s) without a job give it up", len(bestYield))
		}
		if d.Sized != "" {
			reason += " " + d.Sized
		}
		if capped {
			reason += "; " + tooBig(c, needCPU, needMem, ceil) + ": it runs alone on " + best
		}
		if bestHold > bestMem {
			reason += fmt.Sprintf("; holds %s while it is watched", gib(bestHold))
		}
		if cores, _ := Free(h, alloc[best][0]+bestCPU, 0); s.cpuShared(h) && cores <= 0 {
			reason += fmt.Sprintf("; cores shared: runners hold %.1fcpu of %.1f there, cpu pressure %.0f", alloc[best][0]+bestCPU, h.CPUs-h.NonRunnerCPU, h.PSICPU)
		}
		startCPU, measured := bestCPU, 0.0
		if full, _, _, _ := sizeOn(h, needCPU, needMem, ceil); full > bestCPU+1e-9 && d.MeasuredCPUs > 0 && MeasuredCores(h) {
			startCPU, measured = full, bestCPU
			reason += fmt.Sprintf("; its measured %.1f cores count, not %.1f with the margin: %s lends a cpu budget and shows no cpu pressure", bestCPU, full, best)
		}
		if d.Ranked != "" {
			reason += "; " + d.Ranked
		}
		p.Start = append(p.Start, Start{Class: c.Name, Host: best, Reason: reason, Job: d.ID, CPUs: startCPU, MemBytes: int64(bestMem), MeasuredCPUs: measured})
		p.Line = append(p.Line, lined(d, best, ""))
		a := alloc[best]
		alloc[best] = [2]float64{a[0] + bestCPU, a[1] + bestHold}
		if bestHold > bestMem {
			watched[best]++
		}
		starting[best]++
		live[c.Name]++
	}

	// 3b. Runners kept warm, from room no job waits for: not on a host kept
	// for a job, nor for a class with a job that waits.
	if s.HighOnly == "" {
		closed := map[string]bool{}
		for hn := range kept {
			closed[hn] = true
		}
		p.Start = append(p.Start, warmStarts(s, hostNames, hosts, alloc, live, starting, sp, closed, behind)...)
	}

	// 4. What is left over for classes that take only what fits. Spare
	// runners make way for a job the class takes as for any other.
	for _, r := range sp.giving(classes) {
		p.GiveWay = append(p.GiveWay, r.Name)
	}
	alloc = sp.without(alloc, classes)
	waiting := map[string]int{}
	for _, d := range p.Defer {
		waiting[d.Class] += d.Count
	}
	for _, c := range s.Classes {
		if !c.Overflow {
			continue
		}
		if p.Room == nil {
			p.Room = map[string]int{}
		}
		next := c
		if c.NextCPUs > 0 && c.NextMem > 0 {
			next.CPUs, next.MemBytes = c.NextCPUs, c.NextMem
		}
		// A host kept for a job of another class that stands above an ordinary
		// one has no room for this class's next job: it would wait there.
		open := hosts
		for name, k := range kept {
			if k.class != c.Name && k.rank > 0 {
				if len(open) == len(hosts) {
					open = maps.Clone(hosts)
				}
				delete(open, name)
			}
		}
		n := 0
		if s.BlindHold <= 1 {
			n = room(s, next, open, alloc)
		} else {
			// The next job may be one nobody has measured, and such a job is placed
			// on the guess only where none is watched; where one is, it needs the
			// hold free. An overflow class says too little rather than too much:
			// a job it does not take goes to the other runners of its labels, while
			// one it takes and cannot place waits here.
			hold := float64(c.MemBytes) * s.BlindHold
			ceil := ceiling(s, next)
			for name, h := range open {
				if ok, _ := takes(s, next, h); !ok {
					continue
				}
				nextCPU, nextMem, _, lends := sizeOn(h, next.CPUs, float64(next.MemBytes), ceil)
				if !lends {
					continue
				}
				cpu, mem := s.free(h, alloc[name])
				var byMem int
				switch {
				case c.NextMem > 0 && watched[name] == 0:
					byMem = int(mem / nextMem)
				case watched[name] == 0 && mem >= float64(c.MemBytes):
					byMem = 1 + max(0, int((mem-hold)/hold))
				default:
					byMem = int(mem / hold)
				}
				n += max(0, min(int((cpu+1e-9)/nextCPU), byMem))
			}
		}
		// Room kept for an expedited job GitHub still holds: the class takes
		// one, whatever its usual job's size.
		if pendingRoom[c.Name] {
			n = max(n, 1)
		}
		// While only high jobs are placed, a class whose jobs no rule makes
		// high takes none: they would only wait here.
		if s.HighOnly != "" && !c.MayBeHigh && !pendingFor[c.Name] {
			n = 0
		}
		if c.MaxRunners > 0 {
			n = min(n, c.MaxRunners-live[c.Name])
		}
		// A job the class takes now goes behind the ones it already holds, so
		// while one of those waits for room there is none for another, however
		// small the next one is taken to be.
		if waiting[c.Name] > 0 {
			n = 0
		}
		p.Room[c.Name] = max(0, n)
	}
	return p
}

func lined(d Demand, host, reason string) Lined {
	return Lined{ID: d.ID, Class: d.Class, Name: d.Name, Level: d.Level, Expedite: d.Expedite, Pending: d.Pending,
		Ranked: d.Ranked, Host: host, Reason: reason}
}

// expedited ranks above every level.
const expedited = 1 << 20

// rank is how a job stands against another that wants the same room: an
// expedited job above every level (the first expedited above the next),
// then by level.
func rank(d Demand) int {
	if d.Expedite > 0 {
		return expedited - d.Expedite
	}
	return d.Level
}

// keptFor names the job a host is kept for, in the reason of the others.
func keptFor(d Demand) string {
	name := d.Name
	if name == "" {
		name = "a job"
	}
	if d.Expedite > 0 {
		return "expedited " + name + " of " + d.Class
	}
	return fmt.Sprintf("a %s job of %s", levelName(d.Level), d.Class)
}

const lacks = "lacks "

// Over reports whether a pressure keeps runners off a host. A host that was
// over (was) stays so until it is a fifth under the threshold: a pressure
// that hovers at the line would otherwise open and close the host every few
// seconds, and an overflow class would take a job only to give it back.
func Over(pressure, threshold float64, was bool) bool {
	if threshold <= 0 {
		return false
	}
	if was {
		return pressure >= threshold*0.8
	}
	return pressure >= threshold
}

// takes reports whether a host may get runners of a class at all, apart from
// room. When not, reason says why for the people waiting ("" = not worth
// telling: another class's host, another OS).
func takes(s Snapshot, c Class, h Host) (ok bool, reason string) {
	switch {
	case len(c.Hosts) > 0 && !slices.Contains(c.Hosts, h.Name):
		return false, ""
	case (h.Up || h.OS != "") && osOf(h.OS) != osOf(c.OS):
		return false, "" // a job that asks for an OS never runs on another one
	case !h.Up:
		return false, h.Name + " down"
	case h.Closed != "":
		return false, h.Name + " " + h.Closed
	case Over(h.PSICPU, s.PSICPUThreshold, slices.Contains(h.Pressed, "cpu")):
		return false, fmt.Sprintf("%s cpu pressure %.0f", h.Name, h.PSICPU)
	case Over(h.PSIMem, s.PSIMemThreshold, slices.Contains(h.Pressed, "memory")):
		return false, fmt.Sprintf("%s memory pressure %.0f", h.Name, h.PSIMem)
	case Over(h.PSIIO, s.PSIIOThreshold, slices.Contains(h.Pressed, "io")):
		return false, fmt.Sprintf("%s disk pressure %.0f", h.Name, h.PSIIO)
	case c.Native && h.NoNative != "":
		return false, h.Name + ": " + h.NoNative
	case missing(c.Paths, h.Paths) != "":
		return false, lacks + missing(c.Paths, h.Paths)
	}
	return true, ""
}

// keeps reports whether runners of a class already up on h, without a job,
// stay there: as takes, except that a pressure over its threshold counts only
// once it has lasted PressureGrace. A spike of a few seconds (a compile, a
// burst of disk writes) closes the host to new runners, but does not throw
// away the warm ones that the next jobs would have found up. Closed (the
// person at the desktop, a full disk, quarantine) still counts at once.
func keeps(s Snapshot, c Class, h Host) (ok bool, reason string) {
	if h.Closed == "" && h.PressedFor < s.PressureGrace {
		h.PSICPU, h.PSIMem, h.PSIIO, h.Pressed = 0, 0, 0, nil
	}
	return takes(s, c, h)
}

// room is how many more runners of a class fit on the hosts that take it.
func room(s Snapshot, c Class, hosts map[string]Host, alloc map[string][2]float64) int {
	n := 0
	ceil := ceiling(s, c)
	for name, h := range hosts {
		if ok, _ := takes(s, c, h); ok {
			needCPU, needMem, _, lends := sizeOn(h, c.CPUs, float64(c.MemBytes), ceil)
			if !lends {
				continue
			}
			cpu, mem := s.free(h, alloc[name])
			n += max(0, int(math.Min((cpu+1e-9)/needCPU, mem/needMem)))
		}
	}
	return n
}

// lendable is the most host h could ever lend one runner: the machine less
// what is always kept free on it, within its budget. Unlike Free it leaves
// out what the runners and everyone else use now. 0 = not known (a host that
// has not answered yet).
func lendable(h Host) (cpu, mem float64) {
	if h.CPUs <= 0 || h.MemBytes <= 0 {
		return 0, 0
	}
	cpu, mem = h.CPUs, float64(h.MemBytes-h.KeepMem)
	if h.BudgetCPUs > 0 {
		cpu = math.Min(cpu, h.BudgetCPUs)
	}
	if h.BudgetMem > 0 {
		mem = math.Min(mem, float64(h.BudgetMem))
	}
	return cpu, mem
}

// ceiling is the most any host class c may go to could ever lend one runner,
// cpu and memory, whether the host is open now or not (0 = no such host is
// known). Hosts that have not answered do not count: a job does not wait for
// good on a host nobody has seen.
func ceiling(s Snapshot, c Class) [2]float64 {
	var out [2]float64
	for _, h := range s.Hosts {
		if len(c.Hosts) > 0 && !slices.Contains(c.Hosts, h.Name) || osOf(h.OS) != osOf(c.OS) {
			continue
		}
		cpu, mem := lendable(h)
		out[0], out[1] = math.Max(out[0], cpu), math.Max(out[1], mem)
	}
	return out
}

// sizeOn is what a job of cpu/mem takes on host h. A job larger than any host
// of its class could ever lend (ceil, see ceiling) would otherwise wait for
// good: on each axis it is too large on, it is sized at what h has to lend
// with no runner on it, so that it starts there once h is empty and runs
// there alone. capped says so; lends = false: h has nothing to lend it.
func sizeOn(h Host, cpu, mem float64, ceil [2]float64) (c, m float64, capped, lends bool) {
	overCPU := ceil[0] > 0 && cpu > ceil[0]+1e-9
	overMem := ceil[1] > 0 && mem > ceil[1]
	if !overCPU && !overMem {
		return cpu, mem, false, true
	}
	aloneCPU, aloneMem := Free(h, 0, 0)
	if overCPU {
		cpu = aloneCPU
	}
	if overMem {
		mem = aloneMem
	}
	return cpu, mem, true, cpu > 0 && mem > 0
}

// tooBig says why a job of cpu/mem is placed smaller than it is taken to be.
func tooBig(c Class, cpu, mem float64, ceil [2]float64) string {
	return fmt.Sprintf("its size %.1fcpu/%s is more than any host of %s can ever lend (%.1fcpu/%s at most)",
		cpu, gib(mem), c.Name, ceil[0], gib(ceil[1]))
}

// reservedFor names the class whose reserve a runner of c on host would eat
// into ("" = none). A class with reserve: N is promised room for N runners;
// those it already has count. Another class is held back only where its
// runner would take that room away, not when the room is not there anyway.
func reservedFor(s Snapshot, c Class, host string, cpus, mem float64, hosts map[string]Host, alloc map[string][2]float64, live map[string]int) string {
	var with map[string][2]float64
	for _, r := range s.Classes {
		need := r.Reserve - live[r.Name]
		if r.Name == c.Name || need <= 0 {
			continue
		}
		if with == nil {
			with = maps.Clone(alloc)
			a := with[host]
			with[host] = [2]float64{a[0] + cpus, a[1] + mem}
		}
		if before := room(s, r, hosts, alloc); room(s, r, hosts, with) < min(need, before) {
			return r.Name
		}
	}
	return ""
}

// How the reasons of the stops begin that the controller treats differently
// from the rest. A Stop's Reason is a sentence for people; these are its part
// for code.
const (
	OverMaxDuration  = "job ran longer than maxDuration " // the class's maxDuration ended the job
	ProvisionTimeout = "provision timeout"                // never listened
	ExitedBeforeJob  = "exited before a job"
	ContainerMissing = "container missing"
)

// stopRule returns the removal of a runner that no longer serves a purpose.
// A runner kept warm (see warmKept) has no idle timeout.
func stopRule(s Snapshot, h Host, c Class, r Runner, warm bool) (Stop, bool) {
	stop := func(state, format string, args ...any) (Stop, bool) {
		return Stop{Runner: r.Name, Host: r.Host, State: state, Reason: fmt.Sprintf(format, args...)}, true
	}
	switch {
	case r.Lost != "" && r.State != "":
		return stop("lost", "%s", r.Lost)
	case r.State == "" && r.Working:
		return Stop{}, false // unknown to the ledger, but never kill a running job
	case r.State == "":
		return stop("", "not in the ledger")
	case h.Name == "":
		// The host left the config: nothing can reach the container, only the ledger row goes.
		return stop("lost", "host %s is not configured", r.Host)
	case !h.Up:
		// A tunnel that is down says nothing about the job. Only runners without a
		// job are written off; busy ones wait for the agent's next snapshot.
		if (r.State == "starting" || r.State == "idle") && h.DownFor > s.HostLostAfter {
			return stop("lost", "host %s unreachable for %s", r.Host, h.DownFor.Round(time.Second))
		}
		return Stop{}, false
	case r.State == "done":
		return stop("", "job completed")
	case r.Container == "":
		return stop(failedUnlessJob(r), "%s on %s", ContainerMissing, r.Host)
	case r.Container == "exited" && r.State == "busy":
		return stop("", "runner exited during or after its job (code %d); result comes with JobCompleted", r.ExitCode)
	case r.Container == "exited":
		return stop("failed", "%s (code %d)", ExitedBeforeJob, r.ExitCode)
	case c.MaxDuration > 0 && !r.JobStartedAt.IsZero() && s.Now.Sub(r.JobStartedAt) > c.MaxDuration:
		// The one stop of a running job pumasi makes on its own: the user asked for it.
		return stop("failed", "%s%s", OverMaxDuration, c.MaxDuration)
	case r.State == "starting" && r.ListeningAt.IsZero() && s.ProvisionTimeout > 0 && s.Now.Sub(r.CreatedAt) > s.ProvisionTimeout:
		return stop("failed", "%s: not listening %s after start", ProvisionTimeout, s.ProvisionTimeout)
	case r.State != "busy" && !r.ListeningAt.IsZero() && s.IdleTimeout > 0 && s.Now.Sub(r.ListeningAt) > s.IdleTimeout && !warm:
		// A runner of a warm class is kept unless its host stopped taking the class:
		// that is why it goes, not the wait.
		if ok, why := keeps(s, c, h); c.up() > 0 && !ok && why != "" {
			return stop("failed", "host closed: %s; not kept warm there (no job %s after listening)", why, s.IdleTimeout)
		}
		return stop("failed", "idle timeout: no job %s after listening", s.IdleTimeout)
	}
	return Stop{}, false
}

func failedUnlessJob(r Runner) string {
	if r.State == "busy" {
		return ""
	}
	return "failed"
}

// free is what a runner may still take on a host: what the machine has left
// after the runners' charges and everyone else's measured use, and no more
// than the budget leaves when the host has one. Nobody sets the first number:
// it moves with the machine.
// free is what a runner may still be placed against on h, its runners
// holding a: Free, with the cores counted CPUOvercommit times where cpuShared.
func (s Snapshot) free(h Host, a [2]float64) (cpu, mem float64) {
	cpu, mem = Free(h, a[0], a[1])
	if s.cpuShared(h) {
		cpu = math.Max(0, h.CPUs*s.CPUOvercommit-h.NonRunnerCPU-a[0])
	}
	if s.memShared(h) {
		mem = s.sharedMem(h, a[1])
	}
	return cpu, mem
}

// memShared reports whether runners on h may hold more memory than it
// lends: a server (a desktop's person keeps what was promised) that
// measures memory pressure, with a threshold to stop at. Unlike cpu, memory
// that runs short is lost work, so the room a new job is placed against is
// also what is really free, see sharedMem.
func (s Snapshot) memShared(h Host) bool {
	return s.MemOvercommit > 1 && s.PSIMemThreshold > 0 && h.CPUPressureKnown && h.Kind != "desktop"
}

// sharedMem is the memory a runner may still be placed against on a host
// where memShared, its runners holding held: the least of
//   - what it lends (its budget, else the machine less the others and
//     KeepMem) MemOvercommit times, less held;
//   - what is really free: the same room less what its runners use now.
//
// A runner counts at its whole charge until its job has run size.Settle
// (a job grows after it starts, and a runner without a job will get one),
// or when nothing of it is measured; and so does every runner placed in
// this pass, the part of held over what the snapshot's runners hold.
func (s Snapshot) sharedMem(h Host, held float64) float64 {
	room := float64(h.MemBytes) - float64(h.NonRunnerMem) - float64(h.KeepMem)
	if h.BudgetMem > 0 {
		room = math.Min(room, float64(h.BudgetMem))
	}
	var charged, used float64
	for _, r := range s.Runners {
		if r.Host != h.Name || r.State == "done" {
			continue
		}
		charged += float64(r.MemBytes)
		if r.UsedMem <= 0 || r.Watched || r.State != "busy" || r.JobStartedAt.IsZero() || s.Now.Sub(r.JobStartedAt) < settle {
			used += float64(r.MemBytes)
		} else {
			used += float64(min(r.UsedMem, r.MemBytes))
		}
	}
	used += math.Max(0, held-charged)
	return math.Max(0, math.Min(room*s.MemOvercommit-held, room-used))
}

// settle: see size.Settle (decide does not import size).
const settle = 3 * time.Minute

// HostFree is free for a host whose runners hold cpus and mem, as placement
// counts it: the cores CPUOvercommit times where they are shared.
func (s Snapshot) HostFree(h Host, cpus, mem float64) (float64, float64) {
	return s.free(h, [2]float64{cpus, mem})
}

// CPUShare is how many times placement counts h's cores: CPUOvercommit
// where they are shared (see cpuShared), else 1.
func (s Snapshot) CPUShare(h Host) float64 {
	if s.cpuShared(h) {
		return s.CPUOvercommit
	}
	return 1
}

// cpuShared reports whether runners on h may hold more cpu than its cores.
// CPU is a rate: jobs that share a core take longer, nothing is lost, and
// cpu pressure says when they do. Memory is not: it is never counted twice.
// Only on a server that lends without a cpu budget (a desktop's person and a
// budget's promise keep every core they were promised) and measures cpu
// pressure, with a threshold to stop at.
func (s Snapshot) cpuShared(h Host) bool {
	return s.CPUOvercommit > 1 && s.PSICPUThreshold > 0 && h.CPUPressureKnown && h.Kind != "desktop" && h.BudgetCPUs <= 0
}

// MeasuredCores reports whether placement counts a measured job's cores, not
// its estimate with the margin, against h's cpu: h lends a cpu budget and
// cannot show cpu pressure (a Mac, Windows, a desktop without PSI). The
// margin over a job's largest run is for memory, which a job runs out of;
// cpu it only shares, and slows. Counted with the margin, a budget runs one
// job where two fit: jobs that use 4.4 and 3.3 cores are 5.3 and 3.9 with
// it, over a budget of 8. A host that shows cpu pressure is left as it is:
// there the pressure says when cores are short. Memory always counts whole,
// and so does a job nothing is measured of.
func MeasuredCores(h Host) bool { return h.BudgetCPUs > 0 && !h.CPUPressureKnown }

// Free is free for a host whose runners hold cpus and mem.
func Free(h Host, cpus, held float64) (cpu, mem float64) {
	a := [2]float64{cpus, held}
	cpu = h.CPUs - a[0] - h.NonRunnerCPU
	mem = float64(h.MemBytes) - a[1] - float64(h.NonRunnerMem) - float64(h.KeepMem)
	if h.BudgetCPUs > 0 {
		cpu = math.Min(cpu, h.BudgetCPUs-a[0])
	}
	if h.BudgetMem > 0 {
		mem = math.Min(mem, float64(h.BudgetMem)-a[1])
	}
	return math.Max(cpu, 0), math.Max(mem, 0)
}

// better ranks servers before desktops, then more free slots, then name (callers iterate by name).
func better(h Host, slots float64, cur Host, curSlots float64) bool {
	if (h.Kind == "server") != (cur.Kind == "server") {
		return h.Kind == "server"
	}
	return slots > curSlots+1e-9
}

// Line is the waiting jobs in the order they are given room. covering says
// how many runners of each class are up without a job yet: that many of the
// class's oldest jobs are theirs and not in the line. A pending job comes
// last in its class: GitHub gives it to the class after the jobs it holds.
func Line(demand []Demand, covering map[string]int, headStart time.Duration) []Demand {
	byClass := map[string][]Demand{}
	for _, d := range demand {
		byClass[d.Class] = append(byClass[d.Class], d)
	}
	var open []Demand
	for c, ds := range byClass {
		sort.Slice(ds, func(i, j int) bool { return inClass(ds[i], ds[j]) })
		inherit(ds)
		held := 0
		for _, d := range ds {
			if !d.Pending {
				held++
			}
		}
		open = append(open, ds[min(covering[c], held):]...)
	}
	sort.Slice(open, func(i, j int) bool { return before(open[i], open[j], headStart) })
	return open
}

// inClass is the order GitHub gives a class's jobs to its runners: the
// oldest first, and a job it has not given the class yet after all of them.
func inClass(a, b Demand) bool {
	if a.Pending != b.Pending {
		return b.Pending
	}
	return less(a, b)
}

// inherit gives a class's waiting jobs (in class order) the standing of the
// most urgent job behind them: its level, and its place when it is
// expedited. GitHub hands a class's jobs to its runners oldest first,
// whichever job a runner was started for: an urgent job is served only after
// those before it, so they move up with it.
func inherit(ds []Demand) {
	for i := len(ds) - 2; i >= 0; i-- {
		next := ds[i+1]
		if rank(next) <= rank(ds[i]) {
			continue
		}
		if next.Expedite > 0 {
			ds[i].Expedite = next.Expedite
		}
		ds[i].Level = max(ds[i].Level, next.Level)
		name := next.Name
		if name == "" {
			name = "a job"
		}
		ds[i].Ranked = "ahead of " + name + " in its class, which is " + next.Ranked
		if strings.HasPrefix(next.Ranked, "ahead of ") {
			ds[i].Ranked = next.Ranked // the same job further back pulls both
		}
	}
}

// before is the line: expedited jobs first, in the order they were
// expedited; then by age, a job of level L counting as headStart*L older.
// However high a job's level, one that has waited long enough goes first.
func before(a, b Demand, headStart time.Duration) bool {
	if (a.Expedite > 0) != (b.Expedite > 0) {
		return a.Expedite > 0
	}
	if a.Expedite != b.Expedite {
		return a.Expedite < b.Expedite
	}
	if a.Expedite > 0 {
		return inClass(a, b) // one class: its own and the jobs it pulls
	}
	ta, tb := a.FirstSeen.Add(-time.Duration(a.Level)*headStart), b.FirstSeen.Add(-time.Duration(b.Level)*headStart)
	if !ta.Equal(tb) {
		return ta.Before(tb)
	}
	return less(a, b)
}

func levelName(l int) string {
	switch {
	case l > 0:
		return "high"
	case l < 0:
		return "low"
	}
	return "normal"
}

func less(a, b Demand) bool {
	if !a.FirstSeen.Equal(b.FirstSeen) {
		return a.FirstSeen.Before(b.FirstSeen)
	}
	if a.Class != b.Class {
		return a.Class < b.Class
	}
	return a.ID < b.ID
}

// missing is the first of want that is not in have ("" = all are there).
func missing(want, have []string) string {
	for _, p := range want {
		if !slices.Contains(have, p) {
			return p
		}
	}
	return ""
}

func osOf(os string) string {
	if os == "" {
		return "linux"
	}
	return os
}

func gib(b float64) string { return fmt.Sprintf("%.1fG", b/(1<<30)) }
