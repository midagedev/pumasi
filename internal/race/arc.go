package race

// The three ways teams run self-hosted runners, on the same four hosts and
// the same stream: default runners (actions/runner installed as a service,
// one per machine or several hand-sized per machine), Actions Runner
// Controller (ARC) runner scale sets on a k3s cluster of the Linux hosts with
// the Mac on default runners beside it, and pumasi.
//
// What would make each claim true, written before the runs (seeds 1-10, the
// paces 35-55s, 25-40s and 15-25s, the drift cases of DriftTable):
//
//  1. "pumasi waits less than default runners." True at a pace only if
//     pumasi's p90 and max wait are both lower than those of the one runner
//     per machine and of the several runners per machine sized to the largest
//     job (fixed). Against the setups tuned with the stream known in advance
//     (fixed-per-class, fixed-split) it is not claimed; their numbers are shown.
//  2. "pumasi waits less than ARC when nothing changes." True at a pace only
//     if pumasi's p90 and max are both lower than ARC's with requests tuned
//     from the same knowledge fixed-per-class gets, scaling from zero, pods
//     coming up as pumasi's runners do. Where ARC is lower on any of median,
//     p90 or max, that is said.
//  3. "When jobs grow after the requests were set, ARC kills jobs or
//     overflows hosts, and pumasi does neither." True only if, with requests
//     tuned before the change: ARC with memory limit = request has jobs
//     OOMKilled and minutes lost in a drift case; ARC without a limit has
//     seconds over some host's memory in a drift case; and pumasi has no job
//     killed and no second over a host's memory in every drift case.
//  4. "The Mac cannot join k3s, so its jobs run on default runners beside
//     the cluster." True if no macOS job lands on a k3s node in any run, and
//     every macOS job runs on the Mac's default runners. Whether the Mac's
//     jobs wait less on pumasi is claimed only if their p90 is lower there.
//  5. "k3s costs memory and cpu on every node." True by the cited figures;
//     the waits are shown with and without that cost, and pumasi's own agent
//     and controller, not measured, are charged nothing.
//  6. Room held by runners with no job is shown for all three, with one
//     definition: the room a runner reserves while it has no job (a default
//     runner's slot, a scheduled pod's requests, a pumasi runner's estimate).
//     If pumasi holds more, that is said.
//
// The model of ARC, and where each figure comes from (docs/design.md,
// "Against default runners and k3s with ARC", has the links):
//
//   - One runner scale set per Linux class, as pumasi has; the Mac cannot
//     join k3s, so the macOS jobs run on the Mac's default runners, as a team
//     would keep them: fixed-per-class's, two of 8G as the stream stands.
//   - A scale set wants minRunners plus the jobs assigned to it, unbounded
//     (the chart's defaults: minRunners 0, maxRunners unset; the listener's
//     min(minRunners+assigned, maxRunners)). Each job gets an ephemeral
//     runner pod; GitHub hands a listening pod its class's oldest job.
//   - The scheduler binds a pending pod to a node where its requests fit what
//     the node has allocatable less the requests bound there, scoring
//     LeastAllocated (the default); nothing it measures counts. A pod that fits
//     nowhere waits, and does not hold back the pods behind it.
//   - Allocatable is Host.Room less what k3s and ARC's own pods use: the same
//     room every setup has, as if the operator set system-reserved for the
//     host's other use and memory reserve (and a desktop's budget). That is
//     the generous reading.
//   - Requests are tuned as fixed-per-class is: each class's largest job,
//     memory rounded up to a whole GiB, known in advance. CPU is
//     compressible, so the request is its average cores over pumasi's
//     cpuOvercommit, the sharing pumasi allows itself, with no cpu limit.
//     No margin over the largest job: the stream is known in advance.
//     ARCMargin adds pumasi's, ARCPeakCPU requests peak cores.
//   - A pod comes up as a pumasi runner does once placed (sc.provision), by
//     assumption; ARCFast and ARCSlow are a faster and a slower one.
//   - Memory limit = request: the kernel kills a job the moment it passes it
//     (fail fast, the case kindest to ARC: the issues cited report pods that
//     hang until a 10 minute timeout). It is rerun once at once; killed again,
//     it stays failed (the jobs that need it come all the same). Without a
//     limit, a job uses what it needs and the node may overflow. Eviction
//     under node memory pressure is not modelled.
//   - A desktop someone sits at: the harness has no such variant for any
//     setup, so none is run.

import (
	"math"
	"slices"
)

// What k3s and ARC use on each node. Server: k3s server with a workload, 6%
// of a core and 1596-1606M (docs.k3s.io, resource profiling, the 95th
// percentile); with ARC's controller (the chart's example 128Mi) and a
// listener per scale set (64Mi each: an assumption, nobody measured one),
// 0.05 core between them (an assumption). Agent: 3% of a core, 275M idle.
const (
	k3sServerCPU, k3sServerMem = 0.06 + 0.05, 1.6 + 0.4
	k3sAgentCPU, k3sAgentMem   = 0.03, 0.275
	k3sServer                  = "linux-server"
)

// ARC is a k3s cluster of the Linux hosts running ARC runner scale sets,
// with the Mac's default runners beside it.
type ARC struct {
	Name, Setup string
	// Req: what each Linux class's runner pod requests: cores, GiB.
	Req map[string][2]float64
	// Limit: a pod's memory limit is its request.
	Limit      bool
	MinRunners int
	// A pod takes Scale times what a pumasi runner takes to come up, and
	// Extra seconds more, from the job's assignment.
	Scale, Extra float64
	// NoSys: k3s and ARC's pods charged nothing.
	NoSys bool
	// Out: Linux hosts left out of the cluster (they run nothing).
	Out []string
	// DeskCPU: the desktop's allocatable cores are this share of its room
	// (0 = all of it), as a kubelet's system-reserved would set them.
	// DeskLast: the desktop is tainted PreferNoSchedule, so a pod goes there
	// only when no other node fits it.
	DeskCPU  float64
	DeskLast bool
	// Mac: the default runners of the macOS jobs.
	Mac []Slot
}

// ARCTuned is ARC with requests tuned from jobs as fixed-per-class is,
// memory limit = request, scaling from zero, pods coming up as pumasi's
// runners; the Mac's default runners are fixed-per-class's.
func ARCTuned(jobs []Job) ARC {
	a := ARC{Name: "arc", Setup: "k3s on the Linux hosts, a runner scale set per class; pods request each class's largest job (memory to the GiB, average cores / cpuOvercommit), limit = request, minRunners 0; the Mac on 2 default runners",
		Req: map[string][2]float64{}, Limit: true, Scale: 1}
	size := classSizes(jobs)
	for _, c := range Classes {
		if c.OS != "linux" {
			continue
		}
		var cpu float64
		for _, k := range Kinds {
			if k.Class == c.Name {
				cpu = math.Max(cpu, Job{Dur: k.Dur[1], CPU: k.CPU[1], Mem: k.Mem[1]}.alone().CPUs)
			}
		}
		for _, j := range jobs {
			if kindOf(j.Kind).Class == c.Name {
				cpu = math.Max(cpu, j.alone().CPUs)
			}
		}
		a.Req[c.Name] = [2]float64{math.Ceil(cpu/1.5*10) / 10, size[c.Name][1]}
	}
	for _, s := range PerClass(jobs).Slots {
		if s.Host == "mac-mini" {
			a.Mac = append(a.Mac, s)
		}
	}
	return a
}

// sys is what k3s and ARC's pods use on h.
func (a ARC) sys(h Host) (cpu, mem float64) {
	switch {
	case a.NoSys || h.OS != "linux" || slices.Contains(a.Out, h.Name):
		return 0, 0
	case h.Name == k3sServer:
		return k3sServerCPU, k3sServerMem
	}
	return k3sAgentCPU, k3sAgentMem
}

// Alloc is what node h has allocatable for pods: cores, GiB.
func (a ARC) Alloc(h Host) (cpu, mem float64) {
	rc, rm := h.Room()
	sc, sm := a.sys(h)
	if a.DeskCPU > 0 && h.Kind == "desktop" {
		rc *= a.DeskCPU
	}
	return rc - sc, float64(rm)/gb - sm
}

type pod struct {
	class    string
	exists   float64 // when ARC's chain made it
	host     string  // "" = pending
	ready    float64
	run      *run
	cpu, mem float64 // requested
}

// RunARC runs the stream on a. Each round: jobs that ended or were killed
// free their pod; each scale set makes pods up to minRunners plus its jobs;
// the scheduler binds pending pods that fit; a listening pod takes its
// class's oldest job; a macOS job goes to an idle default runner on the Mac.
func RunARC(a ARC, sc Scenario, jobs []Job) Result {
	res := Result{Name: a.Name, Setup: a.Setup, Waits: make([]float64, len(jobs))}
	m := newMachines()
	for _, h := range Hosts {
		m.sys[h.Name], _ = a.sys(h)
	}
	started := make([]bool, len(jobs))
	tries := make([]int, len(jobs))
	ends := make([]float64, len(jobs))
	mac := make([]*run, len(a.Mac))
	var pods []*pod
	var demand []int
	done, seq := 0, 0
	arr := newArrivals(jobs)
	var idleCPU, idleMem, ticks float64
	begin := func(ji int, host string, t float64) *run {
		if !started[ji] {
			started[ji] = true
			res.Waits[ji] = math.Max(0, t-arr.at[ji])
		}
		return start(ji, host, t, jobs)
	}
	for t := 0.0; done < len(jobs); t += Tick {
		if t > 24*3600 {
			panic("race: " + a.Name + " never ran every job")
		}
		var runs []*run
		for _, p := range pods {
			if p.run != nil {
				runs = append(runs, p.run)
			}
		}
		for _, r := range mac {
			if r != nil {
				runs = append(runs, r)
			}
		}
		pace := m.pace(t, runs, jobs)
		var again []int // killed, to run again
		for i, r := range mac {
			if r != nil && r.end > 0 {
				ends[r.job] = r.end
				mac[i] = nil
				done++
			}
		}
		keep := pods[:0:0]
		for _, p := range pods {
			if r := p.run; r != nil {
				if r.end > 0 {
					ends[r.job] = r.end
					done++
					continue
				}
				if a.Limit && r.mem > p.mem+1e-9 {
					res.Summary.Killed++
					res.Summary.LostSecs += t - r.started
					res.Kills = append(res.Kills, Kill{T: t, ID: jobs[r.job].ID, Host: p.host, Ran: t - r.started, Final: tries[r.job] >= 1})
					if tries[r.job]++; tries[r.job] < 2 {
						again = append(again, r.job)
					} else {
						res.Summary.Failed++
						ends[r.job] = t
						done++
					}
					continue
				}
			}
			keep = append(keep, p)
		}
		pods = keep
		demand = append(demand, arr.due(t, ends)...)
		demand = append(demand, again...)

		// The Mac's default runners take their jobs at once.
		for _, ji := range slices.Clone(demand) {
			if classOf(kindOf(jobs[ji].Kind).Class).OS == "linux" {
				continue
			}
			if i := slices.Index(mac, nil); i >= 0 {
				mac[i] = begin(ji, a.Mac[i].Host, t)
				if jobs[ji].Mem > a.Mac[i].Mem+1e-9 && tries[ji] == 0 {
					res.Summary.OverRunner++
				}
				demand = slices.DeleteFunc(demand, func(x int) bool { return x == ji })
			}
		}
		// Each scale set wants minRunners plus the jobs assigned to it.
		for _, c := range Classes {
			req, ok := a.Req[c.Name]
			if !ok {
				continue
			}
			want := a.MinRunners
			for _, ji := range demand {
				if kindOf(jobs[ji].Kind).Class == c.Name {
					want++
				}
			}
			have := 0
			for _, p := range pods {
				if p.class == c.Name {
					have++
					if p.run != nil {
						want++
					}
				}
			}
			for ; have < want; have++ {
				pods = append(pods, &pod{class: c.Name, exists: t + a.Extra, cpu: req[0], mem: req[1]})
			}
			// Fewer wanted: the newest pods without a job go, unbound first.
			for i := len(pods) - 1; i >= 0 && have > want; i-- {
				if p := pods[i]; p.class == c.Name && p.run == nil && p.host == "" {
					pods, have = slices.Delete(pods, i, i+1), have-1
				}
			}
			for i := len(pods) - 1; i >= 0 && have > want; i-- {
				if p := pods[i]; p.class == c.Name && p.run == nil {
					pods, have = slices.Delete(pods, i, i+1), have-1
				}
			}
		}
		// The scheduler: requests against allocatable, LeastAllocated.
		usedCPU, usedMem := map[string]float64{}, map[string]float64{}
		for _, p := range pods {
			if p.host != "" {
				usedCPU[p.host] += p.cpu
				usedMem[p.host] += p.mem
			}
		}
		for _, p := range pods {
			if p.host != "" || t < p.exists {
				continue
			}
			best, bestScore := "", math.Inf(-1)
			for _, h := range Hosts {
				if !classOf(p.class).on(h) || slices.Contains(a.Out, h.Name) {
					continue
				}
				ac, am := a.Alloc(h)
				fc, fm := ac-usedCPU[h.Name]-p.cpu, am-usedMem[h.Name]-p.mem
				if fc < -1e-9 || fm < -1e-9 {
					continue
				}
				score := (fc/ac + fm/am) / 2
				if a.DeskLast && h.Kind == "desktop" {
					score -= 10 // below any node without the taint
				}
				if score > bestScore {
					best, bestScore = h.Name, score
				}
			}
			if best == "" {
				continue
			}
			seq++
			p.host, p.ready = best, t+a.Scale*sc.provision(seq)
			usedCPU[best] += p.cpu
			usedMem[best] += p.mem
		}
		// A listening pod takes its class's oldest job.
		for _, p := range pods {
			if p.host == "" || p.run != nil || t < p.ready {
				continue
			}
			i := slices.IndexFunc(demand, func(ji int) bool { return kindOf(jobs[ji].Kind).Class == p.class })
			if i < 0 {
				continue
			}
			ji := demand[i]
			demand = slices.Delete(demand, i, i+1)
			if jobs[ji].Mem > p.mem+1e-9 && tries[ji] == 0 {
				res.Summary.OverRunner++
			}
			p.run = begin(ji, p.host, t)
		}

		fr := newFrame(t, done, ids(jobs, demand))
		m.frame(&fr, pace)
		var ic, im float64
		for _, h := range Hosts {
			hf := fr.host(h.Name)
			hf.SysCPU, hf.SysMem = a.sys(h)
		}
		for _, p := range pods {
			if p.host == "" {
				continue
			}
			x := Running{ResCPU: p.cpu, ResMem: p.mem, Starting: p.run == nil}
			if p.run != nil {
				j := jobs[p.run.job]
				x.ID, x.Kind, x.CPU, x.Mem = j.ID, j.Kind, round2(p.run.cpu), round2(p.run.mem)
			} else {
				ic, im = ic+p.cpu, im+p.mem
			}
			fr.host(p.host).Jobs = append(fr.host(p.host).Jobs, x)
		}
		for i, s := range a.Mac {
			r := mac[i]
			if r == nil {
				ic, im = ic+s.CPU, im+s.Mem
				continue
			}
			j := jobs[r.job]
			fr.host(s.Host).Jobs = append(fr.host(s.Host).Jobs, Running{ID: j.ID, Kind: j.Kind, Slot: i + 1, ResCPU: s.CPU, ResMem: s.Mem, CPU: round2(r.cpu), Mem: round2(r.mem)})
		}
		idleCPU, idleMem, ticks = idleCPU+ic, idleMem+im, ticks+1
		res.Idle.PeakMem = math.Max(res.Idle.PeakMem, round2(im))
		res.Frames = append(res.Frames, fr)
	}
	res.Idle.HeldCPU, res.Idle.HeldMem = round2(idleCPU/ticks), round2(idleMem/ticks)
	res.Arrived = arr.at
	summarize(&res, jobs, ends)
	return res
}
