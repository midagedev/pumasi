//go:build darwin || linux

package remote

import (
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
	"strings"
	"sync"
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
	h := &Host{Root: t.TempDir(), Slots: 2, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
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
	s, err := Take(context.Background(), dir, r.state)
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

func TestSendsOnlyWhatChanged(t *testing.T) {
	r, dir := newRig(t), repo(t)
	sh(t, dir, `dd if=/dev/urandom of=big bs=1024 count=2048 2>/dev/null; git add big`)
	send := func() int64 {
		s, err := Take(context.Background(), dir, r.state)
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
	s, _ := Take(context.Background(), dir, r.state)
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
	if err := r.c.Cancel(context.Background(), st.ID); err != nil {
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
	h2 := &Host{Root: r.host.Root, Slots: 2, Log: r.host.Log}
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
		if _, err := Take(context.Background(), dir, r.state); !errors.Is(err, ErrIncomplete) {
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
				s, err := Take(context.Background(), wt, r.state)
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
