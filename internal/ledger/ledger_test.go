package ledger

import (
	"fmt"
	"github.com/midagedev/pumasi/internal/size"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	j := Job{ID: "job-1", Class: "linux-s", Repo: "o/r", RunID: 7, Name: "burn"}

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// GitHub cancels an assignment nobody took after 5 minutes and assigns the job
	// again under a new id, three times; one open demand remains, as old as the first.
	for i := range 3 {
		at := t0.Add(time.Duration(i) * 5 * time.Minute)
		if i > 0 {
			must(l.CloseDemand(j.ID, "unassigned-canceled", at))
			j.ID = fmt.Sprintf("job-%d", i+1)
		}
		must(l.UpsertDemand(j, at))
	}
	must(l.UpsertDemand(j, t0.Add(11*time.Minute))) // a redelivered message changes nothing but last_seen
	ds, err := l.OpenDemand()
	must(err)
	if len(ds) != 1 || ds[0].JobID != "job-3" || !ds[0].FirstSeen.Equal(t0) || !ds[0].LastSeen.Equal(t0.Add(11*time.Minute)) {
		t.Fatalf("demand %+v", ds)
	}
	var n int
	must(l.db.QueryRow(`SELECT assigned_count FROM demand WHERE job_id='job-3'`).Scan(&n))
	if n != 3 {
		t.Fatalf("assigned_count %d", n)
	}

	must(l.InsertRunner("r1", "linux-s", "linux/docker", "h1", t0.Add(11*time.Minute), size.Estimate{}))
	must(l.SetRegistration("r1", 42, t0.Add(11*time.Minute+time.Second)))
	must(l.MarkListening("r1", t0.Add(11*time.Minute+9*time.Second), 9000))
	r, err := l.Runner("r1")
	must(err)
	if r.State != "idle" || r.RunnerID != 42 {
		t.Fatalf("runner %+v", r)
	}

	ours, err := l.JobStarted("r1", j, t0.Add(12*time.Minute))
	must(err)
	if !ours {
		t.Fatal("r1 should be ours")
	}
	if ds, _ := l.OpenDemand(); len(ds) != 0 {
		t.Fatalf("demand still open %+v", ds)
	}
	code := 0
	must(l.SetUsage("r1", Usage{CPUSec: 10, MemPeak: 100, ExitCode: &code}))
	must(l.SetUsage("r1", Usage{CPUSec: 4, MemPeak: 50})) // a later, smaller sample never lowers the record
	must(l.JobCompleted("r1", j, "succeeded", t0.Add(14*time.Minute)))
	live, err := l.LiveRunners()
	must(err)
	if len(live) != 1 || live[0].State != "done" {
		t.Fatalf("live %+v", live)
	}
	must(l.MarkRemoved("r1", t0.Add(14*time.Minute)))
	if live, _ := l.LiveRunners(); len(live) != 0 {
		t.Fatalf("live after remove %+v", live)
	}
	pend, err := l.PendingUnregister()
	must(err)
	if len(pend) != 1 {
		t.Fatalf("pending %+v", pend)
	}
	must(l.MarkUnregistered("r1"))
	if pend, _ := l.PendingUnregister(); len(pend) != 0 {
		t.Fatalf("pending after unregister %+v", pend)
	}
	var cpu float64
	var peak int64
	must(l.db.QueryRow(`SELECT cpu_sec, mem_peak FROM runners WHERE name='r1'`).Scan(&cpu, &peak))
	if cpu != 10 || peak != 100 {
		t.Fatalf("usage %v %v", cpu, peak)
	}
}

// A controller that was away misses JobCompleted: the exit code closes the row,
// and a late message still wins. A written-off runner found working comes back.
func TestCloseFromExitAndRevive(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	result := func(name string) (state, res string) {
		l.db.QueryRow(`SELECT state, COALESCE(result,'') FROM runners WHERE name=?`, name).Scan(&state, &res)
		return
	}
	for _, n := range []string{"a", "b"} {
		if err := l.InsertRunner(n, "linux-s", "linux/docker", "server1", t0, size.Estimate{}); err != nil {
			t.Fatal(err)
		}
	}
	l.MarkBusy("a", t0)
	l.CloseFromExit("a", 0, t0.Add(time.Hour))
	if s, r := result("a"); s != "done" || r != "exit-0" {
		t.Fatalf("closed from exit: %s %s", s, r)
	}
	l.JobCompleted("a", Job{ID: "j"}, "succeeded", t0.Add(time.Hour))
	if _, r := result("a"); r != "succeeded" {
		t.Fatalf("late message should win: %s", r)
	}

	l.SetState("b", "lost", "host unreachable")
	if ok, _ := l.Revive("b"); !ok {
		t.Fatal("not revived")
	}
	live, _ := l.LiveRunners()
	if s, _ := result("b"); s != "busy" || len(live) != 2 {
		t.Fatalf("revived: %s live %+v", s, live)
	}
	if ok, _ := l.Revive("a"); ok {
		t.Fatal("a finished runner must not be revived")
	}
}

func TestOpenOrRebuildMovesDamagedFileAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.db")
	l, moved, err := OpenOrRebuild(path, time.Now())
	if err != nil || moved != "" {
		t.Fatalf("fresh ledger: moved %q err %v", moved, err)
	}
	_ = l.InsertRunner("r1", "linux-s", "linux/docker", "h", time.Now(), size.Estimate{})
	l.Close()
	if err := os.WriteFile(path, []byte("this is not a database, not even close"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, moved, err = OpenOrRebuild(path, time.Now())
	if err != nil || moved == "" {
		t.Fatalf("damaged ledger: moved %q err %v", moved, err)
	}
	defer l.Close()
	if _, err := os.Stat(moved); err != nil {
		t.Fatalf("damaged copy not kept: %v", err)
	}
	if rs, _ := l.LiveRunners(); len(rs) != 0 {
		t.Fatalf("rebuilt ledger not empty: %+v", rs)
	}
	now := time.Now()
	if err := l.InsertAdopted("linux-l-h-1", "linux-l", "h", 7, now, now, now); err != nil {
		t.Fatal(err)
	}
	if r, _ := l.Runner("linux-l-h-1"); r.State != "busy" || r.RunnerID != 7 {
		t.Fatalf("adopted runner %+v", r)
	}
}

func TestRerunQueueHonoursTheLimit(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	now := time.Now()
	if ok, _ := l.RequestRerun("o/r", 1, "runner died", now, 1); !ok {
		t.Fatal("first request not queued")
	}
	if rs, _ := l.PendingReruns(); len(rs) != 1 || rs[0].RunID != 1 || rs[0].Repo != "o/r" {
		t.Fatalf("pending %+v", rs)
	}
	_ = l.RerunSettled(1, true)
	if ok, _ := l.RequestRerun("o/r", 1, "runner died again", now, 1); ok {
		t.Fatal("second rerun queued although the limit is 1")
	}
	if ok, _ := l.RequestRerun("o/r", 1, "runner died again", now, 2); !ok {
		t.Fatal("second rerun refused although the limit is 2")
	}
}

// A job is the same job on every branch; its measured runs come back newest
// first, and runs from before working memory was measured do not count.
func TestJobRuns(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 26, 1, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(i int, job, ref string, work int64, oom int, removed bool) {
		name := fmt.Sprintf("r%d", i)
		at := t0.Add(time.Duration(i) * time.Hour)
		must(l.InsertRunner(name, "linux-s", "linux/docker", "h1", at, size.Estimate{CPUs: 2, MemBytes: 4 << 30}))
		_, err := l.JobStarted(name, Job{ID: name, Class: "linux-s", Repo: "o/r", Workflow: "o/r/.github/workflows/ci.yml@" + ref, Name: job}, at)
		must(err)
		must(l.SetUsage(name, Usage{CPUSec: 300, MemPeak: 15 << 30, MemWorkPeak: work, OOMKills: oom, LimitMem: 6 << 30}))
		must(l.JobCompleted(name, Job{ID: name}, "succeeded", at.Add(100*time.Second)))
		if removed {
			must(l.MarkRemoved(name, at.Add(101*time.Second)))
		}
	}
	run(1, "build", "refs/heads/main", 1<<30, 0, true)
	run(2, "build", "refs/pull/7/merge", 2<<30, 0, true)
	run(3, "build", "refs/heads/main", 0, 0, true)      // from before working memory was measured
	run(4, "test", "refs/heads/main", 9<<30, 0, true)   // another job
	run(5, "build", "refs/heads/main", 3<<30, 1, true)  // cut short at its 6G limit before a sample saw more than 3G
	run(6, "build", "refs/heads/main", 8<<30, 0, false) // still on its host: its last sample is not in yet

	k := KeyOf("o/r", "o/r/.github/workflows/ci.yml@refs/heads/other", "build")
	k.Platform = "linux/docker"
	runs, err := l.JobRuns(k, 10)
	must(err)
	want := []size.Sample{{CPUs: 3, MemBytes: 6 << 30, OOM: true, Host: "h1", Secs: 100}, {CPUs: 3, MemBytes: 2 << 30, Host: "h1", Secs: 100}, {CPUs: 3, MemBytes: 1 << 30, Host: "h1", Secs: 100}}
	for i := range runs {
		runs[i].CPUs = math.Round(runs[i].CPUs*1000) / 1000 // julianday is a float of days
		runs[i].Secs = math.Round(runs[i].Secs*1000) / 1000
	}
	if fmt.Sprint(runs) != fmt.Sprint(want) {
		t.Fatalf("runs %+v, want %+v", runs, want)
	}
	if runs, _ := l.JobRuns(k, 2); len(runs) != 2 || runs[0].MemBytes != 6<<30 {
		t.Errorf("the newest two: %+v", runs)
	}
	keys, err := l.MeasuredJobs(10)
	must(err)
	if len(keys) != 2 || keys[0] != k || keys[1].Job != "test" {
		t.Errorf("measured jobs %+v", keys)
	}
	if c, err := l.JobClass(k); err != nil || c != "linux-s" {
		t.Errorf("class %q %v", c, err)
	}
	if c, err := l.JobClass(JobKey{Repo: "o/r", Workflow: "o/r/.github/workflows/ci.yml", Job: "none", Platform: "linux/docker"}); err != nil || c != "" {
		t.Errorf("no such job: class %q %v", c, err)
	}
	r, err := l.Runner("r1")
	must(err)
	if r.EstCPUs != 2 || r.EstMem != 4<<30 || r.MemWorkPeak != 1<<30 || r.MemPeak != 15<<30 {
		t.Errorf("runner %+v", r)
	}
}

// A job somebody runs again hours later has the run id and name of the one
// GitHub once took back; it has not waited since then.
func TestJobRunAgainLaterStartsItsWaitAnew(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	j := Job{ID: "a", Class: "c", Repo: "o/r", RunID: 7, Name: "scope"}
	for _, err := range []error{
		l.UpsertDemand(j, t0),
		l.CloseDemand("a", "unassigned-canceled", t0.Add(5*time.Minute)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	j.ID = "b"
	again := t0.Add(4 * time.Hour)
	if err := l.UpsertDemand(j, again); err != nil {
		t.Fatal(err)
	}
	ds, err := l.OpenDemand()
	if err != nil || len(ds) != 1 || !ds[0].FirstSeen.Equal(again) {
		t.Fatalf("demand %+v (%v), want one first seen at %v", ds, err, again)
	}
}

// Arrivals: when each class's jobs came, a job given back and offered
// again once, and nothing from before the moment asked.
func TestArrivals(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	for _, err := range []error{
		l.UpsertDemand(Job{ID: "old", Class: "c", RunID: 1, Name: "lint"}, t0.Add(-time.Hour)),
		l.UpsertDemand(Job{ID: "a", Class: "c", RunID: 2, Name: "lint"}, t0),
		l.UpsertDemand(Job{ID: "b", Class: "c", RunID: 2, Name: "test"}, t0.Add(time.Second)),
		l.UpsertDemand(Job{ID: "x", Class: "big", RunID: 2, Name: "build"}, t0.Add(2*time.Second)),
		l.CloseDemand("x", "unassigned-room", t0.Add(time.Minute)),
		l.UpsertDemand(Job{ID: "y", Class: "big", RunID: 2, Name: "build"}, t0.Add(2*time.Minute)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := l.Arrivals(t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got["c"]) != 2 || len(got["big"]) != 1 || !got["big"][0].Equal(t0.Add(2*time.Second)) {
		t.Fatalf("arrivals %v", got)
	}
}

func TestRunJobs(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	wf := "o/r/.github/workflows/ci.yml@refs/pull/7/merge"
	unit := Job{ID: "u", Class: "c", Repo: "o/r", Workflow: wf, RunID: 9, Name: "unit"}
	e2e := Job{ID: "e", Class: "big", Repo: "o/r", Workflow: wf, RunID: 9, Name: "e2e"}
	for _, err := range []error{
		l.UpsertDemand(Job{ID: "old", Class: "c", RunID: 1, Name: "lint"}, t0.Add(-time.Hour)),
		l.UpsertDemand(unit, t0),
		l.InsertRunner("r1", "c", "", "h", t0, size.Estimate{}),
		l.UpsertDemand(Job{ID: "nope", Class: "c", Name: "no run"}, t0),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.JobStarted("r1", unit, t0.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := l.RunJobs(t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Workflow != "o/r/.github/workflows/ci.yml" || got[0].Job != "unit" || !got[0].Started.Equal(t0.Add(5*time.Second)) || !got[0].Ended.IsZero() {
		t.Fatalf("running: %+v", got)
	}
	for _, err := range []error{
		l.JobCompleted("r1", unit, "succeeded", t0.Add(100*time.Second)),
		l.UpsertDemand(e2e, t0.Add(103*time.Second)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, _ = l.RunJobs(t0.Add(-time.Minute))
	if len(got) != 2 || got[1].Job != "e2e" || !got[1].Came.Equal(t0.Add(103*time.Second)) || !got[1].Started.IsZero() ||
		got[0].Job != "unit" || !got[0].Ended.Equal(t0.Add(100*time.Second)) {
		t.Fatalf("after: %+v", got)
	}
}

// Two runners started ahead for package (arm64) and package (amd64): GitHub
// hands the first to listen the amd64 job. Its wait is that job's, counted
// from when that job was first seen, and the arm64 job still waits.
func TestWaitIsTheJobTheRunnerGot(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t0 := time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	arm := Job{ID: "arm", Class: "release", Repo: "o/r", RunID: 9, Name: "package (arm64)"}
	amd := Job{ID: "amd", Class: "release", Repo: "o/r", RunID: 9, Name: "package (amd64)"}
	must(l.InsertRunner("r-arm", "release", "linux/docker", "h1", t0, size.Estimate{}))
	must(l.AddDecision(t0, "release", "h1", "start", "r-arm", "ahead: package (arm64) expected in ~5s, when release-check ends (1 of 1 expected)"))
	must(l.MarkListening("r-arm", t0.Add(4*time.Second), 4000))
	must(l.UpsertDemand(amd, t0.Add(5*time.Second)))
	must(l.UpsertDemand(arm, t0.Add(7*time.Second)))
	_, err = l.JobStarted("r-arm", amd, t0.Add(8*time.Second))
	must(err)
	must(l.JobCompleted("r-arm", amd, "succeeded", t0.Add(time.Minute)))
	must(l.MarkRemoved("r-arm", t0.Add(time.Minute)))
	js, err := l.RecentJobs(5)
	must(err)
	if len(js) != 1 || js[0].Job != "package (amd64)" || js[0].WaitSec < 2.9 || js[0].WaitSec > 3.1 {
		t.Fatalf("recent jobs %+v, want package (amd64) that waited 3s", js)
	}
	open, err := l.OpenDemand()
	must(err)
	if len(open) != 1 || open[0].JobID != "arm" {
		t.Fatalf("open demand %+v, want the arm64 job still waiting", open)
	}
}
