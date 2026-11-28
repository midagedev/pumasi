package decide

import (
	"reflect"
	"testing"
)

// Two servers and a desktop; class "pinned" may run only on "a" (its hosts:),
// "any" anywhere. "a" has more room than "b", so without the rule "any"
// would go there.
func spareSnap(anyJobs int) Snapshot {
	a := Host{Name: "a", Kind: "server", Up: true, CPUs: 16, MemBytes: 64 * gb, BudgetCPUs: 12, BudgetMem: 48 * gb}
	b := Host{Name: "b", Kind: "server", Up: true, CPUs: 8, MemBytes: 32 * gb, BudgetCPUs: 4, BudgetMem: 16 * gb}
	d := desktop()
	s := snap([]Host{a, b, d}, demand("any", anyJobs), nil)
	s.Classes = []Class{
		{Name: "any", CPUs: 4, MemBytes: 4 * gb, MaxRunners: 10},
		{Name: "pinned", CPUs: 8, MemBytes: 24 * gb, MaxRunners: 2, Hosts: []string{"a"}},
	}
	return s
}

// A job that can go elsewhere goes to the server that is no class's only home.
func TestSparesTheOnlyHome(t *testing.T) {
	if got := starts(Decide(spareSnap(1))); !reflect.DeepEqual(got, []string{"any@b"}) {
		t.Fatalf("started %v, want any@b", got)
	}
}

// Once "b" is full, a job that would leave "a" without room for the pinned
// class's next job goes to the desktop first; one that leaves room may use "a".
func TestEatsTheOnlyHomeLast(t *testing.T) {
	got := starts(Decide(spareSnap(3)))
	want := []string{"any@b", "any@a", "any@desk1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
}
