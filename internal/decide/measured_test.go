package decide

import (
	"strings"
	"testing"
)

// budgeted is a host that lends a cpu budget of 8 and cannot show cpu
// pressure (a Mac): 10 cores, 24G lent.
func budgeted() Host {
	return Host{Name: "mac", Kind: "server", OS: "linux", Up: true, CPUs: 10, MemBytes: 32 * gb, BudgetCPUs: 8, BudgetMem: 24 * gb,
		NonRunnerCPU: 1, NonRunnerMem: 4 * gb, KeepMem: 2 * gb}
}

// Two measured jobs of 4.4 and 3.3 cores are 5.3 and 3.9 with the margin:
// over the budget of 8 together. Where only measured cores count, the second
// starts beside the first; the start keeps the estimate's cores for its
// runner and says what was counted.
func TestMeasuredCoresAgainstABudget(t *testing.T) {
	run := Runner{Name: "a", Class: "linux-s", Host: "mac", State: "busy", Container: "running", JobKnown: true, Working: true,
		CPUs: 5.3, MemBytes: 8 * gb, MeasuredCPUs: 5.3 / 1.2}
	d := demand("linux-s", 1)
	d[0].CPUs, d[0].MemBytes, d[0].MeasuredCPUs = 3.9, 6*gb, 3.9/1.2
	p := Decide(snap([]Host{budgeted()}, d, []Runner{run}))
	if len(p.Start) != 1 {
		t.Fatalf("started %v, deferred %v", starts(p), p.Defer)
	}
	st := p.Start[0]
	if st.CPUs != 3.9 || st.MeasuredCPUs != 3.9/1.2 || !strings.Contains(st.Reason, "its measured 3.2 cores count, not 3.9 with the margin") {
		t.Fatalf("start %+v", st)
	}
	// A host that shows cpu pressure counts the estimates: the second waits.
	h := budgeted()
	h.CPUPressureKnown = true
	if p := Decide(snap([]Host{h}, d, []Runner{run})); len(p.Start) != 0 {
		t.Fatalf("with cpu pressure known: started %v", starts(p))
	}
	// So does a host with no budget.
	h = budgeted()
	h.BudgetCPUs, h.CPUs = 0, 9
	if p := Decide(snap([]Host{h}, d, []Runner{run})); len(p.Start) != 0 {
		t.Fatalf("with no budget: started %v", starts(p))
	}
	// A job nothing is measured of counts its estimate.
	blind := demand("linux-s", 1)
	blind[0].CPUs, blind[0].MemBytes = 3.9, 6*gb
	if p := Decide(snap([]Host{budgeted()}, blind, []Runner{run})); len(p.Start) != 0 {
		t.Fatalf("unmeasured job: started %v", starts(p))
	}
	// Memory counts whole: a measured job too big for what memory is left waits.
	big := demand("linux-s", 1)
	big[0].CPUs, big[0].MemBytes, big[0].MeasuredCPUs = 1.2, 17*gb, 1
	if p := Decide(snap([]Host{budgeted()}, big, []Runner{run})); len(p.Start) != 0 {
		t.Fatalf("memory: started %v", starts(p))
	}
}
