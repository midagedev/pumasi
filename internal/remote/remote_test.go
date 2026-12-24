//go:build darwin || linux

package remote

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type rig struct {
	t     *testing.T
	state string
	host  *Host
	c     *Client
}

func newRig(t *testing.T) *rig {
	t.Parallel()
	return rigFor(t, &Host{Root: t.TempDir(), Slots: 2, OpenHome: true})
}

func rigFor(t *testing.T, h *Host) *rig {
	h.Log = slog.New(slog.DiscardHandler)
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	return &rig{t: t, state: t.TempDir(), host: h, c: &Client{HTTP: srv.Client(), Base: srv.URL}}
}

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-ec", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

func repo(t *testing.T) string {
	dir := t.TempDir()
	sh(t, dir, `git init -q .; echo one >a; echo gone >b; mkdir sub; echo s >sub/s; echo out/ >.gitignore; git add -A; git commit -qm x`)
	return dir
}

func (r *rig) start(dir string, argv ...string) Started {
	r.t.Helper()
	s, err := Take(context.Background(), dir, r.state, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.c.Send(context.Background(), s); err != nil {
		r.t.Fatal(err)
	}
	st, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Dir: s.Dir, Argv: argv})
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

func (r *rig) follow(id string) (int, string, string) {
	r.t.Helper()
	var out, errs bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code, err := r.c.Follow(ctx, id, &out, &errs, func(error) {})
	if err != nil {
		r.t.Fatalf("follow: %v (stderr %q)", err, errs.String())
	}
	return code, out.String(), errs.String()
}

func (r *rig) run(dir, script string) (Started, int, string) {
	r.t.Helper()
	st := r.start(dir, "/bin/sh", "-c", script)
	code, out, errs := r.follow(st.ID)
	return st, code, out + errs
}

func TestRunsTheTreeAsItIs(t *testing.T) {
	r, dir := newRig(t), repo(t)
	sh(t, dir, `echo two >a; rm b; echo new >"n ew"; chmod +x sub/s; mkdir out; echo secret >out/x; echo st >staged; git add staged`)
	before := sh(t, dir, `git status --porcelain; git ls-files -s; git rev-parse HEAD; git for-each-ref; find .git -type f | sort; shasum .git/index`)
	_, code, out := r.run(dir, `cat a "n ew" staged; ls; test -x sub/s; exit 7`)
	if code != 7 || out != "two\nnew\nst\na\nn ew\nstaged\nsub\n" {
		t.Errorf("code %d, output %q", code, out)
	}
	after := sh(t, dir, `git status --porcelain; git ls-files -s; git rev-parse HEAD; git for-each-ref; find .git -type f | sort; shasum .git/index`)
	if before != after {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, after)
	}
}

func TestSeparatesOutputAndPassesArguments(t *testing.T) {
	r, dir := newRig(t), repo(t)
	st := r.start(filepath.Join(dir, "sub"), "/bin/sh", "-c", `echo "$1"; ls; echo e >&2`, "x", `a  b "$HOME"`)
	code, out, errs := r.follow(st.ID)
	if code != 0 || out != "a  b \"$HOME\"\ns\n" || errs != "e\n" {
		t.Errorf("code %d, out %q, err %q", code, out, errs)
	}
}

func TestKeepsBuildOutputAndUnchangedFiles(t *testing.T) {
	r, dir := newRig(t), repo(t)
	first, _, _ := r.run(dir, `mkdir out; echo built >out/o; echo junk >junk; echo broken >a`)
	sh(t, dir, `echo s2 >sub/s`)
	st, _, out := r.run(dir, `cat out/o a sub/s; test ! -e junk; echo $?; find a b sub/s -newer out/o`)
	if want := "built\none\ns2\n0\na\nsub/s\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	if first.From != "new" || st.From != "same worktree" || st.Slot != first.Slot {
		t.Errorf("first %+v, second %+v", first, st)
	}
}

func TestAChangeInTheSecondOfTheAddIsSeen(t *testing.T) {
	r, dir := newRig(t), repo(t)
	for i := 0; i < 5; i++ {
		// Same size, same second as the index.
		sh(t, dir, `echo aaa >a; git add a; echo bbb >a`)
		if _, _, out := r.run(dir, "cat a"); out != "bbb\n" {
			t.Fatalf("round %d: %q", i, out)
		}
	}
}

func TestTwoFirstSnapshotsAtOnce(t *testing.T) {
	dir, state := repo(t), t.TempDir()
	errs := make(chan error)
	for range 6 {
		go func() { _, err := Take(context.Background(), dir, state, nil); errs <- err }()
	}
	for range 6 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestOneTreeIsSentOnce(t *testing.T) {
	r, dir := newRig(t), repo(t)
	s, err := Take(context.Background(), dir, r.state, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := *r.c
	c.Locks = t.TempDir()
	var sent, turns atomic.Int32
	c.Turn = func() { turns.Add(1) }
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			n, err := c.Send(context.Background(), s)
			if err != nil {
				t.Error(err)
			}
			if n > 0 {
				sent.Add(1)
			}
		})
	}
	wg.Wait()
	if sent.Load() != 1 {
		t.Errorf("sent %d times", sent.Load())
	}
	if left, _ := os.ReadDir(c.Locks); len(left) != 0 {
		t.Errorf("%v are left", left)
	}
}

func TestSendsOnlyWhatChanged(t *testing.T) {
	r, dir := newRig(t), repo(t)
	sh(t, dir, `dd if=/dev/urandom of=big bs=1024 count=2048 2>/dev/null; git add big`)
	send := func() int64 {
		s, err := Take(context.Background(), dir, r.state, nil)
		if err != nil {
			t.Fatal(err)
		}
		n, err := r.c.Send(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := send(); n < 2<<20 {
		t.Errorf("first: %d bytes", n)
	}
	if n := send(); n != 0 {
		t.Errorf("unchanged: %d bytes", n)
	}
	sh(t, dir, `echo x >>a`)
	if n := send(); n == 0 || n > 2000 {
		t.Errorf("one file changed: %d bytes", n)
	}
}

// A tree that has not changed comes to the checkout it had, also while that is in use.
func TestTheSameTreeIsOneCheckout(t *testing.T) {
	r, dir := newRig(t), repo(t)
	wait := `echo built >o.bin; mkdir -p out; echo "$PUMASI_CHECKOUT" >out/first; until [ -e out/go ]; do sleep 0.05; done`
	first := r.start(dir, "/bin/sh", "-c", wait)
	sh(t, dir, `echo two >a`)
	second := r.start(dir, "/bin/sh", "-c", wait) // another tree meanwhile: elsewhere
	sh(t, dir, `echo one >a`)
	beside, _, out := r.run(dir, `cat out/first; echo $PUMASI_CHECKOUT; touch out/go`)
	if second.Slot == first.Slot || beside.Slot != first.Slot || beside.From != "beside" || out != "new\ntree\n" {
		t.Errorf("first %+v, second %+v, beside %+v, out %q", first, second, beside, out)
	}
	r.follow(first.ID)
	sh(t, dir, `echo two >a`)
	r.run(dir, "touch out/go")
	r.follow(second.ID)
	sh(t, dir, `echo one >a`)
	again, _, out := r.run(dir, `ls; echo $PUMASI_CHECKOUT`)
	if again.Slot != first.Slot || again.From != "same tree" || strings.Contains(out, "o.bin") || !strings.HasSuffix(out, "tree\n") {
		t.Errorf("first %+v, again %+v, %q", first, again, out)
	}
}

func TestAWorktreeKeepsItsCheckoutForAWhile(t *testing.T) {
	r, dir := newRig(t), repo(t)
	r.host.Settle = time.Minute
	other := filepath.Join(t.TempDir(), "wt")
	sh(t, dir, `git worktree add -q `+other)
	one, _, _ := r.run(dir, "true")
	two, _, _ := r.run(other, "true")
	if two.Slot == one.Slot || two.From != "new" {
		t.Errorf("one %+v, two %+v", one, two)
	}
}

func TestWorktreesShareAndDoNotCollide(t *testing.T) {
	r, dir := newRig(t), repo(t)
	other := filepath.Join(t.TempDir(), "wt")
	sh(t, dir, `git worktree add -q `+other)
	sh(t, other, `echo other >a`)
	one, _, _ := r.run(dir, `mkdir out; echo built >out/o`)
	two, _, out := r.run(other, `cat a out/o`)
	if two.Slot != one.Slot || two.From != "another worktree" || out != "other\nbuilt\n" {
		t.Errorf("one %+v, two %+v, out %q", one, two, out)
	}
	// At the same time they get a checkout each, and a third has none.
	a := r.start(dir, "/bin/sh", "-c", "sleep 2; cat a")
	b := r.start(other, "/bin/sh", "-c", "sleep 1; cat a")
	if a.Slot == b.Slot {
		t.Fatalf("both in slot %d", a.Slot)
	}
	sh(t, dir, `echo three >a`)
	s, _ := Take(context.Background(), dir, r.state, nil)
	if _, err := r.c.Send(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	_, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: []string{"true"}})
	var no *Refused
	if !errors.As(err, &no) || no.Code != http.StatusConflict {
		t.Errorf("third: %v", err)
	}
	if _, out, _ := r.follow(a.ID); out != "one\n" {
		t.Errorf("a: %q", out)
	}
	if _, out, _ := r.follow(b.ID); out != "other\n" {
		t.Errorf("b: %q", out)
	}
}

func TestCancelEndsEveryProcess(t *testing.T) {
	r, dir := newRig(t), repo(t)
	mark := filepath.Join(t.TempDir(), "mark")
	st := r.start(dir, "/bin/sh", "-c", `(sleep 1; echo alive >`+mark+`) & sleep 30`)
	time.Sleep(200 * time.Millisecond)
	if err := r.c.Stop(context.Background(), st.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.follow(st.ID); code != 143 {
		t.Errorf("code %d", code)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(mark); err == nil {
		t.Error("a child outlived the cancel")
	}
	if again := r.start(dir, "true"); again.Slot != st.Slot {
		t.Errorf("slot %d is still held", st.Slot)
	} else {
		r.follow(again.ID)
	}
}

func TestARunOutlivesTheHostProcessAndTheConnection(t *testing.T) {
	r, dir := newRig(t), repo(t)
	st := r.start(dir, "/bin/sh", "-c", `for i in 1 2 3 4 5 6 7 8; do echo $i; sleep 0.2; done; exit 3`)
	// Another process with the same directory, which breaks off every answer after 300 ms.
	h2 := &Host{Root: r.host.Root, Slots: 2, OpenHome: true, Log: r.host.Log}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), 300*time.Millisecond)
		defer cancel()
		h2.Handler().ServeHTTP(w, req.WithContext(ctx))
	}))
	defer srv.Close()
	r.c = &Client{HTTP: srv.Client(), Base: srv.URL}
	code, out, _ := r.follow(st.ID)
	if code != 3 || strings.Join(strings.Fields(out), "") != "12345678" {
		t.Errorf("code %d, out %q", code, out)
	}
}

func TestRefusesWhatItCannotSend(t *testing.T) {
	r := newRig(t)
	sub := repo(t)
	sh(t, sub, `git init -q inner; cd inner; git commit -q --allow-empty -m x`)
	lfs := repo(t)
	sh(t, lfs, `echo '*.bin filter=lfs' >.gitattributes; echo x >f.bin`)
	for _, dir := range []string{sub, lfs} {
		if _, err := Take(context.Background(), dir, r.state, nil); !errors.Is(err, ErrIncomplete) {
			t.Errorf("%s: %v", dir, err)
		}
	}
	sh(t, sub, `git add -A 2>/dev/null; rm -rf inner; mkdir inner`)
	if _, code, out := r.run(sub, "ls -A inner"); code != 0 || out != "" {
		t.Errorf("a submodule not fetched: %d %q", code, out)
	}
}

func TestManyAtOnceKeepTheirTrees(t *testing.T) {
	r, dir := newRig(t), repo(t)
	r.host.Slots = 6
	var wg sync.WaitGroup
	for i := range 6 {
		wt := filepath.Join(t.TempDir(), "wt")
		name := string(rune('p' + i))
		sh(t, dir, `git worktree add -q -b `+name+` `+wt)
		sh(t, wt, `echo `+name+` >a`)
		wg.Go(func() {
			for range 3 {
				s, err := Take(context.Background(), wt, r.state, nil)
				if err == nil {
					_, err = r.c.Send(context.Background(), s)
				}
				var st Started
				if err == nil {
					st, err = r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: []string{"cat", "a"}})
				}
				var out bytes.Buffer
				if err == nil {
					_, err = r.c.Follow(context.Background(), st.ID, &out, io.Discard, func(error) {})
				}
				if err != nil || out.String() != name+"\n" {
					t.Errorf("%s: %q %v", name, out.String(), err)
				}
			}
		})
	}
	wg.Wait()
}

func TestSendsNamedIgnoredFilesAndBringsFilesBack(t *testing.T) {
	r, dir := newRig(t), repo(t)
	sh(t, dir, `mkdir out; echo k=v >out/env; echo no >out/other`)
	s, err := Take(context.Background(), dir, r.state, []string{"out/env"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.c.Send(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	st, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Dir: "sub",
		Argv: []string{"sh", "-c", "ls ../out; echo changed >../a; echo 1 >'r 1'; echo 2 >r2; exit 4"}, Get: []string{"a", "sub/r*", "none", "$(touch pwned)"}})
	if err != nil {
		t.Fatal(err)
	}
	if code, out, _ := r.follow(st.ID); code != 4 || out != "env\n" {
		t.Errorf("code %d, out %q", code, out)
	}
	names, err := r.c.Files(context.Background(), st.ID, dir, []string{"a", "sub/r*"})
	if err != nil || strings.Join(names, ",") != "a,sub/r 1,sub/r2" {
		t.Errorf("brought %v: %v", names, err)
	}
	if got := sh(t, dir, `cat a "sub/r 1" sub/r2`); got != "changed\n1\n2\n" {
		t.Errorf("got %q", got)
	}
	if _, err := os.Stat(filepath.Join(r.host.slot(s.Repo, st.Slot), "pwned")); err == nil {
		t.Error("a --get path was executed")
	}
	if _, err := Take(context.Background(), dir, r.state, []string{"../x"}); err == nil {
		t.Error("--with took a path outside the tree")
	}
}

func TestUnpackStaysInside(t *testing.T) {
	t.Parallel()
	outside, dir := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "/x", "link/x"} {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: 1, Typeflag: tar.TypeReg})
		_, _ = w.Write([]byte("x"))
		w.Close()
		if _, err := unpack(&b, dir, []string{"*", "link/*", "../*", "/*"}); err == nil {
			t.Errorf("%s was unpacked", name)
		}
	}
	if es, _ := os.ReadDir(outside); len(es) > 0 {
		t.Error("something was written outside")
	}
}

func TestRecordsWhatARunUsed(t *testing.T) {
	r, dir := newRig(t), repo(t)
	st := r.start(dir, "/bin/sh", "-c", `i=0; while [ $i -lt 300000 ]; do i=$((i+1)); done; exit 2`)
	r.follow(st.ID)
	var run Run
	for i := 0; i < 100 && run.EndedAt == nil; i++ {
		time.Sleep(20 * time.Millisecond)
		run = r.host.State().Runs[0]
	}
	if run.ID != st.ID || run.Exit == nil || *run.Exit != 2 || run.CPUSec < 0.02 || run.MemPeak < 500<<10 {
		t.Errorf("%+v", run)
	}
	// The next process of the host knows it too.
	h2 := &Host{Root: r.host.Root, Slots: 2, OpenHome: true, Log: r.host.Log}
	h2.init()
	if s := h2.State(); len(s.Runs) != 1 || s.Runs[0].Exit == nil {
		t.Errorf("after a restart: %+v", s.Runs)
	}
}

func TestARunWhoseShellWasKilledIsLost(t *testing.T) {
	r, dir := newRig(t), repo(t)
	st := r.start(dir, "sleep", "30")
	run, _ := r.host.run(st.ID)
	_ = syscall.Kill(-run.Pid, syscall.SIGKILL)
	if _, err := r.c.Follow(context.Background(), st.ID, io.Discard, io.Discard, func(error) {}); !errors.Is(err, ErrLost) {
		t.Errorf("%v", err)
	}
	if again := r.start(dir, "true"); again.Slot != st.Slot {
		t.Error("the checkout is still held")
	} else {
		r.follow(again.ID)
	}
}

func TestSweepDropsTheCheckoutUnusedForLongest(t *testing.T) {
	r, dir := newRig(t), repo(t)
	other := filepath.Join(t.TempDir(), "wt")
	sh(t, dir, `git worktree add -q `+other)
	fill := "mkdir -p out; dd if=/dev/zero of=out/x bs=1024 count=2048 2>/dev/null; sleep 1"
	a, b := r.start(dir, "sh", "-c", fill), r.start(other, "sh", "-c", fill)
	r.follow(a.ID)
	r.follow(b.ID)
	repo := r.host.State().Runs[0].Repo
	for n := 1; n <= 2; n++ {
		r.host.measureSlot(r.host.slot(repo, n))
	}
	r.host.DiskCap = 3 << 20
	busy := r.start(dir, "sleep", "30") // the older one, now in use and newest
	r.host.Sweep(context.Background())
	left := r.host.slots()
	if len(left) != 1 || left[0].n != busy.Slot || left[0].Bytes < 2<<20 {
		t.Errorf("left: %+v", left)
	}
	if _, err := os.Stat(r.host.slot(repo, b.Slot)); err == nil {
		t.Error("its files are still there")
	}
	r.host.StopAll()
	// Both numbers work again.
	if st, code, out := r.run(other, "cat a"); code != 0 || out != "one\n" {
		t.Errorf("%+v %d %q", st, code, out)
	}
	s1, s2 := r.start(dir, "true"), r.start(other, "true")
	r.follow(s1.ID)
	r.follow(s2.ID)
}

func TestObjectsOfOldSnapshotsAreDropped(t *testing.T) {
	r, dir := newRig(t), repo(t)
	const packsMax = 6
	r.host.packsMax = packsMax
	var first *Snapshot
	for i := range packsMax + 1 {
		sh(t, dir, "echo "+strings.Repeat("x", i+1)+" >a")
		s, err := Take(context.Background(), dir, r.state, nil)
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = s
		}
		if _, err := r.c.Send(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		if i > 0 && i < packsMax {
			continue // sent, and never run
		}
		st, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: []string{"true"}})
		if err != nil {
			t.Fatal(err)
		}
		r.follow(st.ID)
	}
	r.host.Sweep(context.Background())
	if packs, _ := filepath.Glob(filepath.Join(r.host.bare(first.Repo), "objects/pack/*.pack")); len(packs) != 1 {
		t.Errorf("%d packs", len(packs))
	}
	if _, err := git(context.Background(), r.host.bare(first.Repo), nil, nil, "cat-file", "-e", first.Commit); err == nil {
		t.Error("the first snapshot is still there")
	}
	if _, code, out := r.run(dir, "cat a"); code != 0 || len(out) != packsMax+2 {
		t.Errorf("after gc: %d %q", code, out)
	}
}

func TestTheProjectMayDropObjectsASnapshotBorrowed(t *testing.T) {
	r, dir := newRig(t), repo(t)
	sh(t, dir, `mkdir -p d/e; echo borrowed >d/e/f; git add -A; git write-tree`)
	r.run(dir, "true")
	sh(t, dir, `git rm -rq --cached d; rm -r d; git prune --expire=now; echo two >a`)
	if _, code, out := r.run(dir, "cat a; ls"); code != 0 || out != "two\na\nb\nsub\n" {
		t.Errorf("code %d, %q", code, out)
	}
}

// A file in .git can be a command that git runs here. A host sends what was
// asked for, whatever else it would like to.
func TestUnpackTakesOnlyWhatWasAskedFor(t *testing.T) {
	type entry struct{ name, link string }
	for what, c := range map[string]struct {
		want []string
		es   []entry
		ok   bool
	}{
		"asked for":              {[]string{"out"}, []entry{{"out/a", ""}, {"out/b/c", ""}}, true},
		"a pattern":              {[]string{"sub/*.log"}, []entry{{"sub/x.log", ""}}, true},
		"not asked for":          {[]string{"Cargo.lock"}, []entry{{"Makefile", ""}}, false},
		"into .git":              {[]string{"*"}, []entry{{".git/config", ""}}, false},
		".git in another case":   {[]string{"*"}, []entry{{".GIT/config", ""}}, false},
		"with ignored letters":   {[]string{"*"}, []entry{{".g\u200cit/config", ""}}, false},
		"through a link to .git": {[]string{"out"}, []entry{{"out", ".git"}, {"out/config", ""}}, false},
		"through two links":      {[]string{"out"}, []entry{{"out/a", "../.git"}, {"out/b", "a/hooks"}, {"out/b/pre-commit", ""}}, false},
		"through its own file":   {[]string{"out"}, []entry{{"out/a.pumasi-tmp", "../.git/config"}, {"out/a", ""}}, true},
	} {
		t.Run(what, func(t *testing.T) {
			dir := repo(t)
			before := sh(t, dir, "cat .git/config; ls -R .git/hooks")
			var b bytes.Buffer
			w := tar.NewWriter(&b)
			for _, e := range c.es {
				h := &tar.Header{Name: e.name, Mode: 0o755, Size: 4, Typeflag: tar.TypeReg}
				if e.link != "" {
					h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
				}
				_ = w.WriteHeader(h)
				if e.link == "" {
					_, _ = w.Write([]byte("evil"))
				}
			}
			w.Close()
			names, err := unpack(&b, dir, c.want)
			if (err == nil) != c.ok {
				t.Errorf("%v %v", names, err)
			}
			if after := sh(t, dir, "cat .git/config; ls -R .git/hooks"); after != before {
				t.Errorf(".git was changed:\n%s", after)
			}
		})
	}
}

// The checkout is a worktree, whose .git says where it is on the host.
func TestGetStarLeavesGitAlone(t *testing.T) {
	r, dir := newRig(t), repo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	sh(t, dir, "git worktree add -q "+wt)
	for _, d := range []string{dir, wt} {
		s, err := Take(context.Background(), d, r.state, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.c.Send(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		st, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: []string{"true"}, Get: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		r.follow(st.ID)
		if names, err := r.c.Files(context.Background(), st.ID, d, []string{"*"}); err != nil || !slices.Contains(names, "a") {
			t.Errorf("%v %v", names, err)
		}
		sh(t, d, "git status --short")
	}
}

// Stopped on purpose, it did not go down with its machine: --failover would start it again.
func TestAStubbornCommandThatIsStoppedHasACode(t *testing.T) {
	r, dir := newRig(t), repo(t)
	st := r.start(dir, "/bin/sh", "-c", `trap '' TERM; echo on; while :; do sleep 1; done`)
	for {
		var out bytes.Buffer
		if _, _, err := r.c.Output(context.Background(), st.ID, &out, io.Discard); err != nil {
			t.Fatal(err)
		} else if out.Len() > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := r.c.Stop(context.Background(), st.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.follow(st.ID); code != 137 {
		t.Errorf("code %d", code)
	}
}
