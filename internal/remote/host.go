//go:build darwin || linux

package remote

import (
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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// Host keeps the checkouts and runs the commands.
//
//	<Root>/<repo>/git/           bare; refs/slots/<n> is what slot n holds
//	<Root>/<repo>/slot-<n>/      a checkout and whatever builds left in it
//	<Root>/<repo>/slot-<n>.lock  locked by the shell of the run in it
//	<Root>/<repo>/slot-<n>.json  slotState
//	<Root>/runs/<id>/            run.json, out, err, exit
//
// A run is not tied to this process: its shell holds the slot's lock and
// leaves the exit code in a file.
type Host struct {
	Root  string
	Slots int // checkouts of one repository at once
	Log   *slog.Logger

	mu    sync.Mutex // choosing a slot, and what writes to a bare repository's refs and worktrees
	packs sync.Mutex // one repository is made at a time
}

type slotState struct {
	Worktree string    `json:"worktree"`
	Commit   string    `json:"commit"`
	UsedAt   time.Time `json:"usedAt"`
}

type runState struct {
	Pid  int      `json:"pid"`
	Argv []string `json:"argv"`
	Lock string   `json:"lock"`
}

var (
	hexRE   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	oidRE   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	runIDRE = regexp.MustCompile(`^r-[0-9a-f]{12}$`)
)

var errBusy = errors.New("every checkout of this repository is in use")

// Handler serves /v1/run. Whoever reaches it runs commands as this user.
func (h *Host) Handler() http.Handler {
	mux := http.NewServeMux()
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
			(req.Dir != "" && !filepath.IsLocal(req.Dir)) {
			http.Error(w, "repo, worktree, commit and argv are required, dir must be inside the tree", http.StatusBadRequest)
			return
		}
		// A client that goes away must not leave a checkout half made.
		out, err := h.start(context.WithoutCancel(r.Context()), req)
		answer(w, out, err)
	})
	mux.HandleFunc("GET /v1/run/{id}/follow", h.follow)
	mux.HandleFunc("POST /v1/run/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		st, err := h.run(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		go h.end(id, st)
		answer(w, struct{}{}, nil)
	})
	return mux
}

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
	h.packs.Lock()
	_, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil {
		if err = os.MkdirAll(dir, 0o700); err == nil {
			_, err = git(ctx, dir, nil, nil, "init", "-q", "--bare", ".")
		}
		// The files must be as they were sent, and no hook or background gc of
		// this user may get between.
		for _, kv := range [][2]string{{"core.autocrlf", "false"}, {"core.hooksPath", "/dev/null"}, {"gc.auto", "0"}, {"maintenance.auto", "false"}} {
			if err == nil {
				_, err = git(ctx, dir, nil, nil, "config", kv[0], kv[1])
			}
		}
	}
	h.packs.Unlock()
	if err != nil {
		return err
	}
	if _, err := git(ctx, dir, nil, pack, "index-pack", "--stdin", "--fix-thin"); err != nil {
		return err
	}
	_, err = git(ctx, dir, nil, nil, "update-ref", "refs/sent/"+commit, commit)
	return err
}

func (h *Host) start(ctx context.Context, req StartRequest) (Started, error) {
	began := time.Now()
	n, lock, from, err := h.pick(ctx, req)
	if err != nil {
		return Started{}, err
	}
	defer lock.Close() // the run's shell has its own hold on it
	if err := h.checkout(ctx, req, n, from == "new"); err != nil {
		return Started{}, err
	}
	out := Started{ID: "r-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12], Slot: n, From: from, CheckoutMs: time.Since(began).Milliseconds()}
	return out, h.launch(out.ID, req, n, lock)
}

// pick locks the checkout to use: the one this worktree used last, else the
// free one that differs from the commit in the fewest files, else a new one. A
// worktree so inherits what another one built rather than starting from nothing.
func (h *Host) pick(ctx context.Context, req StartRequest) (int, *os.File, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	best, bestDiff := 0, 0
	var unused []int // never used, or being made right now
	var lock *os.File
	var from string
	keep := func(n int, f *os.File, why string) {
		if lock != nil {
			lock.Close()
		}
		best, lock, from = n, f, why
	}
	for n := 1; n <= h.Slots; n++ {
		st, err := readJSON[slotState](h.slot(req.Repo, n) + ".json")
		if err != nil {
			unused = append(unused, n)
			continue
		}
		f, err := tryLock(h.slot(req.Repo, n) + ".lock")
		if err != nil {
			continue
		}
		if st.Worktree == req.Worktree {
			keep(n, f, "same worktree")
			break
		}
		out, err := git(ctx, h.bare(req.Repo), nil, nil, "diff-tree", "-r", "--name-only", st.Commit, req.Commit)
		if d := strings.Count(string(out), "\n"); err == nil && (lock == nil || d < bestDiff) {
			bestDiff = d
			keep(n, f, "another worktree")
		} else {
			f.Close()
		}
	}
	for _, n := range unused {
		if lock != nil {
			break
		}
		if f, err := tryLock(h.slot(req.Repo, n) + ".lock"); err == nil {
			keep(n, f, "new")
		}
	}
	if lock == nil {
		return 0, nil, "", errBusy
	}
	return best, lock, from, nil
}

// checkout makes the slot hold exactly the snapshot, plus what .gitignore
// names: build output and installed packages of the runs before.
func (h *Host) checkout(ctx context.Context, req StartRequest, n int, fresh bool) error {
	dir := h.slot(req.Repo, n)
	if fresh {
		h.mu.Lock()
		// Left by a first checkout that failed; nothing was ever built in it.
		err := os.RemoveAll(dir)
		if err == nil {
			_, err = git(ctx, h.bare(req.Repo), nil, nil, "worktree", "add", "-q", "--force", "--detach", dir, req.Commit)
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
	} else {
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
	if err := writeJSON(dir+".json", slotState{Worktree: req.Worktree, Commit: req.Commit, UsedAt: time.Now()}); err != nil {
		return err
	}
	_, err := git(ctx, h.bare(req.Repo), nil, strings.NewReader(fmt.Sprintf("update refs/slots/%d %s\ndelete refs/sent/%s\n", n, req.Commit, req.Commit)), "update-ref", "--stdin")
	if err != nil {
		// Already gone when the same tree is run twice at once.
		_, err = git(ctx, h.bare(req.Repo), nil, nil, "update-ref", fmt.Sprintf("refs/slots/%d", n), req.Commit)
	}
	return err
}

// runScript: $1 = the run's directory, $2 = where to run, then the command.
// The shell alone holds the slot's lock (fd 3), so something the command left
// behind does not keep the slot. It outlives a SIGTERM to write the exit code.
const runScript = `trap : TERM INT HUP
r=$1 d=$2; shift 2
if cd "$d"; then "$@" 3>&- </dev/null; c=$?; else c=125; fi
echo $c > "$r/exit.tmp" && mv "$r/exit.tmp" "$r/exit"`

func (h *Host) launch(id string, req StartRequest, slot int, lock *os.File) error {
	dir := filepath.Join(h.Root, "runs", id)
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
	at := filepath.Join(h.slot(req.Repo, slot), filepath.FromSlash(req.Dir))
	cmd := exec.Command("/bin/sh", append([]string{"-c", runScript, "sh", dir, at}, req.Argv...)...)
	cmd.Env = hostEnv(os.Environ(), req.Env)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.ExtraFiles = []*os.File{lock} // fd 3
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait() // reap it; the exit code is in the file
		// What the command left running would write into the next run's tree.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}()
	h.Log.Info("run", "id", id, "slot", slot, "argv", req.Argv)
	return writeJSON(filepath.Join(dir, "run.json"), runState{Pid: cmd.Process.Pid, Argv: req.Argv, Lock: h.slot(req.Repo, slot) + ".lock"})
}

// hostEnv is the few variables a toolchain of this user needs. The rest of the
// host process's environment, credentials among it, stays with it.
func hostEnv(env []string, add map[string]string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "HOME", k == "PATH", k == "USER", k == "LOGNAME", k == "SHELL", k == "TMPDIR", k == "LANG", strings.HasPrefix(k, "LC_"):
			out = append(out, kv)
		}
	}
	for k, v := range add {
		out = append(out, k+"="+v)
	}
	return out
}

func (h *Host) run(id string) (runState, error) {
	if !runIDRE.MatchString(id) {
		return runState{}, errors.New("no such run")
	}
	st, err := readJSON[runState](filepath.Join(h.Root, "runs", id, "run.json"))
	if err != nil {
		return st, errors.New("no such run")
	}
	return st, nil
}

// alive: the run's shell still holds its slot. A pid alone could by now be
// another process's. (A later run in the same slot is only started once this
// one's shell is gone, and then the pid's process group is another one.)
func (h *Host) alive(id string, st runState) bool {
	if _, err := os.Stat(filepath.Join(h.Root, "runs", id, "exit")); err == nil {
		return false
	}
	f, err := tryLock(st.Lock)
	if err == nil {
		f.Close()
		return false
	}
	return syscall.Kill(-st.Pid, 0) == nil
}

func (h *Host) end(id string, st runState) {
	for i := 0; i < 50 && h.alive(id, st); i++ {
		if i == 0 {
			_ = syscall.Kill(-st.Pid, syscall.SIGTERM)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if h.alive(id, st) {
		_ = syscall.Kill(-st.Pid, syscall.SIGKILL)
	}
}

func (h *Host) follow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, err := h.run(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	dir := filepath.Join(h.Root, "runs", id)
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
		running := h.alive(id, st)
		if !copyNew() {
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
	for i := 0; i < 200 && syscall.Kill(st.Pid, 0) == nil; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	kind, msg := byte(frameExit), ""
	if b, err := os.ReadFile(filepath.Join(dir, "exit")); err == nil {
		msg = strings.TrimSpace(string(b))
	} else {
		kind, msg = frameLost, "its shell was killed"
	}
	_, _ = w.Write(append(frameHead(kind, len(msg)), msg...))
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

func readJSON[T any](path string) (T, error) {
	var v T
	b, err := os.ReadFile(path)
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(b, &v)
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
