//go:build darwin || linux

package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/midagedev/pumasi/internal/meter"
)

// Host keeps the checkouts and runs the commands.
//
//	<Root>/<repo>/git/           bare; refs/slots/<n> is what slot n holds
//	<Root>/<repo>/slot-<n>/      a checkout and whatever builds left in it
//	<Root>/<repo>/slot-<n>.lock  locked by the supervisor of the run in it
//	<Root>/<repo>/slot-<n>.json  slotState
//	<Root>/runs/<id>/            run.json, spec.json, phase.json, out, err, done.json, exit, files.tar
//	<Root>/locks/, queue/        what runs hold and wait for (supervise.go)
//
// A run is not tied to this process: its supervisor, a process of its own,
// holds the slot's lock and leaves the exit code in a file.
type Host struct {
	Root    string
	Slots   int               // checkouts of one repository at once
	DiskCap int64             // the most the checkouts may take (0 = only the disk's own limit)
	Path    string            // PATH for commands ("" = this process's)
	Env     map[string]string // more variables for commands (ToolVars of the shell it was joined in)
	Nice    bool              // commands run behind everything else on the machine
	Private string            // no command writes here, whatever else it may ("" = Root)
	// OpenHome lets commands write anywhere in the user's home.
	OpenHome bool
	// Conf is host.yaml (Rules; "" or missing = none).
	Conf string
	Log  *slog.Logger

	// Settle: a worktree keeps its checkout this long after a run began there,
	// unless there is no other. What it built is still there for its next command.
	Settle time.Duration

	mu     sync.Mutex       // choosing a slot, and what writes a bare repository's refs and worktrees
	claims map[string]claim // by slot, while it is checked out
	packs  sync.RWMutex     // held for writing while a repository is made or its unused objects are dropped

	packsMax int // maxPacks, but in tests

	once    sync.Once
	confine confiner

	live sync.Mutex // the fields below
	runs map[string]*tracked
	host State // the machine part
	prev struct {
		at   time.Time
		usec uint64
	}
	conf struct {
		Rules
		err  error
		mod  time.Time
		size int64
	}
	seen    watch
	usecs   map[string]uint64 // cpu time of running runs at prev.at
	measure chan string       // slots whose size may have changed
}

// tracked is a run and how to find its processes. It is run.json.
type tracked struct {
	Run
	Pid  int    `json:"pid"`
	Lock string `json:"lock"`
	// ours: this process started it, and will see how it ended.
	ours bool
}

type slotState struct {
	Worktrees []string  `json:"worktrees"` // the last one first
	Commit    string    `json:"commit"`
	UsedAt    time.Time `json:"usedAt"`
	Bytes     int64     `json:"bytes,omitempty"`
}

var (
	nameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	hexRE   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	oidRE   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	runIDRE = regexp.MustCompile(`^r-[0-9a-f]{12}$`)
)

var errBusy = errors.New("every checkout of this repository is in use")

func (h *Host) init() {
	h.once.Do(func() {
		h.runs, h.usecs, h.measure = map[string]*tracked{}, map[string]uint64{}, make(chan string, 64)
		h.seen = watch{}
		for _, d := range []string{"locks", "queue", "runs"} {
			_ = os.MkdirAll(filepath.Join(h.Root, d), 0o700)
		}
		if h.Path == "" {
			h.Path = os.Getenv("PATH")
		}
		h.packsMax = cmp.Or(h.packsMax, maxPacks)
		h.confine = newConfiner(h)
		dirs, _ := filepath.Glob(filepath.Join(h.Root, "runs", "r-*", "run.json"))
		for _, p := range dirs {
			if t, err := readJSON[tracked](p); err == nil {
				h.runs[t.ID] = &t
			}
		}
	})
}

// Unconfined says why commands may write anywhere in the user's home ("" = they may not).
func (h *Host) Unconfined() string {
	h.init()
	return h.confine.why
}

// Handler serves /v1. Whoever reaches it runs commands as this user.
func (h *Host) Handler() http.Handler {
	h.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/state", func(w http.ResponseWriter, r *http.Request) {
		h.open()
		answer(w, h.State(), nil)
	})
	mux.HandleFunc("GET /v1/has", func(w http.ResponseWriter, r *http.Request) {
		lacks, err := h.lacks(r.URL.Query()["name"])
		answer(w, Has{Lacks: lacks}, err)
	})
	mux.HandleFunc("GET /v1/run/tips", func(w http.ResponseWriter, r *http.Request) {
		repo := r.URL.Query().Get("repo")
		if !hexRE.MatchString(repo) {
			http.Error(w, "bad repo", http.StatusBadRequest)
			return
		}
		answer(w, Tips{Commits: h.tips(r.Context(), repo)}, nil)
	})
	mux.HandleFunc("PUT /v1/run/pack", func(w http.ResponseWriter, r *http.Request) {
		repo, commit := r.URL.Query().Get("repo"), r.URL.Query().Get("commit")
		if !hexRE.MatchString(repo) || !oidRE.MatchString(commit) {
			http.Error(w, "bad repo or commit", http.StatusBadRequest)
			return
		}
		answer(w, struct{}{}, h.take(r.Context(), repo, commit, r.Body))
	})
	mux.HandleFunc("POST /v1/run/start", func(w http.ResponseWriter, r *http.Request) {
		var req StartRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !hexRE.MatchString(req.Repo) || !hexRE.MatchString(req.Worktree) || !oidRE.MatchString(req.Commit) || len(req.Argv) == 0 ||
			(req.Dir != "" && !filepath.IsLocal(req.Dir)) || slices.ContainsFunc(req.Get, badGet) {
			http.Error(w, "repo, worktree, commit and argv are required; dir and get must be inside the tree", http.StatusBadRequest)
			return
		}
		// A client that goes away must not leave a checkout half made.
		out, err := h.start(context.WithoutCancel(r.Context()), req)
		answer(w, out, err)
	})
	mux.HandleFunc("GET /v1/run/{id}/follow", h.follow)
	mux.HandleFunc("GET /v1/run/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.run(r.PathValue("id"))
		switch {
		case !ok:
			http.Error(w, "no such run", http.StatusNotFound)
		case len(t.Get) == 0:
			http.Error(w, "the run was not told to keep any files (pumasi run --get)", http.StatusNotFound)
		case h.alive(t):
			http.Error(w, "the run has not ended", http.StatusConflict)
		default:
			http.ServeFile(w, r, filepath.Join(h.dir(t.ID), "files.tar"))
		}
	})
	mux.HandleFunc("GET /v1/run/{id}/port/{n}", h.port)
	mux.HandleFunc("POST /v1/run/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.run(r.PathValue("id"))
		if !ok {
			http.Error(w, "no such run", http.StatusNotFound)
			return
		}
		go h.end(t)
		answer(w, struct{}{}, nil)
	})
	return mux
}

func badGet(p string) bool { return !filepath.IsLocal(p) || strings.ContainsAny(p, "\n\x00") }

func answer(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, errBusy):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (h *Host) dir(id string) string    { return filepath.Join(h.Root, "runs", id) }
func (h *Host) bare(repo string) string { return filepath.Join(h.Root, repo, "git") }
func (h *Host) slot(repo string, n int) string {
	return filepath.Join(h.Root, repo, "slot-"+strconv.Itoa(n))
}

func (h *Host) tips(ctx context.Context, repo string) []string {
	out, err := git(ctx, h.bare(repo), nil, nil, "for-each-ref", "--format=%(objectname)")
	if err != nil {
		return nil // no such repository yet
	}
	return strings.Fields(string(out))
}

// take stores a pack. The ref keeps its objects until a slot has the commit.
func (h *Host) take(ctx context.Context, repo, commit string, pack io.Reader) error {
	dir := h.bare(repo)
	if err := h.makeBare(ctx, dir); err != nil {
		return err
	}
	h.packs.RLock()
	defer h.packs.RUnlock()
	if _, err := git(ctx, dir, nil, pack, "index-pack", "--stdin", "--fix-thin"); err != nil {
		return err
	}
	_, err := git(ctx, dir, nil, nil, "update-ref", "refs/sent/"+commit, commit)
	return err
}

func (h *Host) makeBare(ctx context.Context, dir string) error {
	h.packs.Lock()
	defer h.packs.Unlock()
	// Written last: a repository without it was not finished.
	done := filepath.Join(dir, "pumasi")
	if _, err := os.Stat(done); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The files must be as they were sent, and no hook or background gc of
	// this user may get between.
	for _, args := range [][]string{{"init", "-q", "--bare", "."}, {"config", "core.autocrlf", "false"},
		{"config", "core.hooksPath", "/dev/null"}, {"config", "gc.auto", "0"}, {"config", "gc.packRefs", "false"},
		// A log of what the checkouts held would keep every snapshot for ever.
		{"config", "core.logAllRefUpdates", "false"}, {"config", "maintenance.auto", "false"}} {
		if _, err := git(ctx, dir, nil, nil, args...); err != nil {
			return err
		}
	}
	return os.WriteFile(done, nil, 0o600)
}

func (h *Host) start(ctx context.Context, req StartRequest) (Started, error) {
	began := time.Now()
	n, lock, st, from, err := h.pick(ctx, req)
	for errors.Is(err, errSettling) { // another run of the same tree is about to start in it
		select {
		case <-ctx.Done():
			return Started{}, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		n, lock, st, from, err = h.pick(ctx, req)
	}
	if err != nil {
		return Started{}, err
	}
	defer lock.Close() // the run's supervisor has its own hold on it
	if from != fromBeside {
		err := h.checkout(ctx, req, n, st, from == fromNew)
		if err == nil {
			err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH) // others of the same tree may join
		}
		h.mu.Lock()
		delete(h.claims, h.slot(req.Repo, n))
		h.mu.Unlock()
		if err != nil {
			return Started{}, err
		}
	}
	out := Started{ID: newRunID(), Slot: n, From: from, CheckoutMs: time.Since(began).Milliseconds()}
	return out, h.launch(out.ID, req, n, lock, from)
}

// What a slot held before a run (Started.From).
const (
	fromBeside   = "beside" // other runs of the same tree are in it now
	fromTree     = "same tree"
	fromWorktree = "same worktree"
	fromOther    = "another worktree"
	fromNew      = "new"
)

// checkoutWord is $PUMASI_CHECKOUT: whether what an earlier command of this
// tree built is there (tree), or that of another state of it.
var checkoutWord = map[string]string{fromBeside: "tree", fromTree: "tree", fromWorktree: "worktree", fromOther: "other", fromNew: "new"}

// claim is what a slot is being made to hold.
type claim struct{ worktree, commit string }

// errSettling: the slot this run belongs in is being checked out.
var errSettling = errors.New("its checkout is being made")

// pick locks the checkout to use. The same tree of a worktree always comes to
// the same one, also while it is in use there: what one command built is what
// the next one finds. Otherwise it is the one this worktree used last, else
// one no other worktree used lately, the one that differs in the fewest
// files, so that it goes on from what another one built; else a new one.
func (h *Host) pick(ctx context.Context, req StartRequest) (n int, lock *os.File, state slotState, from string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	type slot struct {
		slotState
		n int
	}
	var used []slot
	var unused []int
	for m := 1; m <= h.Slots; m++ {
		p := h.slot(req.Repo, m)
		if c, ok := h.claims[p]; ok {
			if c == (claim{req.Worktree, req.Commit}) {
				return 0, nil, state, "", errSettling
			}
			continue
		}
		st, err := readJSON[slotState](p + ".json")
		if err != nil {
			unused = append(unused, m)
			continue
		}
		used = append(used, slot{st, m})
	}
	mine := func(s slot) bool { return len(s.Worktrees) > 0 && s.Worktrees[0] == req.Worktree }
	got := func(m int, f *os.File, st slotState, why string) (int, *os.File, slotState, string, error) {
		if h.claims == nil {
			h.claims = map[string]claim{}
		}
		h.claims[h.slot(req.Repo, m)] = claim{req.Worktree, req.Commit}
		return m, f, st, why, nil
	}
	slices.SortFunc(used, func(a, b slot) int { return b.UsedAt.Compare(a.UsedAt) })
	for _, s := range used {
		if mine(s) && s.Commit == req.Commit {
			p := h.slot(req.Repo, s.n)
			if f, err := tryLock(p + ".lock"); err == nil {
				return got(s.n, f, s.slotState, fromTree)
			}
			f, err := os.OpenFile(p+".lock", os.O_RDWR, 0o600)
			if err != nil {
				return 0, nil, state, "", err
			}
			if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
				s.UsedAt = time.Now()
				_ = writeJSON(p+".json", s.slotState)
				return s.n, f, s.slotState, fromBeside, nil
			}
			f.Close() // of a run started by an older build of this program
		}
	}
	for _, s := range used {
		if mine(s) {
			if f, err := tryLock(h.slot(req.Repo, s.n) + ".lock"); err == nil {
				return got(s.n, f, s.slotState, fromWorktree)
			}
		}
	}
	other := func(any bool) (best slot, lock *os.File) {
		bestDiff := 0
		for _, s := range used {
			if !any && time.Since(s.UsedAt) < h.Settle {
				continue
			}
			f, err := tryLock(h.slot(req.Repo, s.n) + ".lock")
			if err != nil {
				continue
			}
			out, err := git(ctx, h.bare(req.Repo), nil, nil, "diff-tree", "-r", "--name-only", s.Commit, req.Commit)
			if d := strings.Count(string(out), "\n"); err == nil && (lock == nil || d < bestDiff) {
				if lock != nil {
					lock.Close()
				}
				best, bestDiff, lock = s, d, f
			} else {
				f.Close()
			}
		}
		return best, lock
	}
	low := h.lowDisk()
	if s, f := other(low); f != nil {
		return got(s.n, f, s.slotState, fromOther)
	}
	for _, m := range unused {
		if low {
			break
		}
		if err := os.MkdirAll(filepath.Dir(h.slot(req.Repo, m)), 0o700); err != nil {
			return 0, nil, state, "", err
		}
		if f, err := tryLock(h.slot(req.Repo, m) + ".lock"); err == nil {
			return got(m, f, slotState{}, fromNew)
		}
	}
	if s, f := other(true); f != nil {
		return got(s.n, f, s.slotState, fromOther)
	}
	return 0, nil, state, "", errBusy
}

// lowDisk: no new checkout is made (Rules.MinFree).
func (h *Host) lowDisk() bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(h.Root, &fs) == nil && int64(fs.Bavail)*int64(fs.Bsize) < h.rules().minFree
}

// checkout makes the slot hold exactly the snapshot, plus what .gitignore
// names: build output and installed packages of the runs before.
func (h *Host) checkout(ctx context.Context, req StartRequest, n int, st slotState, fresh bool) error {
	dir := h.slot(req.Repo, n)
	if fresh {
		h.mu.Lock()
		// Left by a first checkout that failed; nothing was ever built in it.
		err := RemoveTree(dir)
		if err == nil {
			_, err = git(ctx, h.bare(req.Repo), nil, nil, "worktree", "add", "-q", "--force", "--detach", dir, req.Commit)
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
	} else {
		// Left by a git that was killed; the slot's lock says none runs now.
		_ = os.Remove(filepath.Join(h.bare(req.Repo), "worktrees", filepath.Base(dir), "index.lock"))
		args := []string{"checkout", "-q", "--force", "--detach", req.Commit}
		if _, err := git(ctx, dir, nil, nil, args...); err != nil {
			// Something untracked in the way of a file.
			if _, cerr := git(ctx, dir, nil, nil, "clean", "-ffdq"); cerr != nil {
				return errors.Join(err, cerr)
			}
			if _, err := git(ctx, dir, nil, nil, args...); err != nil {
				return err
			}
		}
		if _, err := git(ctx, dir, nil, nil, "clean", "-ffdq"); err != nil {
			return err
		}
	}
	st.Commit, st.UsedAt = req.Commit, time.Now()
	st.Worktrees = append([]string{req.Worktree}, slices.DeleteFunc(st.Worktrees, func(w string) bool { return w == req.Worktree })...)
	st.Worktrees = st.Worktrees[:min(len(st.Worktrees), 8)]
	h.mu.Lock()
	err := writeJSON(dir+".json", st)
	h.mu.Unlock()
	if err != nil {
		return err
	}
	if _, err := git(ctx, h.bare(req.Repo), nil, nil, "update-ref", fmt.Sprintf("refs/slots/%d", n), req.Commit); err != nil {
		return err
	}
	// Gone already when the same tree is run twice at once.
	_, _ = git(ctx, h.bare(req.Repo), nil, nil, "update-ref", "-d", "refs/sent/"+req.Commit)
	return nil
}

func (h *Host) launch(id string, req StartRequest, slot int, lock *os.File, from string) error {
	dir := h.dir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	stdout, err := os.OpenFile(filepath.Join(dir, "out"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "err"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer stderr.Close()
	top := h.slot(req.Repo, slot)
	rules := h.rules()
	base := hostEnv(os.Environ(), h.Path, h.Env, rules.Env)
	profile, err := rules.profileEnv(base)
	if err != nil {
		return err
	}
	sp := spec{ID: id, Root: h.Root, Top: top, At: filepath.Join(top, filepath.FromSlash(req.Dir)), First: req.First, Argv: req.Argv, Get: req.Get,
		MemLimit: cmp.Or(req.MemLimit, rules.maxMem), Class: req.Class, Always: rules.Always, Pause: rules.Pause, KnownLocks: rules.knownLocks(), Hold: rules.Hold, GiveUp: req.GiveUp, Uses: map[string]Resource{}}
	if req.Exclusive {
		sp.Exclusive = &rules.Exclusive
	}
	for _, u := range req.Use {
		r, ok := rules.Resources[u]
		if !ok {
			return fmt.Errorf("this host has no resource %q", u)
		}
		sp.Uses[u] = r
	}
	if !rules.OpenHome {
		sp.Wrap = h.confine.wrap(filepath.Join(h.Root, req.Repo), top, dir, rules.Write)
	}
	if sp.MemLimit > 0 || rules.MaxCPUs > 0 {
		sp.Cap = h.capRun(sp.MemLimit, rules.MaxCPUs)
	}
	if err := writeJSON(filepath.Join(dir, "spec.json"), sp); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	timeout, err := linkTimeout(exe, dir)
	if err != nil {
		return err
	}
	argv := []string{exe, "supervise", dir}
	if n := cmp.Or(rules.Nice, map[bool]int{true: 10}[h.Nice]); n > 0 {
		argv = append([]string{"nice", "-n", strconv.Itoa(n)}, argv...)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = hostEnv(base, h.Path, h.Env, rules.Env, profile, map[string]string{"PUMASI_RUN": id, "PUMASI_CHECKOUT": checkoutWord[from], "PUMASI_TIMEOUT": timeout}, req.Env)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.ExtraFiles = []*os.File{lock} // fd 3
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	t := &tracked{ours: true, Pid: cmd.Process.Pid, Lock: h.slot(req.Repo, slot) + ".lock", Run: Run{ID: id, Repo: req.Repo, Worktree: req.Worktree,
		Name: req.Name, Dir: req.Dir, Argv: req.Argv, As: req.As, Get: req.Get, Key: req.Key, CPUs: req.CPUs, Mem: req.Mem, Slot: slot, StartedAt: time.Now(),
		Needs: req.Needs, UsualSec: req.UsualSec, MemLimit: sp.MemLimit}}
	h.live.Lock()
	h.runs[id] = t
	err = writeJSON(filepath.Join(dir, "run.json"), t)
	h.live.Unlock()
	h.Log.Info("run", "id", id, "slot", slot, "argv", req.Argv)
	go func() {
		_ = cmd.Wait() // reap it; the exit code is in the file
		// Only there when the supervisor was killed.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		h.ended(t)
	}()
	return err
}

// ended records how a run ended, once.
func (h *Host) ended(t *tracked) {
	h.live.Lock()
	defer h.live.Unlock()
	if t.EndedAt != nil {
		return
	}
	at := time.Now()
	if fi, err := os.Stat(filepath.Join(h.dir(t.ID), "exit")); err == nil {
		at = fi.ModTime() // when it really ended, not when it was noticed
		if o, err := readJSON[outcome](filepath.Join(h.dir(t.ID), "done.json")); err == nil {
			t.Exit, t.BusySec, t.MainSec, t.Load, t.OverMem = &o.Exit, o.BusySec, o.MainSec, o.Load, o.OverMem
			// A run too short to be sampled is measured after all.
			t.CPUSec, t.MemPeak = max(t.CPUSec, o.CPUSec), max(t.MemPeak, o.Peak)
		}
	}
	t.Phase, t.Why, t.PhaseSince = "", "", time.Time{}
	t.EndedAt, t.CPUNow, t.MemNow = &at, 0, 0
	delete(h.usecs, t.ID)
	if err := writeJSON(filepath.Join(h.dir(t.ID), "run.json"), t); err != nil {
		h.Log.Warn("run record", "id", t.ID, "err", err)
	}
	select {
	case h.measure <- h.slot(t.Repo, t.Slot):
	default: // the next sweep measures it
	}
}

// lacks is which of the programs are not on the PATH commands get here.
func (h *Host) lacks(names []string) (out []string, err error) {
	rules := h.rules()
	base := hostEnv(os.Environ(), h.Path, h.Env, rules.Env)
	profile, err := rules.profileEnv(base)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, kv := range hostEnv(base, h.Path, h.Env, rules.Env, profile) {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			dirs = filepath.SplitList(p)
		}
	}
	for _, name := range names {
		if !slices.ContainsFunc(dirs, func(d string) bool {
			i, err := os.Stat(filepath.Join(d, name))
			return err == nil && i.Mode().IsRegular() && i.Mode()&0o111 != 0
		}) {
			out = append(out, name)
		}
	}
	return out, nil
}

// hostEnv is the few variables a toolchain of this user needs. The rest of the
// host process's environment, credentials among it, stays with it. So does the
// language of a Linux machine: the same tests passed on one in English and
// failed on one in Korean, and messages should read the same everywhere.
func hostEnv(env []string, path string, adds ...map[string]string) []string {
	out := []string{"PATH=" + path}
	linux := runtime.GOOS == "linux"
	if linux {
		out = append(out, "LANG=C.UTF-8")
	}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case linux && (k == "LANG" || strings.HasPrefix(k, "LC_")):
		case k == "HOME", k == "USER", k == "LOGNAME", k == "SHELL", k == "TMPDIR", k == "LANG", strings.HasPrefix(k, "LC_"):
			out = append(out, kv)
		}
	}
	for _, add := range adds { // of two values the last one counts
		for k, v := range add {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func (h *Host) run(id string) (*tracked, bool) {
	h.live.Lock()
	defer h.live.Unlock()
	t, ok := h.runs[id]
	return t, ok && runIDRE.MatchString(id)
}

// alive: the run's supervisor still holds its slot. A pid alone could by now be
// another process's. (A later run in the same slot is only started once this
// one's shell is gone, and then the pid's process group is another one.)
func (h *Host) alive(t *tracked) bool {
	if _, err := os.Stat(filepath.Join(h.dir(t.ID), "exit")); err == nil {
		return false
	}
	h.live.Lock()
	over := t.EndedAt != nil
	h.live.Unlock()
	if over || syscall.Kill(-t.Pid, 0) != nil {
		return false
	}
	f, err := tryLock(t.Lock)
	if err == nil {
		f.Close()
		return false
	}
	return true
}

func (h *Host) end(t *tracked) {
	for i := 0; i < 50 && h.alive(t); i++ {
		if i == 0 {
			_ = syscall.Kill(-t.Pid, syscall.SIGTERM)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if h.alive(t) {
		// Its supervisor goes too and cannot leave the exit code. Without one
		// this would look like a machine that went down.
		p := filepath.Join(h.dir(t.ID), "exit")
		if err := os.WriteFile(p+".killed", []byte("137\n"), 0o600); err == nil {
			_ = os.Rename(p+".killed", p)
		}
		meter.Signal(t.Pid, syscall.SIGKILL)
		_ = syscall.Kill(-t.Pid, syscall.SIGKILL)
	}
}

// StopAll ends every run and waits for it.
func (h *Host) StopAll() {
	h.init()
	var wg sync.WaitGroup
	h.live.Lock()
	for _, t := range h.runs {
		if t.EndedAt == nil {
			wg.Go(func() { h.end(t) })
		}
	}
	h.live.Unlock()
	wg.Wait()
}

func (h *Host) follow(w http.ResponseWriter, r *http.Request) {
	t, ok := h.run(r.PathValue("id"))
	if !ok {
		http.Error(w, "no such run", http.StatusNotFound)
		return
	}
	dir := h.dir(t.ID)
	type stream struct {
		kind byte
		f    *os.File
	}
	var ss []stream
	for _, s := range []struct {
		kind byte
		name string
	}{{frameOut, "out"}, {frameErr, "err"}} {
		f, err := os.Open(filepath.Join(dir, s.name))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		from, _ := strconv.ParseInt(r.URL.Query().Get(s.name), 10, 64)
		if _, err := f.Seek(max(0, from), io.SeekStart); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ss = append(ss, stream{s.kind, f})
	}
	rc := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	// copyNew sends what the files have gained; false = the client is gone.
	copyNew := func() bool {
		for _, s := range ss {
			for {
				n, err := s.f.Read(buf)
				if n > 0 {
					if _, err := w.Write(append(frameHead(s.kind, n), buf[:n]...)); err != nil {
						return false
					}
				}
				if err != nil || n == 0 {
					break
				}
			}
		}
		return rc.Flush() == nil
	}
	for {
		// Asked before the files are read: what a finished run wrote is all there.
		running := h.alive(t)
		if !copyNew() || (running && r.URL.Query().Get("now") != "") {
			return
		}
		if !running {
			break
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(30 * time.Millisecond):
		}
	}
	// The exit code is written just before the shell lets go of the slot. A
	// client told now would find it taken when it runs its next command.
	for i := 0; i < 200 && syscall.Kill(t.Pid, 0) == nil; i++ {
		h.live.Lock()
		over := t.EndedAt != nil // then the pid may be another process's
		h.live.Unlock()
		if over {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	kind, msg := byte(frameExit), ""
	if b, err := os.ReadFile(filepath.Join(dir, "exit")); err == nil {
		msg = strings.TrimSpace(string(b))
	} else {
		kind, msg = frameLost, "its supervisor was killed, or the machine went down"
	}
	_, _ = w.Write(append(frameHead(kind, len(msg)), msg...))
}

// Loop measures every other second and keeps the disk in bounds until ctx ends.
func (h *Host) Loop(ctx context.Context) {
	h.init()
	go h.sweepLoop(ctx)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		h.Sample()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// rules reads host.yaml again when it changed.
func (h *Host) rules() Rules {
	h.live.Lock()
	defer h.live.Unlock()
	c := &h.conf
	fi, err := os.Stat(h.Conf)
	switch {
	case err != nil:
		c.Rules, c.err, c.mod = Rules{}, nil, time.Time{}
	case !fi.ModTime().Equal(c.mod) || fi.Size() != c.size:
		c.mod, c.size = fi.ModTime(), fi.Size()
		if c.Rules, c.err = readRules(h.Conf); c.err != nil {
			h.Log.Warn("host.yaml", "err", c.err)
		}
	}
	return c.Rules
}

// open lists the runs that go on, and records the end of those that do not
// and that no parent of theirs will.
func (h *Host) open() (going []*tracked) {
	h.live.Lock()
	var open []*tracked
	for _, t := range h.runs {
		if t.EndedAt == nil {
			open = append(open, t)
		}
	}
	h.live.Unlock()
	for _, t := range open {
		if h.alive(t) {
			going = append(going, t)
		} else if !t.ours {
			h.ended(t)
		}
	}
	return going
}

// Sample measures the machine and the runs once.
func (h *Host) Sample() {
	h.init()
	roots := map[int]*tracked{}
	var pids []int
	for _, t := range h.open() {
		roots[t.Pid] = t
		pids = append(pids, t.Pid)
	}
	us, err := meter.Runs(pids)
	if err != nil {
		h.Log.Warn("measure runs", "err", err)
	}
	m, err := meter.ReadHost()
	if err != nil {
		h.Log.Warn("measure host", "err", err)
	}
	rules := h.rules()
	hold, res := h.seen.busy(rules.Always), map[string]ResourceState{}
	for name, r := range rules.Resources {
		// A lock a run holds shows as busy too; the hub looks at the runs first.
		w := r.Waits
		w.WaitLocks = slices.Concat(w.WaitLocks, r.Locks.Locks)
		res[name] = ResourceState{Count: r.Count, Busy: h.seen.busy(w)}
	}
	now := time.Now()
	var fs syscall.Statfs_t
	_ = syscall.Statfs(h.Root, &fs)

	h.live.Lock()
	defer h.live.Unlock()
	dt := now.Sub(h.prev.at).Seconds()
	first := h.prev.at.IsZero()
	var runsUsec, runsMem = uint64(0), int64(0)
	for pid, u := range us {
		t := roots[pid]
		if t.EndedAt != nil {
			continue
		}
		// One run cannot hold more than the machine: such a sum counted shared memory twice.
		u.Mem = min(u.Mem, m.Mem)
		t.MemNow, t.MemPeak = u.Mem, max(t.MemPeak, u.Mem)
		t.CPUSec = max(t.CPUSec, float64(u.CPUUsec)/1e6)
		if was, ok := h.usecs[t.ID]; ok && dt > 0 && u.CPUUsec >= was {
			t.CPUNow = float64(u.CPUUsec-was) / 1e6 / dt
			runsUsec += u.CPUUsec - was
		}
		h.usecs[t.ID] = u.CPUUsec
		runsMem += u.Mem
	}
	s := State{OS: OSName(runtime.GOOS), Arch: runtime.GOARCH, CPUs: float64(runtime.NumCPU()), Mem: m.Mem, At: now,
		OthersMem: max(0, m.Mem-m.MemAvail-runsMem), OthersCPU: h.host.OthersCPU, Pressure: m.Pressure, Closed: m.Closed,
		DiskFree: int64(fs.Bavail) * int64(fs.Bsize), DiskTotal: int64(fs.Blocks) * int64(fs.Bsize), DiskCap: h.DiskCap, DiskMin: rules.minFree,
		OpenHome: h.confine.why, MaxSlots: h.Slots, Hold: hold, Resources: res}
	if rules.OpenHome {
		s.OpenHome = "its host.yaml says open_home"
	}
	if h.conf.err != nil {
		s.Closed = "its host.yaml is wrong: " + h.conf.err.Error()
	}
	if m.InputIdle != nil {
		sec := int64(m.InputIdle.Seconds())
		s.IdleSec = &sec
	}
	if !first && dt > 0.2 && m.CPUUsec >= h.prev.usec {
		s.OthersCPU = max(0, float64(m.CPUUsec-h.prev.usec)-float64(runsUsec)) / 1e6 / dt
	}
	for _, t := range roots {
		if t.EndedAt == nil && t.Phase == PhaseMain && t.PhaseSince.Before(h.prev.at) {
			t.OthersMax = max(t.OthersMax, s.OthersCPU)
		}
	}
	h.prev.at, h.prev.usec, h.host = now, m.CPUUsec, s
}

// State is the last sample with the checkouts and runs as they are.
func (h *Host) State() State {
	h.live.Lock()
	s := h.host
	s.Runs = []Run{}
	for _, t := range h.runs {
		if t.EndedAt == nil {
			if p, err := readJSON[phase](filepath.Join(h.dir(t.ID), "phase.json")); err == nil {
				t.Phase, t.Why, t.PhaseSince = p.Phase, p.Why, p.Since
			}
		}
		s.Runs = append(s.Runs, t.Run)
	}
	h.live.Unlock()
	slices.SortFunc(s.Runs, func(a, b Run) int { return a.StartedAt.Compare(b.StartedAt) })
	busy := map[string]bool{}
	for _, r := range s.Runs {
		if r.EndedAt == nil {
			busy[h.slot(r.Repo, r.Slot)] = true
		}
	}
	s.Slots = map[string][]Slot{}
	for _, e := range h.slots() {
		s.Slots[e.repo] = append(s.Slots[e.repo], Slot{N: e.n, Worktrees: e.Worktrees, Commit: e.Commit, Busy: busy[e.dir], UsedAt: e.UsedAt, Bytes: e.Bytes})
	}
	return s
}

type slotEntry struct {
	slotState
	repo, dir string
	n         int
}

func (h *Host) slots() []slotEntry {
	files, _ := filepath.Glob(filepath.Join(h.Root, "*", "slot-*.json"))
	var out []slotEntry
	for _, f := range files {
		dir := strings.TrimSuffix(f, ".json")
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), "slot-"))
		if err != nil {
			continue
		}
		if st, err := readJSON[slotState](f); err == nil {
			out = append(out, slotEntry{slotState: st, repo: filepath.Base(filepath.Dir(f)), dir: dir, n: n})
		}
	}
	return out
}

func tryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
