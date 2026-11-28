package race

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
)

// The same scenario gives the same numbers: the film's can be made again.
func TestRunIsDeterministic(t *testing.T) {
	a, _ := json.Marshal(Run(Film))
	b, _ := json.Marshal(Run(Film))
	if string(a) != string(b) {
		t.Fatal("two runs of one scenario differ")
	}
}

// Each setup runs every job once, never before it arrived, and ends with none waiting.
func TestEverySetupRunsEveryJob(t *testing.T) {
	r := Run(Film)
	if len(r.Runs) != 7 {
		t.Fatalf("%d runs, want 7", len(r.Runs))
	}
	for _, x := range r.Runs {
		last := x.Frames[len(x.Frames)-1]
		if last.Done != len(r.Jobs) || len(last.Waiting) != 0 {
			t.Fatalf("%s: last frame done %d of %d, %d waiting", x.Name, last.Done, len(r.Jobs), len(last.Waiting))
		}
		for i, w := range x.Waits {
			if w < 0 {
				t.Fatalf("%s: job %d started before it came", x.Name, r.Jobs[i].ID)
			}
		}
		// A job runs on one host, in one stretch of frames.
		where := map[int]string{}
		ended := map[int]bool{}
		for _, f := range x.Frames {
			seen := map[int]bool{}
			for _, h := range f.Hosts {
				for _, j := range h.Jobs {
					if j.ID == 0 {
						continue
					}
					if ended[j.ID] || (where[j.ID] != "" && where[j.ID] != h.Name) || seen[j.ID] {
						t.Fatalf("%s: job %d runs twice or moves (t=%g)", x.Name, j.ID, f.T)
					}
					where[j.ID], seen[j.ID] = h.Name, true
				}
			}
			for id := range where {
				if !seen[id] {
					ended[id] = true
				}
			}
		}
		if len(where) != len(r.Jobs) {
			t.Fatalf("%s: %d jobs ran, want %d", x.Name, len(where), len(r.Jobs))
		}
	}
}

// Neither setup runs a host out of memory: the fixed runners are sized so
// that they cannot, and pumasi places within what is free.
func TestNoHostRunsOutOfMemory(t *testing.T) {
	r := Run(Film)
	room := map[string]float64{}
	for _, h := range r.Hosts {
		room[h.Name] = h.Mem
	}
	for _, f := range r.Fixed {
		held := map[string]float64{}
		for _, s := range f.Slots {
			held[s.Host] += s.Mem
		}
		for h, m := range held {
			if m > room[h]+1e-9 {
				t.Fatalf("%s: runners of %s are sized for %.1fG, room %.1fG", f.Name, h, m, room[h])
			}
		}
	}
	for _, x := range r.Runs {
		for _, f := range x.Frames {
			for _, h := range f.Hosts {
				var used float64
				for _, j := range h.Jobs {
					used += j.Mem
				}
				if used > room[h.Name]+1e-9 {
					t.Fatalf("%s: %s uses %.1fG at %gs, room %.1fG", x.Name, h.Name, used, f.T, room[h.Name])
				}
			}
		}
	}
}

// Jobs that want twice the cores of their host get half of what they want,
// run twice as long, and the host's cpu pressure rises past the controller's line.
func TestSharedCoresSlowJobsDown(t *testing.T) {
	h := Hosts[3] // linux-spare: 16 cores
	const n = 8
	var jobs []Job
	var runs []*run
	for i := range n {
		jobs = append(jobs, Job{ID: i + 1, Kind: "lint", Dur: 100, CPU: (2*h.CPUs - h.OtherCPU) / n, Mem: 1})
	}
	for i := range jobs {
		runs = append(runs, start(i, h.Name, 0, jobs))
		runs[i].work = 500 // up to pace, far from its end
		jobs[i].Dur = 1000
	}
	m := newMachines()
	var pace map[string]float64
	for i := 1; i <= 30; i++ {
		pace = m.pace(float64(i)*Tick, runs, jobs)
	}
	if p := pace[h.Name]; p < 0.49 || p > 0.51 {
		t.Fatalf("pace %.2f, want 0.5", p)
	}
	if w := runs[0].work - 500; w < 29.5 || w > 30.5 {
		t.Fatalf("a minute of ticks did %.1fs, want 30s", w)
	}
	if m.psi[h.Name] <= PSICPUThreshold {
		t.Fatalf("pressure %.0f, want above %d", m.psi[h.Name], PSICPUThreshold)
	}
	if pace["linux-server"] != 1 || m.psi["linux-server"] != 0 {
		t.Fatal("an idle host slowed down")
	}
}

// pumasi gives a time to every job that waits, and the first time it gives
// is within a minute at the median, at the busiest pace with long-tailed runs.
func TestForecastOfTheWait(t *testing.T) {
	sc := Film
	sc.Every, sc.Tails = [2]float64{12, 20}, true
	st := ETA(sc, 3)
	if st.Waited < 50 || st.Told != st.Waited {
		t.Fatalf("%d of %d waiting jobs given a time", st.Told, st.Waited)
	}
	if st.FirstMedian > 60 || st.InBand < 0.5 {
		t.Fatalf("median error %.0fs, %.0f%% within 60s/30%%", st.FirstMedian, 100*st.InBand)
	}
}

// Runners kept warm take most jobs the moment they come at a pace the hosts
// keep up with: the median wait drops below the time a runner takes to come
// up, most warm runners get a job, and few go without one.
func TestWarmRunnersTakeJobsAsTheyCome(t *testing.T) {
	var with, without []float64
	var st Idle
	for seed := uint64(1); seed <= 3; seed++ {
		sc := Film
		sc.Seed = seed
		jobs := Stream(sc)
		w := RunPumasi(sc, jobs)
		sc.Warm = 0
		n := RunPumasi(sc, jobs)
		with, without = append(with, w.Summary.MedianWait), append(without, n.Summary.MedianWait)
		st.WarmStarted, st.WarmServed, st.Stopped = st.WarmStarted+w.Idle.WarmStarted, st.WarmServed+w.Idle.WarmServed, st.Stopped+w.Idle.Stopped
	}
	for i := range with {
		if with[i] >= Film.Provision || without[i] < Film.Provision {
			t.Fatalf("median waits with warm %v, without %v", with, without)
		}
	}
	if st.WarmStarted == 0 || float64(st.WarmServed) < 0.7*float64(st.WarmStarted) || st.Stopped > st.WarmStarted/10 {
		t.Fatalf("warm runners: %+v", st)
	}
}

// Fixed runners sized once do not see the jobs change: grown jobs run past
// their runners' memory and over the hosts', and a class whose heavy jobs
// come more often than it was sized for has its queue grow. pumasi, which
// measured the jobs as they were, keeps every host within its memory and
// its longest wait shorter.
func TestDriftAfterTheFixedRunnersWereSized(t *testing.T) {
	for seed := uint64(1); seed <= 3; seed++ {
		sc := Film
		sc.Seed, sc.Drift = seed, Drifts[0] // jobs grow
		rs := DriftRun(sc)
		perClass, refit, pumasi := Named(rs, "fixed-per-class"), Named(rs, "fixed-per-class, sized again"), Named(rs, "pumasi")
		if perClass.Summary.OverRunner == 0 || perClass.Summary.HostOverSecs == 0 {
			t.Fatalf("seed %d, grown jobs on runners sized before: %+v", seed, perClass.Summary)
		}
		if refit.Summary.OverRunner != 0 || pumasi.Summary.HostOverSecs != 0 {
			t.Fatalf("seed %d: sized again %+v, pumasi %+v", seed, refit.Summary, pumasi.Summary)
		}
		sc.Drift = Drifts[1] // heavy jobs every push
		rs = DriftRun(sc)
		if p, f := Named(rs, "pumasi").Summary.MaxWait, Named(rs, "fixed-per-class").Summary.MaxWait; p >= f {
			t.Fatalf("seed %d, heavy jobs: pumasi waits up to %gs, per-class sized before %gs", seed, p, f)
		}
	}
}

// With no drift, the stream is the one it always was.
func TestNoDriftIsTheSameStream(t *testing.T) {
	sc := Film
	sc.Drift = Drift{Name: "none"}
	a, b := Stream(sc), Stream(Film)
	if len(a) != len(b) || a[10] != b[10] {
		t.Fatalf("streams differ")
	}
}

// With Needs, a job that needs another comes only after that one ended: after
// it started, Delay later, in every setup.
func TestNeedsComeAfterTheirParent(t *testing.T) {
	sc := Film
	sc.Needs = true
	r := Run(sc)
	idx := map[int]int{}
	n := 0
	for i, j := range r.Jobs {
		idx[j.ID] = i
		if j.After != 0 {
			n++
		}
	}
	if n == 0 {
		t.Fatal("no job needs another")
	}
	for _, x := range r.Runs {
		for i, j := range r.Jobs {
			if j.After == 0 {
				if x.Arrived[i] != j.At {
					t.Fatalf("%s: job %d came at %g, not %g", x.Name, j.ID, x.Arrived[i], j.At)
				}
				continue
			}
			p := idx[j.After]
			if start := x.Arrived[p] + x.Waits[p]; x.Arrived[i] < start+j.Delay {
				t.Fatalf("%s: job %d came at %g, before job %d started at %g", x.Name, j.ID, x.Arrived[i], j.After, start)
			}
		}
	}
}

// Native runners come up as they did on real hosts: median near 4.8s, one in
// ten past 5.7s.
func TestNativeProvision(t *testing.T) {
	sc := Film
	sc.Native = true
	var d []float64
	for i := range 2000 {
		d = append(d, sc.provision(i))
	}
	slices.Sort(d)
	if m := d[len(d)/2]; m < 4.2 || m > 5.4 {
		t.Fatalf("median %.1fs", m)
	}
	if p := d[len(d)*9/10]; p < 5.7 || p > 12 {
		t.Fatalf("p90 %.1fs", p)
	}
	if d[len(d)-1] > 36 {
		t.Fatalf("max %.1fs", d[len(d)-1])
	}
}

// pumasi places within the hosts' memory: no job is lost to it, and no host
// is pressed for memory, with native runners and jobs that need others.
func TestPumasiDoesNotPressMemory(t *testing.T) {
	sc := Film
	sc.Native, sc.Needs = true, true
	for _, x := range Run(sc).Runs {
		if x.Setup == "" || x.Name[:min(6, len(x.Name))] != "pumasi" {
			continue
		}
		if x.Summary.OOM != 0 || x.Summary.MemPressSecs != 0 {
			t.Fatalf("%s: %d jobs lost to memory, %gs pressed", x.Name, x.Summary.OOM, x.Summary.MemPressSecs)
		}
	}
}

// With jobs that need others, a runner started as the needed job is about
// to end is up when the job comes: such jobs wait less, and nearly every
// runner started ahead is taken by one.
func TestAheadRunnersAreUpWhenTheJobComes(t *testing.T) {
	var plain, ahead []float64
	var started, taken int
	for seed := uint64(1); seed <= 4; seed++ {
		sc := Film
		sc.Seed, sc.Native, sc.Provision, sc.Needs, sc.Warm = seed, true, 4.8, true, 0
		jobs := Stream(sc)
		a := RunPumasi(sc, jobs)
		sc.Ahead = true
		b := RunPumasi(sc, jobs)
		for i, j := range jobs {
			if j.After != 0 {
				plain, ahead = append(plain, a.Waits[i]), append(ahead, b.Waits[i])
			}
		}
		started, taken = started+b.Idle.AheadStarted, taken+b.Idle.AheadServed
	}
	if p, q := quantile(plain, 0.5), quantile(ahead, 0.5); q > p/2 {
		t.Fatalf("median wait of jobs that need others: %.1fs ahead, %.1fs without", q, p)
	}
	if started == 0 || float64(taken) < 0.9*float64(started) {
		t.Fatalf("%d runners started ahead, %d taken", started, taken)
	}
}

// Every compared setup runs every job, with jobs that need others too: each
// job is seen running, and the last frame has all done and none waiting.
func TestEveryComparedSetupRunsEveryJob(t *testing.T) {
	for _, needs := range []bool{false, true} {
		sc := Film
		sc.Needs, sc.Native = needs, needs
		jobs := Stream(sc)
		for _, st := range Compared {
			x := st.Run(sc, jobs)
			last := x.Frames[len(x.Frames)-1]
			if last.Done != len(jobs) || len(last.Waiting) != 0 {
				t.Fatalf("%s: last frame done %d of %d, %d waiting", st.Name, last.Done, len(jobs), len(last.Waiting))
			}
			if on := where(x); len(on) != len(jobs) {
				t.Fatalf("%s: %d jobs ran, want %d", st.Name, len(on), len(jobs))
			}
			for i, w := range x.Waits {
				if w < 0 {
					t.Fatalf("%s: job %d started before it came", st.Name, jobs[i].ID)
				}
			}
		}
	}
}

// arcRuns are ARC's runs on the film's stream, busy, with jobs that need
// others, and grown after the requests were set.
func arcRuns() []Result {
	var out []Result
	for _, mk := range []func([]Job) ARC{ARCTuned, ARCMin1, ARCNoLimit, ARCPacked, ARCPeakCPU, ARCSlow} {
		for _, sc := range []Scenario{Film, {Seed: 3, Pushes: 18, Every: [2]float64{15, 25}, Provision: 8, Native: true, Needs: true}} {
			out = append(out, RunARC(mk(Stream(sc)), sc, Stream(sc)))
			sc.Drift = Drifts[0]
			out = append(out, RunARC(mk(Stream(sc.Before())), sc, Stream(sc)))
		}
	}
	return out
}

// The scheduler never binds pods whose requests pass a node's allocatable,
// and nothing runs on a k3s node but pods.
func TestARCNeverBindsPastAllocatable(t *testing.T) {
	a := ARC{}
	for _, x := range arcRuns() {
		for _, f := range x.Frames {
			for _, h := range Hosts {
				if h.OS != "linux" {
					continue
				}
				ac, am := a.Alloc(h)
				var c, m float64
				for _, r := range f.host(h.Name).Jobs {
					if r.Slot != 0 {
						t.Fatalf("%s: a default runner on k3s node %s", x.Name, h.Name)
					}
					c, m = c+r.ResCPU, m+r.ResMem
				}
				if c > ac+1e-9 || m > am+1e-9 {
					t.Fatalf("%s: %s has %.2fcpu/%.2fG requested at %gs, allocatable %.2f/%.2f", x.Name, h.Name, c, m, f.T, ac, am)
				}
			}
		}
	}
}

// The Mac cannot join k3s: with ARC, every macOS job runs on the Mac's
// default runners and no Linux job runs on the Mac.
func TestARCMacJobsStayOffK3s(t *testing.T) {
	for _, x := range arcRuns() {
		for _, f := range x.Frames {
			for _, h := range f.Hosts {
				for _, r := range h.Jobs {
					if r.ID == 0 {
						continue
					}
					mac := classOf(kindOf(r.Kind).Class).OS == "macos"
					if mac != (h.Name == "mac-mini") || (mac && r.Slot == 0) {
						t.Fatalf("%s: %s (job %d) on %s, slot %d", x.Name, r.Kind, r.ID, h.Name, r.Slot)
					}
				}
			}
		}
	}
}

// A job past its pod's memory limit (= its request) is killed the moment it
// passes it, rerun once, killed again and left failed; without a limit it
// runs to its end and counts as past its runner's memory.
func TestARCKillsAtTheLimit(t *testing.T) {
	jobs := []Job{{ID: 1, Kind: "lint", At: 0, Dur: 100, CPU: 0.5, Mem: 5}}
	a := ARC{Name: "arc", Req: map[string][2]float64{"pr-checks": {1, 4}}, Limit: true, Scale: 1}
	x := RunARC(a, Film, jobs)
	s := x.Summary
	// Its memory passes 4G 15s in (0.3 + 0.7 * el/20 of 5G): killed at the next tick, twice.
	if s.Killed != 2 || s.Failed != 1 || s.OverRunner != 1 || s.LostSecs < 30 || s.LostSecs > 36 {
		t.Fatalf("killed %d, failed %d, over %d, lost %gs", s.Killed, s.Failed, s.OverRunner, s.LostSecs)
	}
	a.Limit = false
	s = RunARC(a, Film, jobs).Summary
	if s.Killed != 0 || s.Failed != 0 || s.OverRunner != 1 || s.Done < 100 {
		t.Fatalf("no limit: killed %d, failed %d, over %d, done %g", s.Killed, s.Failed, s.OverRunner, s.Done)
	}
	// Jobs grown 30% after the requests were set: killed with the limit,
	// over a host's memory without it.
	for seed := uint64(1); seed <= 3; seed++ {
		sc := Film
		sc.Seed, sc.Drift = seed, Drifts[0]
		rs := DriftRun(sc)
		arc, nolimit := Named(rs, "arc").Summary, Named(rs, "arc-nolimit").Summary
		if arc.Killed == 0 || arc.LostSecs == 0 || arc.HostOverSecs != 0 || nolimit.Killed != 0 || nolimit.HostOverSecs == 0 {
			t.Fatalf("seed %d: limit %+v, no limit %+v", seed, arc, nolimit)
		}
	}
}

// The comparison the film shows is the same every time, and its runs are
// the ones the tables print: every job done, ARC with a limit killing grown
// jobs, without one going over a host's memory, and pumasi doing neither.
func TestFilmCompare(t *testing.T) {
	a, _ := json.Marshal(FilmCompare())
	b, _ := json.Marshal(FilmCompare())
	if string(a) != string(b) {
		t.Fatal("two runs of the comparison differ")
	}
	fc := FilmCompare()
	var keys []string
	runs := map[string]Summary{}
	for _, s := range fc.Scenes {
		keys = append(keys, s.Key)
		for _, x := range s.Runs {
			last := x.Frames[len(x.Frames)-1]
			if last.Done != len(s.Jobs) || len(x.Waits) != len(s.Jobs) {
				t.Fatalf("%s/%s: done %d of %d", s.Key, x.Name, last.Done, len(s.Jobs))
			}
			runs[s.Key+"/"+x.Name] = x.Summary
			// Each kill it counts is kept: a job's last try for each job
			// that failed, and the time the killed runs had run.
			final, ran := 0, 0.0
			for _, k := range x.Kills {
				if k.Final {
					final++
				}
				ran += k.Ran
			}
			if len(x.Kills) != x.Summary.Killed || final != x.Summary.Failed || math.Abs(ran-x.Summary.LostSecs) > 1e-6 {
				t.Errorf("%s/%s: %d kills (%d final, %.1fs), killed %d failed %d lost %.1fs", s.Key, x.Name,
					len(x.Kills), final, ran, x.Summary.Killed, x.Summary.Failed, x.Summary.LostSecs)
			}
		}
	}
	want := []string{"steady/fixed-one", "steady/arc", "steady/pumasi", "grow30/fixed-per-class", "grow30/arc", "grow30/arc-nolimit", "grow30/pumasi"}
	if !slices.Equal(keys, []string{"steady", "grow30"}) || len(runs) != len(want) {
		t.Fatalf("scenes %v, runs %v", keys, runs)
	}
	for _, k := range want {
		if _, ok := runs[k]; !ok {
			t.Fatalf("no run %s", k)
		}
	}
	if g := runs["grow30/arc"]; g.Killed == 0 || g.Failed == 0 {
		t.Fatalf("grown jobs under limit = request: %+v", g)
	}
	if g, p := runs["grow30/arc-nolimit"], runs["grow30/pumasi"]; g.HostOverSecs == 0 || p.HostOverSecs != 0 || p.Killed != 0 {
		t.Fatalf("no limit %+v, pumasi %+v", g, p)
	}
}

// The desktop held to its cpu budget is over it for less time than ARC as
// tuned, and the desktop used last runs fewer jobs than either.
func TestARCDeskVariants(t *testing.T) {
	on := func(x Result) (n int) {
		for _, h := range where(x) {
			if h == "wsl-desktop" {
				n++
			}
		}
		return n
	}
	var a, b float64
	var nt, nl int
	for seed := uint64(1); seed <= 5; seed++ {
		sc := Film
		sc.Seed, sc.Every = seed, [2]float64{15, 25}
		jobs := Stream(sc)
		tuned := RunARC(ARCTuned(jobs), sc, jobs)
		a += budgetOver(tuned, "wsl-desktop")
		b += budgetOver(RunARC(ARCDeskBudget(jobs), sc, jobs), "wsl-desktop")
		nt += on(tuned)
		nl += on(RunARC(ARCDeskLast(jobs), sc, jobs))
	}
	if a == 0 || b >= a {
		t.Fatalf("secs over the desktop's cpu: tuned %g, held to its budget %g", a, b)
	}
	if nl >= nt {
		t.Fatalf("jobs on the desktop: tainted %d, as tuned %d", nl, nt)
	}
}
