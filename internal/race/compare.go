package race

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/midagedev/pumasi/internal/size"
)

// ARC's variants, each changing one thing of ARCTuned.

// ARCMin1 keeps one pod listening per scale set (minRunners 1).
func ARCMin1(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.MinRunners = "arc-min1", 1
	a.Setup += "; minRunners 1"
	return a
}

// ARCNoLimit has no memory limit: a job past its request uses what it needs.
func ARCNoLimit(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.Limit = "arc-nolimit", false
	a.Setup += "; no memory limit"
	return a
}

// ARCFast: a pod comes up in half a pumasi runner's time (assumption: a
// cached image's pod goes from Pending to Running in about a second).
func ARCFast(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.Scale = "arc-fast", 0.5
	a.Setup += "; pods up in half a pumasi runner's time"
	return a
}

// ARCSlow: a pod takes 20s more than a pumasi runner (assumption, from the
// reports of 20-90s between a job's assignment and its start).
func ARCSlow(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.Extra = "arc-slow", 20
	a.Setup += "; pods up 20s later than a pumasi runner"
	return a
}

// ARCMargin requests memory with the margin pumasi adds to the largest run
// it measured (size.Margin), as one would who does not know the stream in
// advance.
func ARCMargin(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name = "arc-margin"
	a.Setup += fmt.Sprintf("; memory requests %g times the largest job", size.Margin)
	for c, r := range a.Req {
		a.Req[c] = [2]float64{r[0], math.Ceil(r[1]*size.Margin*10) / 10}
	}
	return a
}

// ARCPeakCPU requests each class's largest job's peak cores, the slots of
// fixed-per-class, with no cpu shared beyond them.
func ARCPeakCPU(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name = "arc-peakcpu"
	a.Setup += "; cpu requests at the largest job's peak cores"
	for c, s := range classSizes(jobs) {
		if r, ok := a.Req[c]; ok {
			a.Req[c] = [2]float64{s[0], r[1]}
		}
	}
	return a
}

// ARCPacked requests each class's median job's memory (rounded up to half a
// GiB), with no limit: more pods fit, and a large job may overflow its node.
func ARCPacked(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.Limit = "arc-packed", false
	a.Setup += "; memory requests at the class's median job, no limit"
	for c, r := range a.Req {
		var mems []float64
		for _, j := range jobs {
			if kindOf(j.Kind).Class == c {
				mems = append(mems, j.Mem)
			}
		}
		if len(mems) > 0 {
			a.Req[c] = [2]float64{r[0], math.Ceil(quantile(mems, 0.5)*2) / 2}
		}
	}
	return a
}

// ARCNoDesktop leaves the desktop out of the cluster.
func ARCNoDesktop(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.Out = "arc-nodesktop", []string{"wsl-desktop"}
	a.Setup += "; the desktop not a node"
	return a
}

// ARCDeskBudget holds the desktop's pods to its cpu budget in real use: its
// allocatable cores are its room / cpuOvercommit, since pods request their
// average cores / cpuOvercommit (an operator's system-reserved).
func ARCDeskBudget(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.DeskCPU = "arc-deskbudget", 1/1.5
	a.Setup += "; the desktop's allocatable cores its room / 1.5, so that its pods' use stays in its budget"
	return a
}

// ARCDeskLast taints the desktop PreferNoSchedule: a pod goes there only when
// no server fits it, as pumasi uses a desktop last.
func ARCDeskLast(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.DeskLast = "arc-desklast", true
	a.Setup += "; the desktop tainted PreferNoSchedule"
	return a
}

// ARCNoSys charges nothing for k3s and ARC's own pods.
func ARCNoSys(jobs []Job) ARC {
	a := ARCTuned(jobs)
	a.Name, a.NoSys = "arc-nosys", true
	a.Setup += "; k3s charged nothing"
	return a
}

func arcSetup(name string, mk func([]Job) ARC) Setup {
	return Setup{name, func(sc Scenario, jobs []Job) Result { return RunARC(mk(jobs), sc, jobs) }}
}

// fixedSetup runs f and counts the room its idle runners' slots reserve.
func fixedSetup(name string, mk func([]Job) Fixed) Setup {
	return Setup{name, func(sc Scenario, jobs []Job) Result {
		f := mk(jobs)
		x := RunFixed(f, jobs)
		var cpu, mem float64
		for _, fr := range x.Frames {
			for _, s := range f.Slots {
				cpu, mem = cpu+s.CPU, mem+s.Mem
			}
			for _, h := range fr.Hosts {
				for _, r := range h.Jobs {
					cpu, mem = cpu-r.ResCPU, mem-r.ResMem
				}
			}
		}
		var linux float64
		for _, fr := range x.Frames {
			for _, s := range f.Slots {
				if s.Host != "mac-mini" {
					linux += s.Mem
				}
			}
			for _, h := range fr.Hosts {
				for _, r := range h.Jobs {
					if h.Name != "mac-mini" {
						linux -= r.ResMem
					}
				}
			}
		}
		n := float64(len(x.Frames))
		x.Idle.HeldCPU, x.Idle.HeldMem, x.Idle.LinuxMem = round2(cpu/n), round2(mem/n), round2(linux/n)
		return x
	}}
}

// Compared are the setups CompareTable sets side by side: default runners
// (one per machine, and the three ways of several per machine), ARC on k3s
// with the Mac beside it (as tuned, and each sensitivity), and pumasi
// without runners kept warm and as configured (warm and ahead on).
var Compared = []Setup{
	fixedSetup("fixed-one", func([]Job) Fixed { return One() }),
	fixedSetup("fixed", func([]Job) Fixed { return Uniform() }),
	fixedSetup("fixed-split", Split),
	fixedSetup("fixed-per-class", PerClass),
	arcSetup("arc", ARCTuned),
	arcSetup("arc-min1", ARCMin1),
	arcSetup("arc-fast", ARCFast),
	arcSetup("arc-slow", ARCSlow),
	arcSetup("arc-margin", ARCMargin),
	arcSetup("arc-peakcpu", ARCPeakCPU),
	arcSetup("arc-packed", ARCPacked),
	arcSetup("arc-nosys", ARCNoSys),
	arcSetup("arc-nodesktop", ARCNoDesktop),
	arcSetup("arc-deskbudget", ARCDeskBudget),
	arcSetup("arc-desklast", ARCDeskLast),
	{"pumasi-nowarm", func(sc Scenario, jobs []Job) Result { sc.Warm, sc.Ahead = 0, true; return RunPumasi(sc, jobs) }},
	{"pumasi", func(sc Scenario, jobs []Job) Result { sc.Ahead = true; return RunPumasi(sc, jobs) }},
}

// ComparePaces: the film's pace, the busy one, and the busiest the docs use.
var ComparePaces = [][2]float64{{35, 55}, {25, 40}, {15, 25}}

// CompareRow is a setup's figures in one variant at one pace, averaged over seeds.
type CompareRow struct {
	Pace, Variant, Setup string
	Median, P90, Max     float64
	// The macOS jobs' waits, and the share of them that ran on the Mac.
	MacMedian, MacP90, MacMax, MacOnMac float64
	// Per run: jobs past their runner's memory, killed (reruns included),
	// failed for good, minutes the killed runs had run, seconds some host's
	// jobs used more than its room.
	Over, Killed, Failed, LostMin, HostOverSecs float64
	// Room reserved by runners with no job, on average: cores, GiB, and
	// GiB on the Linux hosts.
	IdleCPU, IdleMem, IdleLinux float64
	// SlowP90: the p90 of how much longer jobs ran than alone. DeskSecs,
	// MacSecs: seconds the desktop's, the Mac's jobs used more cores than
	// the host lends (its cpu budget).
	SlowP90, DeskSecs, MacSecs float64
	// Jobs by host, per run, in Hosts' order.
	PerHost []float64
}

// Compare runs each setup in each variant at the given paces over seeds 1..n.
func Compare(setups []Setup, variants []Variant, paces [][2]float64, n int) []CompareRow {
	var out []CompareRow
	for _, every := range paces {
		for _, v := range variants {
			for _, st := range setups {
				row := CompareRow{Pace: fmt.Sprintf("%g-%gs", every[0], every[1]), Variant: v.Name, Setup: st.Name, PerHost: make([]float64, len(Hosts))}
				f := 1 / float64(n)
				for seed := 1; seed <= n; seed++ {
					sc := Film
					sc.Seed, sc.Every = uint64(seed), every
					v.Set(&sc)
					jobs := Stream(sc)
					x := st.Run(sc, jobs)
					s := x.Summary
					row.Median += s.MedianWait * f
					row.P90 += s.P90Wait * f
					row.Max += s.MaxWait * f
					row.Over += float64(s.OverRunner) * f
					row.Killed += float64(s.Killed) * f
					row.Failed += float64(s.Failed) * f
					row.LostMin += s.LostSecs / 60 * f
					row.HostOverSecs += s.HostOverSecs * f
					row.IdleCPU += x.Idle.HeldCPU * f
					row.IdleMem += x.Idle.HeldMem * f
					row.IdleLinux += idleLinux(x) * f
					row.SlowP90 += s.P90Slowdown * f
					row.DeskSecs += budgetOver(x, "wsl-desktop") * f
					row.MacSecs += budgetOver(x, "mac-mini") * f
					var mac []float64
					for i, j := range jobs {
						if classOf(kindOf(j.Kind).Class).OS == "macos" {
							mac = append(mac, x.Waits[i])
						}
					}
					row.MacMedian += quantile(mac, 0.5) * f
					row.MacP90 += quantile(mac, 0.9) * f
					row.MacMax += slices.Max(mac) * f
					on := where(x)
					var macs, onMac float64
					for _, j := range jobs {
						h := on[j.ID]
						row.PerHost[slices.IndexFunc(Hosts, func(x Host) bool { return x.Name == h })] += f
						if classOf(kindOf(j.Kind).Class).OS == "macos" {
							macs++
							if h == "mac-mini" {
								onMac++
							}
						}
					}
					row.MacOnMac += onMac / macs * f
				}
				out = append(out, row)
			}
		}
	}
	return out
}

// idleLinux is the memory runners with no job held on the Linux hosts, on
// average: a fixed setup's figure, or the runners and pods still without a
// job in the frames.
func idleLinux(x Result) float64 {
	if x.Idle.LinuxMem > 0 {
		return x.Idle.LinuxMem
	}
	var mem float64
	for _, fr := range x.Frames {
		for _, h := range Hosts {
			if h.OS != "linux" {
				continue
			}
			for _, r := range fr.host(h.Name).Jobs {
				if r.Starting {
					mem += r.ResMem
				}
			}
		}
	}
	return mem / float64(len(x.Frames))
}

// budgetOver is how long the jobs on host used more cores than its cpu
// budget, in all.
func budgetOver(x Result, host string) float64 {
	h := Hosts[slices.IndexFunc(Hosts, func(h Host) bool { return h.Name == host })]
	var secs float64
	for _, fr := range x.Frames {
		var c float64
		for _, r := range fr.host(h.Name).Jobs {
			c += r.CPU
		}
		if h.BudgetCPUs > 0 && c > h.BudgetCPUs+1e-9 {
			secs += Tick
		}
	}
	return secs
}

// where is the host each job (by ID) ran on, the last time it ran.
func where(x Result) map[int]string {
	on := map[int]string{}
	for _, fr := range x.Frames {
		for _, h := range fr.Hosts {
			for _, r := range h.Jobs {
				if r.ID != 0 {
					on[r.ID] = h.Name
				}
			}
		}
	}
	return on
}

// CompareVariants: runners and pods coming up in 8s, and as native runners
// did on real hosts with jobs that need others.
var CompareVariants = []Variant{Variants[0], Variants[2]}

// CompareTable is Compare of Compared at ComparePaces in CompareVariants, seeds 1-10.
func CompareTable() string {
	return compareTable(Compare(Compared, CompareVariants, ComparePaces, 10))
}

func compareTable(rows []CompareRow) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', tabwriter.AlignRight)
	var hosts []string
	for _, h := range Hosts {
		hosts = append(hosts, h.Name)
	}
	fmt.Fprintf(w, "pushes every\trunners come up\tsetup\tmedian wait\tp90\tmax\tmac jobs: median\tp90\tmax\ton the mac\tpast runner's memory\tkilled\tfailed\tlost min\tsecs over a host\tp90 slowdown\tsecs over desktop's cpu\tover mac's cpu\tidle cpu held\tidle mem held\ton linux\tjobs on %s\t\n", strings.Join(hosts, "/"))
	for _, r := range rows {
		var per []string
		for _, n := range r.PerHost {
			per = append(per, fmt.Sprintf("%.0f", n))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%.0f%%\t%.1f\t%.1f\t%.1f\t%.1f\t%.0f\t%.2f\t%.0f\t%.0f\t%.1f\t%.1fG\t%.1fG\t%s\t\n", r.Pace, r.Variant, r.Setup, mmss(r.Median), mmss(r.P90), mmss(r.Max),
			mmss(r.MacMedian), mmss(r.MacP90), mmss(r.MacMax), 100*r.MacOnMac, r.Over, r.Killed, r.Failed, r.LostMin, r.HostOverSecs, r.SlowP90, r.DeskSecs, r.MacSecs, r.IdleCPU, r.IdleMem, r.IdleLinux, strings.Join(per, "/"))
	}
	w.Flush()
	var sysCPU, sysMem float64
	a := ARC{}
	for _, h := range Hosts {
		c, m := a.sys(h)
		sysCPU, sysMem = sysCPU+c, sysMem+m
	}
	fmt.Fprintf(&b, "(seeds 1-10, figures per run; idle held: the room runners with no job reserve, a default runner's slot, a scheduled pod's requests, a pumasi runner's estimate; arc also gives k3s and its own pods %.2fcpu/%.2fG on the Linux nodes, all the time)\n", sysCPU, sysMem)
	return b.String()
}

// FilmScene is one scenario of FilmCompare: a key, the scenario, its jobs,
// and each setup's run (Result.Name is the setup).
type FilmScene struct {
	Key      string   `json:"key"` // "steady", "grow30"
	Name     string   `json:"name"`
	Scenario Scenario `json:"scenario"`
	Jobs     []Job    `json:"jobs"`
	Runs     []Result `json:"runs"`
}

// FilmComparison is what the film's comparison shows, frame by frame.
type FilmComparison struct {
	Hosts  []HostRoom  `json:"hosts"`
	Scenes []FilmScene `json:"scenes"`
}

// FilmCompare runs the film's scenario (race.Film) on one default runner per
// machine, ARC as tuned and pumasi as configured (warm and ahead on), and
// the same with every job 30% bigger (Drifts[0]) on the setups sized
// before the change: per-class, ARC with limit = request and with no
// limit, and pumasi, as DriftRun runs them.
func FilmCompare() FilmComparison {
	var out FilmComparison
	for _, h := range Hosts {
		c, m := h.Room()
		out.Hosts = append(out.Hosts, HostRoom{Name: h.Name, OS: h.OS, CPU: c, Mem: round2(float64(m) / gb)})
	}
	sc := Film
	jobs := Stream(sc)
	steady := FilmScene{Key: "steady", Name: "none", Scenario: sc, Jobs: jobs}
	for _, st := range Compared {
		if st.Name == "fixed-one" || st.Name == "arc" || st.Name == "pumasi" {
			x := st.Run(sc, jobs)
			x.Name = st.Name
			steady.Runs = append(steady.Runs, x)
		}
	}
	grow := Film
	grow.Drift = Drifts[0]
	rs := DriftRun(grow)
	g := FilmScene{Key: "grow30", Name: grow.Drift.Name, Scenario: grow, Jobs: Stream(grow), Runs: []Result{Named(rs, "fixed-per-class"), Named(rs, "arc"), Named(rs, "arc-nolimit"), Named(rs, "pumasi")}}
	out.Scenes = append(out.Scenes, steady, g)
	return out
}
