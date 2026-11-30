package decide

import (
	"testing"
	"time"
)

// A server whose runners' estimates hold most of what it lends while they
// use a fifth of it: with memOvercommit a big job is placed there, because
// its whole estimate fits in what is really free. Without it, it waits.
func TestMemOvercommitPlacesAgainstWhatIsReallyFree(t *testing.T) {
	diag := Class{Name: "diag", CPUs: 8, MemBytes: 20 * gb}
	host := Host{Name: "srv", Kind: "server", Up: true, CPUs: 64, MemBytes: 123 * gb, BudgetMem: 110 * gb,
		KeepMem: 4 * gb, NonRunnerMem: 6 * gb, CPUPressureKnown: true}
	now := t0.Add(time.Hour)
	busy := func(name string, held, used int64, ran time.Duration) Runner {
		return Runner{Name: name, Class: "diag", Host: "srv", State: "busy", JobKnown: true, Container: "running", Working: true,
			CreatedAt: now.Add(-ran - time.Minute), ListeningAt: now.Add(-ran - time.Minute), JobStartedAt: now.Add(-ran),
			CPUs: 8, MemBytes: held, UsedMem: used}
	}
	// 92G held by estimates, 20G of it used, every job past its first minutes.
	rs := []Runner{busy("a", 37*gb, 1*gb, 20*time.Minute), busy("b", 21*gb, 15*gb, 9*time.Minute),
		busy("c", 25*gb, 1*gb, 30*time.Minute), busy("d", 9*gb, 3*gb, 12*time.Minute)}
	job := Demand{ID: "j", Name: "PR Diagnostics", Class: "diag", FirstSeen: now.Add(-10 * time.Minute), CPUs: 17.4, MemBytes: 36*gb + 6*gb/10}
	mk := func(over float64, rs []Runner, extra ...Demand) Plan {
		s := snap([]Host{host}, append([]Demand{job}, extra...), rs)
		s.Now, s.Classes, s.PSIMemThreshold, s.MemOvercommit = now, []Class{diag}, 10, over
		return Decide(s)
	}

	if p := mk(1, rs); len(p.Start) != 0 {
		t.Fatalf("off: the job should wait for 36.6G held room, got starts %+v", p.Start)
	}
	p := mk(1.5, rs)
	if len(p.Start) != 1 || p.Start[0].Host != "srv" {
		t.Fatalf("1.5: the job should start on srv, got starts %+v defers %+v", p.Start, p.Defer)
	}

	// Two such jobs: the first is counted whole at once, so the second
	// waits (really free 110-20-36.6 = 53.4G would still take it, but held
	// 92+36.6+36.6 = 165.2G is over 1.5 times 110 = 165G).
	two := Demand{ID: "k", Name: "PR Diagnostics", Class: "diag", FirstSeen: now.Add(-9 * time.Minute), CPUs: 17.4, MemBytes: 36*gb + 6*gb/10}
	if p := mk(1.5, rs, two); len(p.Start) != 1 {
		t.Fatalf("two jobs at 1.5: one should start, got %d", len(p.Start))
	}

	// A runner whose job started a minute ago counts at its whole charge:
	// what it uses now says nothing yet.
	young := append([]Runner{}, rs...)
	young[1] = busy("b", 70*gb, 1*gb, time.Minute)
	young[3] = busy("d", 9*gb, 3*gb, time.Minute)
	if p := mk(2, young); len(p.Start) != 0 {
		t.Fatalf("young runners: really free 110-(1+70+1+9) = 29G is less than 36.6G, got starts %+v", p.Start)
	}

	// Memory pressure still closes the host.
	pressed := host
	pressed.PSIMem = 30
	s := snap([]Host{pressed}, []Demand{job}, rs)
	s.Now, s.Classes, s.PSIMemThreshold, s.MemOvercommit = now, []Class{diag}, 10, 1.5
	if p := Decide(s); len(p.Start) != 0 {
		t.Fatalf("memory pressure: no start expected, got %+v", p.Start)
	}

	// A desktop is never overcommitted.
	desk := host
	desk.Kind = "desktop"
	s = snap([]Host{desk}, []Demand{job}, rs)
	s.Now, s.Classes, s.PSIMemThreshold, s.MemOvercommit = now, []Class{diag}, 10, 1.5
	if p := Decide(s); len(p.Start) != 0 {
		t.Fatalf("desktop: no start expected, got %+v", p.Start)
	}
}
