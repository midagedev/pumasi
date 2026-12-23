//go:build darwin || linux

package remote

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ruled is a rig whose host has these rules. $T in them is a directory.
func ruled(t *testing.T, slots int, rules string) (r *rig, dir string) {
	t.Parallel()
	dir = t.TempDir()
	conf := filepath.Join(dir, "host.yaml")
	if err := os.WriteFile(conf, []byte(strings.ReplaceAll(rules, "$T", dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	return rigFor(t, &Host{Root: t.TempDir(), Slots: slots, OpenHome: true, Conf: conf}), dir
}

func (r *rig) launch(dir string, req StartRequest, script string) Started {
	r.t.Helper()
	s, err := Take(context.Background(), dir, r.state, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.c.Send(context.Background(), s); err != nil {
		r.t.Fatal(err)
	}
	req.Repo, req.Worktree, req.Commit, req.Argv = s.Repo, s.Worktree, s.Commit, []string{"sh", "-c", script}
	st, err := r.c.Start(context.Background(), req)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

func (r *rig) phaseOf(id string) (string, string) {
	for _, x := range r.host.State().Runs {
		if x.ID == id {
			return x.Phase, x.Why
		}
	}
	return "", ""
}

func (r *rig) until(id, phase string) string {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if p, why := r.phaseOf(id); p == phase {
			return why
		}
	}
	p, why := r.phaseOf(id)
	r.t.Fatalf("%s is in %q (%s), not %q", id, p, why, phase)
	return ""
}

func lines(t *testing.T, p string) []string {
	b, _ := os.ReadFile(p)
	return strings.Fields(string(b))
}

const gpu = "resources: {gpu: {env: {CARD: \"7\"}}}"

func TestOneAtATimeHoldsAResource(t *testing.T) {
	r, tmp := ruled(t, 4, gpu)
	dir, log := repo(t), filepath.Join(tmp, "log")
	script := `[ "$CARD" = 7 ] || echo nocard >>` + log + `; echo in >>` + log + `; until [ -e ` + tmp + `/go ]; do sleep 0.05; done; sleep 0.1; echo out >>` + log
	var ids []string
	for range 3 {
		ids = append(ids, r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}}}, script).ID)
	}
	other := r.launch(dir, StartRequest{}, "exit 0") // needs no card and does not wait
	if code, _, _ := r.follow(other.ID); code != 0 { // before any of them may end
		t.Error(code)
	}
	_ = os.WriteFile(filepath.Join(tmp, "go"), nil, 0o600)
	for _, id := range ids {
		r.follow(id)
	}
	if got := strings.Join(lines(t, log), " "); got != "in out in out in out" {
		t.Error(got)
	}
	s, _ := Take(context.Background(), dir, r.state, nil)
	if _, err := r.c.Start(context.Background(), StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: []string{"true"}, Needs: Needs{Use: []string{"tpu"}}}); err == nil {
		t.Error("a resource the host does not have")
	}
}

func TestTheFirstCommandNeedsNoResource(t *testing.T) {
	r, _ := ruled(t, 3, gpu)
	dir := repo(t)
	holder := r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}}}, "sleep 3")
	r.until(holder.ID, PhaseMain)
	st := r.launch(dir, StartRequest{Needs: Needs{First: "echo built >out.txt; echo first", Use: []string{"gpu"}}}, "cat out.txt")
	if why := r.until(st.ID, PhaseWaiting); !strings.Contains(why, "gpu is in use") {
		t.Error(why)
	}
	if code, out, errs := r.follow(st.ID); code != 0 || out != "first\nbuilt\n" || !strings.Contains(errs, "pumasi: waiting: gpu is in use") {
		t.Errorf("%d %q %q", code, out, errs)
	}
	st = r.launch(dir, StartRequest{Needs: Needs{First: "exit 9"}}, "echo ran")
	if code, out, _ := r.follow(st.ID); code != 9 || out != "" {
		t.Errorf("after a first command that failed: %d %q", code, out)
	}
}

func TestLocksOfOthersAreRespectedAndHeld(t *testing.T) {
	r, tmp := ruled(t, 3, "always: {wait_locks: [$T/lease], wait_files: ['$T/*-hold'], quiet: 2s}\nresources: {gpu: {locks: [$T/card]}, own: {wait_locks: [$T/card]}}")
	dir := repo(t)
	lock := func(name string) *os.File {
		f, why, err := takeLock(filepath.Join(tmp, name))
		if f == nil {
			t.Fatal(why, err)
		}
		return f
	}
	// The lease, then a hold: nothing starts, and not in a short gap between them.
	lease := lock("lease")
	st := r.launch(dir, StartRequest{}, "date +%s")
	if why := r.until(st.ID, PhaseWaiting); !strings.Contains(why, "lease is locked") {
		t.Error(why)
	}
	r.host.Sample()
	if h := r.host.State().Hold; !strings.Contains(h, "lease is locked") {
		t.Errorf("the host says %q", h)
	}
	hold := filepath.Join(tmp, "x-hold")
	_ = os.WriteFile(hold, nil, 0o600)
	lease.Close()
	time.Sleep(1200 * time.Millisecond)
	_ = os.Remove(hold)
	free := time.Now().Unix()
	_, out, _ := r.follow(st.ID)
	var at int64
	if _, err := fmt.Sscan(out, &at); err != nil || at < free+1 {
		t.Errorf("ran at %d, free since %d", at, free)
	}

	// The card's lock: waited for, and held so that others see it.
	card := lock("card")
	st = r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}}}, "sleep 2")
	r.until(st.ID, PhaseWaiting)
	card.Close()
	r.until(st.ID, PhaseMain)
	if is, _ := lockBusy(filepath.Join(tmp, "card")); !is {
		t.Error("the run does not hold the card's lock")
	}
	r.follow(st.ID)
	// Only waited for: the command can take it itself.
	st = r.launch(dir, StartRequest{Needs: Needs{Use: []string{"own"}}}, "sleep 1")
	r.until(st.ID, PhaseMain)
	lock("card").Close()
	r.follow(st.ID)
}

func TestExclusiveIsAlone(t *testing.T) {
	r, tmp := ruled(t, 6, gpu)
	dir, log := repo(t), filepath.Join(tmp, "log")
	mark := func(n string) string { return "echo " + n + "+ >>" + log + "; sleep 1; echo " + n + "- >>" + log }
	a := r.launch(dir, StartRequest{}, mark("a"))
	r.until(a.ID, PhaseMain)
	x := r.launch(dir, StartRequest{Needs: Needs{Exclusive: true, Use: []string{"gpu"}, First: "sleep 0.1"}}, mark("x"))
	r.until(x.ID, PhaseWaiting)
	b := r.launch(dir, StartRequest{}, mark("b"))
	y := r.launch(dir, StartRequest{Needs: Needs{Exclusive: true}}, mark("y"))
	c := r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}}}, mark("c"))
	for _, s := range []Started{a, x, b, y, c} {
		if code, _, errs := r.follow(s.ID); code != 0 {
			t.Errorf("%d %s", code, errs)
		}
	}
	got := lines(t, log)
	for _, n := range []string{"x", "y"} {
		if i := slices.Index(got, n+"+"); i < 0 || got[i+1] != n+"-" {
			t.Errorf("%s was not alone: %v", n, got)
		}
	}
	if slices.Index(got, "x+") > slices.Index(got, "y+") || slices.Index(got, "x+") > slices.Index(got, "b+") {
		t.Errorf("out of turn: %v", got)
	}
	var run Run
	for i := 0; i < 50 && run.EndedAt == nil; i++ {
		time.Sleep(20 * time.Millisecond)
		for _, v := range r.host.State().Runs {
			if v.ID == x.ID {
				run = v
			}
		}
	}
	if run.MainSec < 0.9 || run.MainSec > 3 || run.Load[0] <= 0 {
		t.Errorf("%+v", run)
	}
}

func TestTheLineGoesByPriority(t *testing.T) {
	r, tmp := ruled(t, 4, gpu)
	dir, log := repo(t), filepath.Join(tmp, "log")
	use := func(class int, script string) Started {
		return r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}, Class: class}}, script)
	}
	h := use(1, "sleep 3")
	r.until(h.ID, PhaseMain)
	var ids []string
	for _, c := range []int{2, 1, 0} {
		st := use(c, fmt.Sprintf("echo %d >>%s", c, log))
		r.until(st.ID, PhaseWaiting)
		ids = append(ids, st.ID)
	}
	for _, id := range ids {
		r.follow(id)
	}
	if got := strings.Join(lines(t, log), ""); got != "012" {
		t.Error(got)
	}
}

func TestMemoryLimit(t *testing.T) {
	r, _ := ruled(t, 2, "max_mem: 60M")
	dir := repo(t)
	eat := `x=$(head -c 40000000 /dev/zero | tr '\0' a); y=$x$x$x; sleep 5; echo survived`
	st := r.launch(dir, StartRequest{}, eat)
	code, out, errs := r.follow(st.ID)
	if code != 137 || out != "" || !strings.Contains(errs, "limit is 0.1 GB") {
		t.Errorf("%d %q %q", code, out, errs)
	}
	if st := r.launch(dir, StartRequest{MemLimit: 4 << 30}, "echo ok"); st.ID != "" {
		if _, out, _ := r.follow(st.ID); out != "ok\n" {
			t.Error(out)
		}
	}
}

func TestStopWhileWaitingAndAKilledHolder(t *testing.T) {
	r, _ := ruled(t, 3, gpu)
	dir := repo(t)
	needs := Needs{Use: []string{"gpu"}}
	h := r.launch(dir, StartRequest{Needs: needs}, "sleep 30")
	r.until(h.ID, PhaseMain)
	w := r.launch(dir, StartRequest{Needs: needs}, "true")
	r.until(w.ID, PhaseWaiting)
	if err := r.c.Stop(context.Background(), w.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.follow(w.ID); code != 143 {
		t.Error(code)
	}
	// Nothing of a run that was killed outright holds on to the card.
	run, _ := r.host.run(h.ID)
	_ = syscall.Kill(-run.Pid, syscall.SIGKILL)
	n := r.launch(dir, StartRequest{Needs: needs}, "echo mine")
	if _, out, _ := r.follow(n.ID); out != "mine\n" {
		t.Error(out)
	}
}

// `timeout` puts its command in a process group of its own, as this does.
func TestStopReachesOtherGroups(t *testing.T) {
	r, _ := ruled(t, 2, "")
	const script = `exec bash -c 'set -m; sleep 300 & echo $! > pid; wait $!'`
	for _, how := range []string{"stop", "left behind"} {
		s := script
		if how == "left behind" {
			s = `bash -c 'set -m; sleep 300 & echo $! > pid'; cat pid; exit 4`
		}
		st := r.launch(repo(t), StartRequest{}, s)
		run, _ := r.host.run(st.ID)
		pid := 0
		for end := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if b, err := os.ReadFile(filepath.Join(strings.TrimSuffix(run.Lock, ".lock"), "pid")); err == nil {
				_, _ = fmt.Sscan(string(b), &pid)
			}
		}
		if how == "stop" {
			if err := r.c.Stop(context.Background(), st.ID); err != nil {
				t.Fatal(err)
			}
		}
		r.follow(st.ID)
		if pid == 0 || syscall.Kill(pid, 0) == nil {
			t.Errorf("%s: pid %d still runs", how, pid)
		}
	}
}

func TestGivesUpWaiting(t *testing.T) {
	r, tmp := ruled(t, 2, "always: {wait_files: [$T/busy]}")
	_ = os.WriteFile(filepath.Join(tmp, "busy"), nil, 0o600)
	at := time.Now().Add(100 * time.Millisecond)
	st := r.launch(repo(t), StartRequest{GiveUp: &at}, "echo ran")
	if code, out, errs := r.follow(st.ID); code != ExitWaited || out != "" || !strings.Contains(errs, "not started within") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

func TestDetachedEndsWithTheRun(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil || runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	r, tmp := ruled(t, 1, "")
	pid := filepath.Join(tmp, "pid")
	st := r.launch(repo(t), StartRequest{}, `setsid -f sh -c 'echo $$ >`+pid+`; exec sleep 300'; until [ -s `+pid+` ]; do sleep 0.05; done`)
	r.follow(st.ID)
	n, _ := strconv.Atoi(strings.Join(lines(t, pid), ""))
	if n == 0 || syscall.Kill(n, 0) == nil {
		t.Errorf("pid %d still runs", n)
	}
}

// As under init: a daemon that was stopped is gone, and no zombie.
func TestOrphansAreReaped(t *testing.T) {
	r, _ := ruled(t, 1, "")
	st := r.launch(repo(t), StartRequest{}, `sh -c 'sleep 300 & echo $! >pid'; p=$(cat pid); kill $p
for i in $(seq 100); do kill -0 $p 2>/dev/null || { echo gone; exit 3; }; sleep 0.05; done; echo still there`)
	if code, out, errs := r.follow(st.ID); code != 3 || out != "gone\n" {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

func TestWaitedFor(t *testing.T) {
	for file, want := range map[string]bool{
		"/l/gate.lock": true, "/l/other.lock": false,
		"/root/.cargo/.package-cache": true, "/root/.cargo/.package-cache-mutate": false,
		"/w/target/release/.cargo-lock": false,
		"/dev/nvidia0":                  true, "/dev/nvidia-uvm": true, "/dev/nvidiactl": false,
	} {
		if waitedFor(file, []string{"/l/gate.lock"}) != want {
			t.Errorf("%s: not %v", file, want)
		}
	}
}

func TestPausesWhileOthersHaveTheMachine(t *testing.T) {
	r, tmp := ruled(t, 2, "pause: true\nalways: {wait_files: [$T/lease]}\nresources: {gpu: {}}")
	dir, lease := repo(t), filepath.Join(tmp, "lease")
	// A process group of its own, as `timeout` makes, stops too.
	tick := func(log string) string {
		return `bash -c 'set -m; (while :; do echo x >>` + log + `; sleep 0.05; done) & p=$!; until [ -e ` + tmp + `/end ]; do sleep 0.05; done; kill $p'`
	}
	free, held := filepath.Join(tmp, "free"), filepath.Join(tmp, "held")
	a := r.launch(dir, StartRequest{}, tick(free))
	b := r.launch(dir, StartRequest{Needs: Needs{Use: []string{"gpu"}}}, tick(held))
	r.until(a.ID, PhaseMain)
	r.until(b.ID, PhaseMain)
	_ = os.WriteFile(lease, nil, 0o600)
	why := func(want string) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, w := r.phaseOf(a.ID); strings.HasPrefix(w, want) && (w == "") == (want == "") {
				return
			} else if time.Now().After(end) {
				t.Fatalf("%q, not %q", w, want)
			}
		}
	}
	why("paused: ")
	time.Sleep(1500 * time.Millisecond) // one born between two looks is stopped at the next
	f0, h0 := len(lines(t, free)), len(lines(t, held))
	time.Sleep(time.Second)
	if f1, h1 := len(lines(t, free)), len(lines(t, held)); f1 != f0 || h1 == h0 {
		t.Errorf("paused: %d then %d; with the card: %d then %d", f0, f1, h0, h1)
	}
	_ = os.Remove(lease)
	why("")
	_ = os.WriteFile(filepath.Join(tmp, "end"), nil, 0o600)
	if code, _, errs := r.follow(a.ID); code != 0 || !strings.Contains(errs, "goes on after a pause") {
		t.Errorf("%d %q", code, errs)
	}
	r.follow(b.ID)

	// One that is paused can be stopped.
	_ = os.Remove(filepath.Join(tmp, "end"))
	a = r.launch(dir, StartRequest{}, tick(free))
	r.until(a.ID, PhaseMain)
	_ = os.WriteFile(lease, nil, 0o600)
	why("paused: ")
	if err := r.c.Stop(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := r.follow(a.ID); code != 143 {
		t.Error(code)
	}
}

func TestEnvOfTheHost(t *testing.T) {
	r, tmp := ruled(t, 2, "env: {DATA: /data}\nprofile: $T/profile.sh")
	_ = os.WriteFile(filepath.Join(tmp, "profile.sh"), []byte("export FROM_PROFILE='a b'\nexport PATH=/opt/x:$PATH\necho noise\n"), 0o600)
	st := r.launch(repo(t), StartRequest{Env: map[string]string{"MINE": "1"}}, `echo "$DATA $FROM_PROFILE $MINE ${PATH%%:*} $PUMASI_RUN"`)
	if _, out, _ := r.follow(st.ID); out != "/data a b 1 /opt/x "+st.ID+"\n" {
		t.Errorf("%q", out)
	}
}

func TestLanguageOfTheHost(t *testing.T) {
	env := []string{"LANG=ko_KR.UTF-8", "LC_ALL=ko_KR.UTF-8", "HOME=/h", "TOKEN=x"}
	want := []string{"PATH=/bin", "LANG=ko_KR.UTF-8", "LC_ALL=ko_KR.UTF-8", "HOME=/h"}
	if runtime.GOOS == "linux" {
		want = []string{"PATH=/bin", "LANG=C.UTF-8", "HOME=/h"}
	}
	if got := hostEnv(env, "/bin"); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := hostEnv(env, "/bin", map[string]string{"LANG": "de_DE.UTF-8"}); got[len(got)-1] != "LANG=de_DE.UTF-8" {
		t.Errorf("--env does not win: %q", got)
	}
}

func TestWrongRulesCloseTheHost(t *testing.T) {
	for _, bad := range []string{"resource: {}", "always: {wait_locks: [rel]}", "resources: {gpu: {count: 2, locks: [/x]}}", "max_mem: lots", "always: {quiet: soon}", "nice: 20", "min_free: much"} {
		p := filepath.Join(t.TempDir(), "host.yaml")
		_ = os.WriteFile(p, []byte(bad), 0o600)
		h := rigFor(t, &Host{Root: t.TempDir(), Slots: 1, OpenHome: true, Conf: p}).host
		h.Sample()
		if h.State().Closed == "" {
			t.Errorf("%s was taken", bad)
		}
	}
}
