//go:build darwin || linux

package remote

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/meter"
)

func timeoutCmd(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	at, err := linkTimeout(exe, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command(at, args...)
}

// codeOf is the exit code as a shell shows it.
func codeOf(err error) int {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return 0
	}
	if ws := ee.Sys().(syscall.WaitStatus); ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ee.ExitCode()
}

func TestTimeoutEndsLikeTimeout(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"60", "true"}, 0},
		{[]string{"--kill-after=10", "1m", "sh", "-c", "exit 7"}, 7},
		{[]string{"0", "sh", "-c", "exit 3"}, 3},
		{[]string{"0.2", "sleep", "30"}, 124},
		{[]string{"-k", "0.2", "0.2", "sh", "-c", "trap '' TERM; while :; do sleep 0.05; done"}, 137},
		{[]string{"60", "sh", "-c", "kill -KILL $$"}, 137},
		{[]string{"60", "/no/such/program"}, 127},
		{[]string{"60", "/"}, 126},
		{[]string{"soon", "true"}, 125},
		{[]string{"--foreground", "1", "true"}, 125},
		{[]string{"60"}, 125},
	} {
		if got := codeOf(timeoutCmd(t, c.args...).Run()); got != c.code {
			t.Errorf("%q: %d, want %d", c.args, got, c.code)
		}
	}
}

func TestTimeoutPassesASignalOn(t *testing.T) {
	t.Parallel()
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := timeoutCmd(t, "60", "sh", "-c", "trap 'exit 9' TERM; touch "+ready+"; while :; do sleep 0.05; done")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFile(t, ready)
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if got := codeOf(cmd.Wait()); got != 9 {
		t.Error(got)
	}
}

// Stopped for longer than its time, it ends well: the pause did not count.
func TestTimeoutDoesNotCountAPause(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	dir := t.TempDir()
	ready, end := filepath.Join(dir, "ready"), filepath.Join(dir, "end")
	cmd := timeoutCmd(t, "2", "sh", "-c", "touch "+ready+"; until [ -e "+end+" ]; do sleep 0.05; done; echo done")
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFile(t, ready)
	all := meter.Tree(cmd.Process.Pid)
	for _, pid := range all {
		_ = syscall.Kill(pid, syscall.SIGSTOP)
	}
	time.Sleep(3 * time.Second)
	_ = os.WriteFile(end, nil, 0o600)
	for _, pid := range all {
		_ = syscall.Kill(pid, syscall.SIGCONT)
	}
	if got := codeOf(cmd.Wait()); got != 0 || out.String() != "done\n" {
		t.Errorf("%d %q", got, out.String())
	}
}

func TestCommandsGetTheTimeout(t *testing.T) {
	r, _ := ruled(t, 1, "")
	st := r.launch(repo(t), StartRequest{}, `"$PUMASI_TIMEOUT" -k 1 0.2 sleep 30; echo "rc=$?"`)
	if code, out, errs := r.follow(st.ID); code != 0 || out != "rc=124\n" {
		t.Errorf("%d %q %q", code, out, errs)
	}
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}
}
