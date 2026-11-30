// Package agent is the per-host side of pumasi: it starts and removes runners
// (docker containers on Linux, processes on macOS and Windows), samples what
// they use and reports host capacity over HTTP.
package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/midagedev/pumasi/internal/api"
)

type Config struct {
	Host       string
	Kind       string  // server | desktop, when the host itself says ("" = the controller knows)
	Version    string  // this build, as shown to people
	BudgetCPUs float64 // 0 = no limit from the agent side
	BudgetMem  int64
	Interval   time.Duration
	StateFile  string // runner records survive an agent restart here ("" = keep nothing)
	BootID     string // BootID(): a change means the host rebooted
}

type Agent struct {
	cfg Config
	drv Driver
	met Meter
	log *slog.Logger
	now func() time.Time

	// opMu serializes sampling with start/delete so a sample cannot resurrect a
	// runner that was just deleted. dataMu guards the fields below for readers.
	opMu   sync.Mutex
	dataMu sync.Mutex
	recs   map[string]*rec
	host   hostState

	machine, uid string // Identity(), read once

	// forgotten: the host is leaving; nothing is written any more.
	forgotten atomic.Bool

	prevHostUsec uint64
	prevAt       time.Time
	dataDir      string // the driver's data directory, asked once
	// memTotal: the machine's physical memory, from the last host sample (opMu).
	memTotal int64
	// statDisk measures the filesystem holding a path (diskStat; tests replace it).
	statDisk func(string) (diskFree, error)
}

type rec struct {
	api.Runner
	receivedAt time.Time
	pid        int
	lastUsec   uint64
	lastAt     time.Time // when lastUsec was read
	logsSince  time.Time // container output before this was already searched
	rebooted   bool      // loaded from a state file written before the last reboot
}

type hostState struct {
	cpus         float64
	memBytes     int64
	psi          map[string]float64
	nonRunnerCPU float64
	nonRunnerMem int64
	sampledAt    time.Time
	diskFree     int64
	diskTotal    int64
	diskPath     string
	closed       string
	noNative     string
	inputIdle    *time.Duration
}

func New(cfg Config, drv Driver, met Meter, log *slog.Logger) *Agent {
	if cfg.Interval == 0 {
		cfg.Interval = 5 * time.Second
	}
	a := &Agent{cfg: cfg, drv: drv, met: met, log: log, now: time.Now, recs: map[string]*rec{}, statDisk: diskStat}
	a.machine, a.uid = Identity()
	a.load()
	return a
}

// Forget ends the keeping of records: the host is leaving and its directory
// is being removed, so nothing may be written into it again.
func (a *Agent) Forget() { a.forgotten.Store(true) }

// Run samples every Interval until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	t := time.NewTicker(a.cfg.Interval)
	defer t.Stop()
	for {
		a.Sample(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sample refreshes runners, what they have used and host state.
func (a *Agent) Sample(ctx context.Context) {
	a.opMu.Lock()
	defer a.opMu.Unlock()

	cs, err := a.drv.List(ctx)
	if err != nil {
		a.log.Error("list containers", "err", err)
		return
	}
	now := a.now()
	if a.memTotal == 0 {
		// Before the first runner sample: a runner's memory is capped by it (capMem).
		hu, _ := a.met.Host()
		a.memTotal = hu.MemBytes
	}
	seen := map[string]bool{}
	var runnerUsecDelta uint64
	var runnerMem int64
	var dirs []string // where runners write outside the driver's directories
	for _, c := range cs {
		seen[c.Name] = true
		dirs = append(dirs, c.Dirs...)
		a.dataMu.Lock()
		r, ok := a.recs[c.Name]
		if !ok {
			// A container from before this agent started.
			r = &rec{Runner: api.Runner{Name: c.Name}, receivedAt: c.StartedAt}
			a.recs[c.Name] = r
		}
		a.dataMu.Unlock()

		var st *Usage
		// Once more when it has just ended: where the OS still knows the final
		// numbers (a Windows job, a scope that still holds processes), a runner
		// that came and went between two samples is measured after all.
		if c.State == "running" || (c.State == "exited" && r.State != "exited") {
			if u, err := a.met.Runner(c); err != nil {
				if c.State == "running" {
					a.log.Warn("runner usage", "runner", c.Name, "err", err)
				}
			} else {
				u.capMem(a.memTotal)
				st = &u
				runnerUsecDelta += u.CPUUsec - min(r.lastUsec, u.CPUUsec)
				if c.State == "running" {
					runnerMem += cmp.Or(u.MemWork, u.MemCurrent)
				}
			}
		}
		var ev LogEvents
		if c.State == "running" && (r.ListeningAt == nil || r.JobStartedAt == nil) {
			checked := a.now().Add(-time.Second) // overlap: docker log timestamps vs. our clock
			if ev, err = a.drv.LogEvents(ctx, c.Name, r.logsSince); err != nil {
				a.log.Warn("runner logs", "runner", c.Name, "err", err)
			} else {
				r.logsSince = checked
			}
		}

		a.dataMu.Lock()
		r.Class, r.State, r.pid = c.Class, c.State, c.Pid
		if !ok {
			r.CPUs, r.MemBytes = c.CPUs, c.MemBytes
		}
		if !c.StartedAt.IsZero() {
			r.StartedAt = ptr(c.StartedAt)
		}
		if c.State == "exited" {
			r.ExitedAt = ptr(c.FinishedAt)
			r.ExitCode = ptr(c.ExitCode)
			if c.OOMKilled && r.OOMKills == 0 {
				r.OOMKills = 1 // the cgroup is gone with the container; docker still knows
			}
			if r.rebooted && c.ExitCode != 0 {
				r.Lost = lostRebooted
			}
		}
		r.rebooted = false // either it survived (not a real reboot of its world) or it is marked now
		if st != nil {
			applyStats(r, *st, now)
		}
		if c.State == "exited" {
			r.MemCurrent, r.MemWork, r.CPUNow = 0, 0, 0
		}
		if !ev.Listening.IsZero() && r.ListeningAt == nil {
			r.ListeningAt = ptr(ev.Listening)
			if !r.receivedAt.IsZero() {
				r.ProvisionMs = ev.Listening.Sub(r.receivedAt).Milliseconds()
			}
		}
		if !ev.JobStarted.IsZero() && r.JobStartedAt == nil {
			r.JobStartedAt = ptr(ev.JobStarted)
		}
		a.dataMu.Unlock()
	}

	a.dataMu.Lock()
	for name, r := range a.recs {
		// Gone from docker without DELETE (removed by hand). Keep runners that are
		// still being started: they are not listed until `docker run` creates them.
		if seen[name] || r.State == "starting" {
			continue
		}
		if r.rebooted || r.Lost != "" {
			// The reboot took the container; keep the record until the controller collects it.
			r.rebooted, r.Lost, r.State, r.MemCurrent = false, lostRebooted, "gone", 0
			continue
		}
		delete(a.recs, name)
	}
	a.dataMu.Unlock()
	a.save()

	a.sampleHost(ctx, now, runnerUsecDelta, runnerMem, dirs)
}

// capMem holds a runner's memory to what the machine has (total; 0 = not
// known). One runner cannot hold more, so a sample above it counted something
// twice: on macOS the per-process footprints of a tree, summed, count memory
// the processes share (copy-on-write pages after fork, shared mappings, GPU
// buffers) once for each of them. Such a sample would make its job's next
// estimate larger than any host.
func (u *Usage) capMem(total int64) {
	if total <= 0 {
		return
	}
	u.MemCurrent, u.MemPeak, u.MemWork = min(u.MemCurrent, total), min(u.MemPeak, total), min(u.MemWork, total)
}

func applyStats(r *rec, u Usage, now time.Time) {
	if dt := now.Sub(r.lastAt).Seconds(); !r.lastAt.IsZero() && dt > 0.5 && u.CPUUsec >= r.lastUsec {
		r.CPUNow = float64(u.CPUUsec-r.lastUsec) / 1e6 / dt
	}
	r.lastUsec, r.lastAt = u.CPUUsec, now
	r.MemWork = cmp.Or(u.MemWork, u.MemCurrent)
	r.MemWorkPeak = max(r.MemWorkPeak, r.MemWork)
	r.CPUSec = float64(u.CPUUsec) / 1e6
	r.MemCurrent = u.MemCurrent
	r.MemPeak = max(r.MemPeak, u.MemPeak)
	r.OOMKills = max(r.OOMKills, u.OOMKills)
	// What this OS cannot measure stays empty rather than zero.
	if u.IOBytes != nil {
		r.IOBytes = u.IOBytes
	}
	if u.Pressure != nil {
		r.PressureSec = map[string]float64{}
		for k, v := range u.Pressure {
			r.PressureSec[k] = float64(v) / 1e6
		}
	}
}

// diskPaths are where runners and their files live: the driver's data
// (docker's data root, or the agent's directory), the driver's other
// directories (the native runners' root), and the work and slot directories
// of the runners there are (dirs). Each may be its own filesystem: a host is
// closed by the fullest of them, not by the one the agent happens to sit on.
func (a *Agent) diskPaths(dirs []string) []string {
	paths := []string{a.dataDir}
	if d, ok := a.drv.(interface{ DiskDirs() []string }); ok {
		paths = append(paths, d.DiskDirs()...)
	}
	return append(paths, dirs...)
}

func (a *Agent) sampleHost(ctx context.Context, now time.Time, runnerUsecDelta uint64, runnerMem int64, dirs []string) {
	h := hostState{cpus: float64(runtime.NumCPU()), sampledAt: now}
	if a.dataDir == "" {
		a.dataDir = a.drv.DataDir(ctx)
	}
	h.diskPath, h.diskFree, h.diskTotal = fullest(a.diskPaths(dirs), a.statDisk)
	hu, err := a.met.Host()
	if err != nil {
		a.log.Warn("host usage", "err", err)
	}
	h.psi, h.closed, h.inputIdle = hu.PSI, hu.Closed, hu.InputIdle
	if n, ok := a.drv.(interface{ NativeProblem() string }); ok {
		h.noNative = n.NativeProblem()
	}
	if hu.MemBytes > 0 {
		a.memTotal = hu.MemBytes
		h.memBytes = hu.MemBytes
		h.nonRunnerMem = max(0, hu.MemBytes-hu.MemAvailable-runnerMem)
	}

	a.dataMu.Lock()
	defer a.dataMu.Unlock()
	h.nonRunnerCPU = a.host.nonRunnerCPU
	if hu.CPUUsec > 0 && a.prevHostUsec > 0 && hu.CPUUsec > a.prevHostUsec {
		dt := now.Sub(a.prevAt).Seconds()
		other := float64(hu.CPUUsec-a.prevHostUsec) - float64(runnerUsecDelta)
		h.nonRunnerCPU = max(0, other/1e6/dt)
	}
	a.prevHostUsec, a.prevAt = hu.CPUUsec, now
	a.host = h
}

func ptr[T any](v T) *T { return &v }

// freeSlot is the lowest number no runner of the class holds. A runner holds
// its number for as long as the agent knows it, also after it has exited:
// until it is removed, something of it may still be in the slot's directories.
// Callers hold dataMu.
func freeSlot(recs map[string]*rec, class string) int {
	held := map[int]bool{}
	for _, r := range recs {
		if r.Class == class {
			held[r.Slot] = true
		}
	}
	for n := 1; ; n++ {
		if !held[n] {
			return n
		}
	}
}

// Snapshot returns the last sampled state.
func (a *Agent) Snapshot() api.Snapshot {
	a.dataMu.Lock()
	defer a.dataMu.Unlock()
	s := api.Snapshot{
		Host: a.cfg.Host, Kind: a.cfg.Kind, Version: a.cfg.Version, OS: hostOS(), Machine: a.machine, UID: a.uid, Closed: a.host.closed, NoNative: a.host.noNative, CPUs: a.host.cpus, MemBytes: a.host.memBytes,
		BudgetCPUs: a.cfg.BudgetCPUs, BudgetMem: a.cfg.BudgetMem,
		PSI: a.host.psi, NonRunnerCPU: a.host.nonRunnerCPU, NonRunnerMem: a.host.nonRunnerMem,
		SampledAt: a.host.sampledAt, DiskFree: a.host.diskFree, DiskTotal: a.host.diskTotal, DiskPath: a.host.diskPath, Runners: []api.Runner{},
	}
	if a.host.inputIdle != nil {
		s.InputIdleSec = ptr(int64(a.host.inputIdle.Seconds()))
	}
	for _, r := range a.recs {
		s.Runners = append(s.Runners, r.Runner)
	}
	sort.Slice(s.Runners, func(i, j int) bool { return s.Runners[i].Name < s.Runners[j].Name })
	return s
}

var errOverBudget = errors.New("over budget")

// memShare is how many times its memory budget the agent lets runners'
// estimates add up to: what the controller asks (its memOvercommit, which
// it checks against what is really free), at most 2, and never on a
// desktop, whose person was promised the budget.
func memShare(kind string, asked float64) float64 {
	if kind == "desktop" || asked <= 1 {
		return 1
	}
	return min(asked, 2)
}

const lostRebooted = api.LostRebooted

// Start launches one runner. It refuses when the agent's own budget would be
// exceeded, its runners counted as the request's Holds say the controller
// counts them now, the others as they were started.
func (a *Agent) Start(ctx context.Context, req api.StartRequest) (api.Runner, error) {
	received := a.now() // before waiting for other starts: queueing here is part of provisioning
	a.opMu.Lock()
	defer a.opMu.Unlock()

	a.dataMu.Lock()
	for _, h := range req.Holds {
		if r, ok := a.recs[h.Name]; ok && h.CPUs > 0 && h.MemBytes > 0 {
			r.CPUs, r.MemBytes = h.CPUs, h.MemBytes
		}
	}
	var cpus float64
	var mem int64
	for _, r := range a.recs {
		if r.State != "exited" && r.State != "gone" {
			cpus += r.CPUs
			mem += r.MemBytes
		}
	}
	if _, dup := a.recs[req.Name]; dup {
		a.dataMu.Unlock()
		return api.Runner{}, fmt.Errorf("runner %s exists", req.Name)
	}
	if (a.cfg.BudgetCPUs > 0 && cpus+req.CPUs > a.cfg.BudgetCPUs+1e-9) || (a.cfg.BudgetMem > 0 && float64(mem+req.MemBytes) > float64(a.cfg.BudgetMem)*memShare(a.cfg.Kind, req.MemShare)) {
		a.dataMu.Unlock()
		return api.Runner{}, fmt.Errorf("%w: in use %.1f cpus/%d bytes, budget %.1f/%d, asked %.1f/%d",
			errOverBudget, cpus, mem, a.cfg.BudgetCPUs, a.cfg.BudgetMem, req.CPUs, req.MemBytes)
	}
	r := &rec{Runner: api.Runner{Name: req.Name, Class: req.Class, CPUs: req.CPUs, MemBytes: req.MemBytes, State: "starting",
		LimitCPUs: req.LimitCPUs, LimitMem: req.LimitMem,
		Slot: freeSlot(a.recs, req.Class)}, receivedAt: received}
	a.recs[req.Name] = r
	a.dataMu.Unlock()

	err := a.drv.Start(ctx, Spec{Slot: r.Slot, LimitCPUs: req.LimitCPUs, LimitMem: req.LimitMem, Name: req.Name, Class: req.Class, CPUs: req.CPUs, MemBytes: req.MemBytes, Image: req.Image, JITConfig: req.JITConfig,
		Driver: req.Driver, Mounts: req.Mounts, WorkDir: req.WorkDir, InnerDocker: req.InnerDocker, Env: req.Env, Path: req.Path})

	a.dataMu.Lock()
	if err != nil {
		delete(a.recs, req.Name)
		a.dataMu.Unlock()
		return api.Runner{}, err
	}
	r.State = "created"
	out := r.Runner
	a.dataMu.Unlock()
	a.save()
	return out, nil
}

// Delete removes a runner and returns its last values. A running one is
// sampled once more first.
func (a *Agent) Delete(ctx context.Context, name string) (api.Runner, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()

	a.dataMu.Lock()
	r, ok := a.recs[name]
	a.dataMu.Unlock()
	if ok && r.State == "running" {
		if u, err := a.met.Runner(Container{Name: name, State: r.State, Pid: r.pid}); err == nil {
			u.capMem(a.memTotal)
			a.dataMu.Lock()
			applyStats(r, u, a.now())
			a.dataMu.Unlock()
		}
	}
	tail := a.drv.LogTail(ctx, name, 40)
	err := a.drv.Remove(ctx, name)
	var left *Leftover
	if err != nil && !errors.As(err, &left) {
		return api.Runner{}, err
	}
	a.dataMu.Lock()
	delete(a.recs, name)
	a.dataMu.Unlock()
	a.save()
	out := api.Runner{Name: name, State: "unknown"}
	if ok {
		out = r.Runner
		out.LogTail = tail
	}
	if left != nil {
		a.log.Warn("runner removed, but not all of its files", "runner", name, "left", left.Path, "err", left.Err)
		out.Leftover = left.Error()
	}
	return out, nil
}

// Handler serves the agent API.
func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		s := a.Snapshot()
		for _, p := range r.URL.Query()["path"] {
			if _, err := os.Stat(p); err == nil {
				s.Paths = append(s.Paths, p)
			}
		}
		writeJSON(w, http.StatusOK, s)
	})
	mux.HandleFunc("POST /v1/runners", func(w http.ResponseWriter, r *http.Request) {
		var req api.StartRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Name == "" || req.Image == "" || req.JITConfig == "" || req.CPUs <= 0 || req.MemBytes <= 0 {
			http.Error(w, "name, image, jitConfig, cpus and memBytes are required", http.StatusBadRequest)
			return
		}
		out, err := a.Start(r.Context(), req)
		switch {
		case errors.Is(err, errOverBudget):
			http.Error(w, err.Error(), http.StatusConflict)
		case err != nil:
			a.log.Error("start runner", "runner", req.Name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
		default:
			a.log.Info("runner started", "runner", req.Name, "class", req.Class)
			writeJSON(w, http.StatusCreated, out)
		}
	})
	mux.HandleFunc("DELETE /v1/runners/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		out, err := a.Delete(r.Context(), name)
		if err != nil {
			a.log.Error("delete runner", "runner", name, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		a.log.Info("runner deleted", "runner", name, "cpuSec", out.CPUSec, "memPeak", out.MemPeak)
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /v1/check", func(w http.ResponseWriter, r *http.Request) {
		problem := ""
		if err := a.drv.Check(r.Context(), r.URL.Query().Get("image")); err != nil {
			problem = err.Error()
		}
		writeJSON(w, http.StatusOK, map[string]string{"problem": problem})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/openmetrics-text; version=1.0.0; charset=utf-8")
		WriteMetrics(w, a.Snapshot())
	})
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// hostOS is the name classes use for this machine's OS (config: os).
// Identity names the machine this process runs on and the user it runs as, so
// that a controller can tell whether a host is its own machine and user. The
// machine's name is a digest of the boot id: the same for every process of
// one boot of one machine, and nothing else.
func Identity() (machine, uid string) {
	if b := BootID(); b != "" {
		sum := sha256.Sum256([]byte("pumasi machine " + b))
		machine = hex.EncodeToString(sum[:8])
	}
	if u, err := user.Current(); err == nil {
		uid = u.Uid
	}
	return machine, uid
}

func hostOS() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}
