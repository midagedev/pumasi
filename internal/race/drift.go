package race

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
)

// Drifts are the changes DriftTable puts the setups through, one at a time.
var Drifts = []Drift{
	{Name: "jobs grow 30%", Grow: 1.3},
	{Name: "heavy jobs every push", Heavy: 1},
	{Name: "a new 5-7G pr check", New: true},
	{Name: "nightly batches", Nightly: true},
}

// DriftRun is sc after its drift on the fixed runners sized before it (by
// the stream of sc.Before()), on per-class runners sized again by the
// stream after it (the one setup that saw the change), on pumasi as
// configured (warm and ahead on), which measured the jobs as they were
// before, and on ARC with requests tuned before it, with memory limit =
// request and with no limit, and tuned again by the stream after it. Each
// Result's Name is its setup (see Named).
func DriftRun(sc Scenario) []Result {
	before, after := Stream(sc.Before()), Stream(sc)
	refit := PerClass(after)
	refit.Name = "fixed-per-class, sized again"
	arcRefit := ARCTuned(after)
	arcRefit.Name = "arc, sized again"
	p := sc
	p.Ahead = true
	pumasi := RunPumasi(p, after)
	pumasi.Name = "pumasi"
	return []Result{
		RunFixed(PerClass(before), after),
		RunFixed(Split(before), after),
		RunFixed(Uniform(), after),
		RunFixed(refit, after),
		pumasi,
		RunARC(ARCTuned(before), sc, after),
		RunARC(ARCNoLimit(before), sc, after),
		RunARC(arcRefit, sc, after),
	}
}

// Named is the run of rs whose setup is name; it panics when there is none.
func Named(rs []Result, name string) Result {
	for _, x := range rs {
		if x.Name == name {
			return x
		}
	}
	panic("race: no run " + name)
}

// DriftSeeds: the seeds DriftTable averages over. A change that goes wrong
// once in many runs (a host's memory overrun at one seed) shows only with
// this many, and the table counts the runs it happened in beside the mean.
const DriftSeeds = 40

// DriftTable is DriftRun for each of Drifts and for none, at two paces,
// averaged over seeds 1-DriftSeeds.
func DriftTable() string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "pushes every\tchange\tsetup\tmedian wait\tp90 wait\tmax wait\tmac jobs p90\tmax\tjobs past their runner's memory\tmost host memory\tsecs over a host's memory\truns over it\tkilled\truns with one\tfailed\tlost min\tsecs over the mac's cpu\t")
	const n = DriftSeeds
	for _, every := range [][2]float64{{35, 55}, {25, 40}} {
		for _, d := range append([]Drift{{Name: "none"}}, Drifts...) {
			type sum struct {
				Summary
				macP90, macMax, macOver float64
				overRuns, killRuns      int
			}
			sums := map[string]*sum{}
			var names []string
			for seed := uint64(1); seed <= n; seed++ {
				sc := Film
				sc.Seed, sc.Every, sc.Drift = seed, every, d
				jobs := Stream(sc)
				for _, x := range DriftRun(sc) {
					t := sums[x.Name]
					if t == nil {
						t = &sum{}
						sums[x.Name] = t
						names = append(names, x.Name)
					}
					s := x.Summary
					t.MedianWait += s.MedianWait / n
					t.P90Wait += s.P90Wait / n
					t.MaxWait += s.MaxWait / n
					t.OverRunner += s.OverRunner
					t.HostMemPeak = max(t.HostMemPeak, s.HostMemPeak)
					t.HostOverSecs += s.HostOverSecs / n
					t.Killed += s.Killed
					t.Failed += s.Failed
					t.LostSecs += s.LostSecs / n
					if s.HostOverSecs > 0 {
						t.overRuns++
					}
					if s.Killed > 0 {
						t.killRuns++
					}
					var mac []float64
					for i, j := range jobs {
						if classOf(kindOf(j.Kind).Class).OS == "macos" {
							mac = append(mac, x.Waits[i])
						}
					}
					if len(mac) > 0 {
						t.macP90 += quantile(mac, 0.9) / n
						t.macMax += slices.Max(mac) / n
					}
					t.macOver += budgetOver(x, "mac-mini") / n
				}
			}
			for _, name := range names {
				t := sums[name]
				fmt.Fprintf(w, "%g-%gs\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%.1f\t%.0f%%\t%.0f\t%d/%d\t%.1f\t%d/%d\t%.1f\t%.1f\t%.0f\t\n", every[0], every[1], d.Name, name, mmss(t.MedianWait), mmss(t.P90Wait), mmss(t.MaxWait),
					mmss(t.macP90), mmss(t.macMax), float64(t.OverRunner)/n, 100*t.HostMemPeak, t.HostOverSecs, t.overRuns, n, float64(t.Killed)/n, t.killRuns, n, float64(t.Failed)/n, t.LostSecs/60, t.macOver)
			}
		}
	}
	w.Flush()
	fmt.Fprintf(&b, "(mean of %d runs, seeds 1-%d; fixed runners sized by the stream before the change, pumasi measured it, arc's requests tuned before it; jobs past memory, killed (reruns included), failed for good, minutes the killed runs had run: per run; runs over it, runs with one: of the %d, how many had any; most host memory: the highest of any seed, share of the host's room)\n", n, n, n)
	return b.String()
}
