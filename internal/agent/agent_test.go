package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/api"
	"github.com/midagedev/pumasi/internal/cgroup"
)

type fakeDriver struct {
	cs        map[string]Container
	listening map[string]time.Time
	left      error // what Remove answers once the runner is gone
}

func (f *fakeDriver) Start(_ context.Context, s Spec) error {
	f.cs[s.Name] = Container{Name: s.Name, Class: s.Class, CPUs: s.CPUs, MemBytes: s.MemBytes, State: "running", Pid: 42}
	return nil
}
func (f *fakeDriver) Remove(_ context.Context, name string) error { delete(f.cs, name); return f.left }
func (f *fakeDriver) List(context.Context) ([]Container, error) {
	var out []Container
	for _, c := range f.cs {
		out = append(out, c)
	}
	return out, nil
}
func (f *fakeDriver) LogTail(context.Context, string, int) string { return "" }
func (f *fakeDriver) DataDir(context.Context) string              { return "" }
func (f *fakeDriver) Check(context.Context, string) error         { return nil }
func (f *fakeDriver) LogEvents(_ context.Context, name string, _ time.Time) (LogEvents, error) {
	return LogEvents{Listening: f.listening[name]}, nil
}

func testAgent(drv Driver) *Agent {
	cg := cgroup.Reader{
		CgroupRoot: filepath.Join("..", "cgroup", "testdata", "cg"),
		ProcRoot:   filepath.Join("..", "cgroup", "testdata", "proc"),
	}
	return New(Config{Host: "h1", BudgetCPUs: 3, BudgetMem: 4 << 30}, drv, &CgroupMeter{R: cg}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestStartSampleExitDelete(t *testing.T) {
	drv := &fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}}
	a := testAgent(drv)
	t0 := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return t0 }
	ctx := context.Background()

	if _, err := a.Start(ctx, api.StartRequest{Name: "r1", Class: "linux-l", CPUs: 2, MemBytes: 3 << 30, Image: "img", JITConfig: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(ctx, api.StartRequest{Name: "r2", Class: "linux-l", CPUs: 2, MemBytes: 1 << 30, Image: "img", JITConfig: "x"}); !errors.Is(err, errOverBudget) {
		t.Fatalf("second runner over the 3 cpu budget: err %v", err)
	}

	drv.listening["r1"] = t0.Add(8 * time.Second)
	a.Sample(ctx)
	s := a.Snapshot()
	if len(s.Runners) != 1 {
		t.Fatalf("runners %+v", s.Runners)
	}
	r := s.Runners[0]
	if r.CPUSec != 571.525387 || r.MemPeak != 95039488 || r.ProvisionMs != 8000 || r.State != "running" {
		t.Fatalf("sampled runner %+v", r)
	}
	if s.PSI["cpu"] != 15.61 || s.NonRunnerMem <= 0 {
		t.Fatalf("host %+v", s)
	}

	// The container exits: its cgroup is gone, the last values must stay.
	c := drv.cs["r1"]
	c.State, c.Pid, c.ExitCode = "exited", 0, 137
	drv.cs["r1"] = c
	a.Sample(ctx)
	r = a.Snapshot().Runners[0]
	if r.State != "exited" || r.CPUSec != 571.525387 || r.MemPeak != 95039488 || *r.ExitCode != 137 {
		t.Fatalf("after exit %+v", r)
	}

	got, err := a.Delete(ctx, "r1")
	if err != nil || got.MemPeak != 95039488 {
		t.Fatalf("delete %+v %v", got, err)
	}
	if len(a.Snapshot().Runners) != 0 {
		t.Fatal("runner still listed after delete")
	}
}

// A runner whose files the host may not all delete is still removed: the
// record goes, and the answer says what stays.
func TestDeleteTellsWhatItCouldNotRemove(t *testing.T) {
	drv := &fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}}
	a := testAgent(drv)
	ctx := context.Background()
	if _, err := a.Start(ctx, api.StartRequest{Name: "r1", Class: "c", CPUs: 1, MemBytes: 1 << 30, Image: "img", JITConfig: "x"}); err != nil {
		t.Fatal(err)
	}
	drv.left = &Leftover{Path: "/var/tmp/x/.trash/r1", Err: errors.New("permission denied")}
	got, err := a.Delete(ctx, "r1")
	if err != nil || !strings.Contains(got.Leftover, "/var/tmp/x/.trash/r1") || got.Class != "c" {
		t.Fatalf("delete %+v %v", got, err)
	}
	if len(a.Snapshot().Runners) != 0 {
		t.Fatal("runner still listed")
	}
}

func TestParseLogEvents(t *testing.T) {
	logs := "2026-11-25T01:00:01.5Z √ Connected to GitHub\n" +
		"2026-11-25T01:00:09.25Z 2026-11-25 01:00:09Z: Listening for Jobs\n" +
		"2026-11-25T01:00:09.3Z [RUNNER 2026-11-25 01:00:09Z INFO Terminal] WRITE LINE: Listening for Jobs\n" +
		"2026-11-25T01:00:12Z 2026-11-25 01:00:12Z: Running job: large (4)\n"
	ev, err := parseLogEvents(logs)
	if err != nil || !ev.Listening.Equal(time.Date(2026, 11, 25, 1, 0, 9, 250e6, time.UTC)) ||
		!ev.JobStarted.Equal(time.Date(2026, 11, 25, 1, 0, 12, 0, time.UTC)) {
		t.Fatalf("%+v %v", ev, err)
	}
	if ev, _ := parseLogEvents("2026-11-25T01:00:01Z Connected\n"); !ev.Listening.IsZero() || !ev.JobStarted.IsZero() {
		t.Fatalf("no events expected: %+v", ev)
	}
	// stdout and stderr ran into each other: the marker has no stamp of its own.
	ev, err = parseLogEvents("2026-11-25T01:00:11Z [RUNNER trace] something2026-11-25T01:00:12Z 2026-11-25 01:00:12Z: Running job: large (4)\n")
	if err != nil || !ev.JobStarted.Equal(time.Date(2026, 11, 25, 1, 0, 11, 0, time.UTC)) {
		t.Fatalf("glued line: %+v %v", ev, err)
	}
	if ev, err = parseLogEvents("garbage Running job: x\n"); err != nil || ev.JobStarted.IsZero() {
		t.Fatalf("unstamped line: %+v %v", ev, err)
	}
}

func TestParseInspect(t *testing.T) {
	js := `[{"Id":"abc","Name":"/r1","State":{"Status":"exited","Pid":0,"ExitCode":0,
	"StartedAt":"2026-11-25T01:00:00.1Z","FinishedAt":"0001-01-01T00:00:00Z"},
	"Config":{"Labels":{"pumasi":"m1","pumasi.class":"linux-s","pumasi.cpus":"1","pumasi.mem":"1073741824"}}}]`
	ins, err := parseInspect([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	c := ins[0].container()
	if c.Name != "r1" || c.Class != "linux-s" || c.CPUs != 1 || c.MemBytes != 1<<30 || c.State != "exited" || !c.FinishedAt.IsZero() {
		t.Fatalf("%+v", c)
	}
}

func TestMetrics(t *testing.T) {
	var b strings.Builder
	WriteMetrics(&b, api.Snapshot{Host: "h1", PSI: map[string]float64{"cpu": 1.5}, Runners: []api.Runner{
		{Name: "r1", Class: "linux-s", CPUSec: 2.5, MemPeak: 100, PressureSec: map[string]float64{"io": 0.25}},
	}})
	out := b.String()
	for _, want := range []string{
		`pumasi_runner_cpu_seconds_total{host="h1",class="linux-s",runner="r1"} 2.5`,
		`pumasi_runner_memory_peak_bytes{host="h1",class="linux-s",runner="r1"} 100`,
		`pumasi_runner_pressure_seconds_total{host="h1",class="linux-s",runner="r1",resource="io"} 0.25`,
		`pumasi_host_pressure_avg10{host="h1",resource="cpu"} 1.5`,
		"# EOF\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestRestartKeepsRecordsAndRebootMarksLost(t *testing.T) {
	drv := &fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}}
	state := filepath.Join(t.TempDir(), "runners.json")
	mk := func(boot string) *Agent {
		a := testAgent(drv)
		a.cfg.StateFile, a.cfg.BootID = state, boot
		a.load()
		return a
	}
	ctx := context.Background()
	a := mk("boot-1")
	for _, n := range []string{"done", "busy", "kept"} {
		if _, err := a.Start(ctx, api.StartRequest{Name: n, Class: "linux-s", CPUs: 1, MemBytes: 1 << 30, Image: "img", JITConfig: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	a.Sample(ctx)
	peak := a.Snapshot().Runners[0].MemPeak
	if peak == 0 {
		t.Fatal("no cgroup numbers sampled")
	}
	c := drv.cs["done"]
	c.State, c.Pid = "exited", 0
	drv.cs["done"] = c
	a.Sample(ctx)

	// Agent restart, same boot: the exited container keeps its final numbers.
	a = mk("boot-1")
	a.Sample(ctx)
	for _, r := range a.Snapshot().Runners {
		if r.Lost != "" {
			t.Fatalf("%s lost after a plain restart", r.Name)
		}
		if r.Name == "done" && r.MemPeak != peak {
			t.Fatalf("exited runner lost its numbers: peak %d, want %d", r.MemPeak, peak)
		}
	}

	// Reboot: one container is gone, one is still running (a false alarm for it).
	delete(drv.cs, "busy")
	a = mk("boot-2")
	a.Sample(ctx)
	got := map[string]api.Runner{}
	for _, r := range a.Snapshot().Runners {
		got[r.Name] = r
	}
	if r := got["busy"]; r.Lost != lostRebooted || r.State != "gone" {
		t.Fatalf("busy after reboot: %+v", r)
	}
	if got["kept"].Lost != "" || got["done"].Lost != "" {
		t.Fatalf("running or finished runner marked lost: %+v %+v", got["kept"], got["done"])
	}
	// The lost record stays until the controller collects it, and frees budget meanwhile.
	a.Sample(ctx)
	if _, err := a.Start(ctx, api.StartRequest{Name: "next", Class: "linux-s", CPUs: 1, MemBytes: 1 << 30, Image: "img", JITConfig: "x"}); err != nil {
		t.Fatalf("budget still held by a lost runner: %v", err)
	}
	if r, err := a.Delete(ctx, "busy"); err != nil || r.Lost != lostRebooted {
		t.Fatalf("delete lost runner: %+v %v", r, err)
	}
}

// A host that leaves removes its directory; a sample still in flight must not
// put the record file back.
func TestForgottenAgentWritesNothing(t *testing.T) {
	drv := &fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}}
	dir := filepath.Join(t.TempDir(), "pumasi")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	a := testAgent(drv)
	a.cfg.StateFile = filepath.Join(dir, "runners.json")
	ctx := context.Background()
	a.Sample(ctx)
	if _, err := os.Stat(a.cfg.StateFile); err != nil {
		t.Fatalf("a sample keeps the records: %v", err)
	}
	a.Forget()
	if err := os.Remove(a.cfg.StateFile); err != nil {
		t.Fatal(err)
	}
	a.Sample(ctx)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("written after Forget: %v", left)
	}
}

// The memory budget holds estimates to it, or to MemShare times it when the
// controller asks (at most 2, never on a desktop).
func TestStartMemShare(t *testing.T) {
	ctx := context.Background()
	start := func(a *Agent, name string, mem int64, share float64) error {
		_, err := a.Start(ctx, api.StartRequest{Name: name, Class: "c", CPUs: 0.5, MemBytes: mem, MemShare: share, Image: "img", JITConfig: "x"})
		return err
	}
	a := testAgent(&fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}})
	if err := start(a, "r1", 3<<30, 0); err != nil {
		t.Fatal(err)
	}
	if err := start(a, "r2", 2<<30, 0); !errors.Is(err, errOverBudget) {
		t.Fatalf("5G over a 4G budget without a share: err %v", err)
	}
	if err := start(a, "r2", 2<<30, 1.5); err != nil {
		t.Fatalf("5G within 1.5 times 4G: %v", err)
	}
	if err := start(a, "r3", 4<<30, 9); !errors.Is(err, errOverBudget) {
		t.Fatalf("9G is over 2 times 4G however much is asked: err %v", err)
	}
	if memShare("desktop", 1.5) != 1 || memShare("", 0) != 1 || memShare("server", 3) != 2 {
		t.Fatal("memShare: desktop 1, none 1, capped at 2")
	}
}

// A runner started for the largest job its class might get is counted, once
// it has a job, at that job's size. The agent's budget check counts it as
// the controller's start request says, not as it was started: three runners
// started at 6.6G that hold 3G jobs leave room for a fourth on 16G.
func TestStartCountsRunnersAsTheControllerDoes(t *testing.T) {
	ctx := context.Background()
	a := New(Config{Host: "h1", BudgetCPUs: 12, BudgetMem: 16 << 30}, &fakeDriver{cs: map[string]Container{}, listening: map[string]time.Time{}},
		&CgroupMeter{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const big, job = 6600 << 20, 3 << 30
	start := func(name string, holds ...api.Hold) error {
		_, err := a.Start(ctx, api.StartRequest{Name: name, Class: "e2e", CPUs: 1.1, MemBytes: big, Holds: holds, Image: "img", JITConfig: "x"})
		return err
	}
	if err := errors.Join(start("r1"), start("r2")); err != nil {
		t.Fatal(err)
	}
	if err := start("r3"); !errors.Is(err, errOverBudget) {
		t.Fatalf("a third at 6.6G over 16G, the first two counted as started: err %v", err)
	}
	now := []api.Hold{{Name: "r1", CPUs: 1.1, MemBytes: job}, {Name: "r2", CPUs: 1.1, MemBytes: job},
		{Name: "gone", CPUs: 9, MemBytes: 99 << 30}, // not a runner here: nothing to count
		{Name: "r2"}} // no size said: it keeps what it has
	if err := start("r3", now...); err != nil {
		t.Fatalf("a third at 6.6G beside two that hold 3G jobs: %v", err)
	}
	got := map[string]int64{}
	for _, r := range a.Snapshot().Runners {
		got[r.Name] = r.MemBytes
	}
	if got["r1"] != job || got["r2"] != job || got["r3"] != big {
		t.Fatalf("runners are counted at %v", got)
	}
	// A job larger than its runner was started for counts for more.
	if err := start("r4", api.Hold{Name: "r1", CPUs: 1.1, MemBytes: 8 << 30}); !errors.Is(err, errOverBudget) {
		t.Fatalf("8G + 3G + 6.6G + 6.6G over 16G: err %v", err)
	}
}
