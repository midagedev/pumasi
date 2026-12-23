//go:build darwin || linux

package meter

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestRunsMeasuresATree(t *testing.T) {
	// The work is done by a grandchild.
	cmd := exec.Command("/bin/sh", "-c", `(while :; do :; done) & wait`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	defer func() { _ = syscall.Kill(-pid, syscall.SIGKILL); _ = cmd.Wait() }()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		us, err := Runs([]int{pid})
		if err != nil {
			t.Fatal(err)
		}
		if u := us[pid]; u.CPUUsec > 200_000 && u.Mem > 100<<10 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no cpu time seen: %+v", us)
		}
	}
}

func TestReadHost(t *testing.T) {
	h, err := ReadHost()
	if err != nil || h.Mem < 1<<28 || h.MemAvail <= 0 || h.MemAvail > h.Mem || h.CPUUsec == 0 {
		t.Fatalf("%+v %v", h, err)
	}
}
