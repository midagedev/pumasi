package decide

import (
	"strings"
	"testing"
	"time"
)

// A server over the disk pressure threshold, for how long.
func pressedServer(for_ time.Duration) Host {
	h := server()
	h.PSIIO, h.Pressed, h.PressedFor = 52, []string{"io"}, for_
	return h
}

func graceSnap(h Host, d []Demand, rs []Runner) Snapshot {
	s := snap([]Host{h}, d, rs)
	s.Classes[0].Warm = 1
	s.PSIIOThreshold, s.PressureGrace = 50, 30*time.Second
	return s
}

// A pressure spike stops new runners at once, but the warm runner already up
// stays until the pressure has lasted PressureGrace; then it leaves, saying why.
func TestPressureSpikeKeepsWarmRunners(t *testing.T) {
	r := idle("w1", "linux-s", "server1", time.Minute, 1, gb)
	p := Decide(graceSnap(pressedServer(10*time.Second), demand("linux-s", 2), []Runner{r}))
	if len(p.Stop) != 0 {
		t.Fatalf("a 10s spike stopped %+v", p.Stop)
	}
	if len(p.Start) != 0 {
		t.Fatalf("a pressed host got new runners: %v", starts(p))
	}
	p = Decide(graceSnap(pressedServer(40*time.Second), nil, []Runner{r}))
	if len(p.Stop) != 1 || !strings.Contains(p.Stop[0].Reason, "spare runner leaves: server1 disk pressure 52") {
		t.Fatalf("40s of pressure: stops %+v", p.Stop)
	}
	// Grace 0: at once, as before.
	s := graceSnap(pressedServer(10*time.Second), nil, []Runner{r})
	s.PressureGrace = 0
	if p := Decide(s); len(p.Stop) != 1 {
		t.Fatalf("no grace: stops %+v", p.Stop)
	}
}

// Closed is not pressure: the person at the desktop has its spare runners
// leave at once, grace or not.
func TestPersonAtDesktopNeedsNoGrace(t *testing.T) {
	h := desktop()
	h.Closed = "in use"
	s := graceSnap(h, nil, []Runner{idle("w1", "linux-s", "desk1", time.Minute, 1, gb)})
	if p := Decide(s); len(p.Stop) != 1 || !strings.Contains(p.Stop[0].Reason, "desk1 in use") {
		t.Fatalf("stops %+v", p.Stop)
	}
}

// A runner of a warm class on a host closed by pressure is not kept warm; it
// ends past the idle timeout, and the reason is the host, not the wait.
func TestClosedHostIsTheStopReason(t *testing.T) {
	d := demand("linux-s", 1) // GitHub holds a job for it: not spare
	r := idle("w1", "linux-s", "server1", 6*time.Minute, 1, gb)
	p := Decide(graceSnap(pressedServer(5*time.Minute), d, []Runner{r}))
	if len(p.Stop) != 1 || !strings.HasPrefix(p.Stop[0].Reason, "host closed: server1 disk pressure 52") {
		t.Fatalf("stops %+v", p.Stop)
	}
	// An open host: the plain idle timeout, as before, for a runner the warm count leaves out.
	s := graceSnap(server(), d, []Runner{r})
	s.Classes[0].Warm = 0
	if p := Decide(s); len(p.Stop) != 1 || !strings.HasPrefix(p.Stop[0].Reason, "idle timeout: no job") {
		t.Fatalf("open host: stops %+v", p.Stop)
	}
}

// warmMin runners, which never give way to other jobs, ride out a spike as
// the others do, and leave as they do once it lasts.
func TestPressureSpikeKeepsWarmMin(t *testing.T) {
	r := idle("w1", "linux-s", "server1", time.Minute, 1, gb)
	s := graceSnap(pressedServer(10*time.Second), nil, []Runner{r})
	s.Classes[0].WarmMin = 1
	if p := Decide(s); len(p.Stop) != 0 {
		t.Fatalf("a 10s spike stopped a warmMin runner: %+v", p.Stop)
	}
	s.Hosts[0].PressedFor = 40 * time.Second
	if p := Decide(s); len(p.Stop) != 1 || !strings.Contains(p.Stop[0].Reason, "disk pressure 52") {
		t.Fatalf("40s of pressure: stops %+v", p.Stop)
	}
}
