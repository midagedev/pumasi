//go:build darwin || linux

package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHold(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "lead.hold")
	run := func() *supervisor {
		return &supervisor{watch: watch{}, spec: spec{Root: dir, Hold: &Hold{File: file, Text: "owner=lead since={since} until={until} reason=runs"}}}
	}
	up := func() bool { _, err := os.Stat(file); return err == nil }
	must := func(s *supervisor, wait string) {
		t.Helper()
		why, err := s.takeHold()
		if err != nil || (why == "") != (wait == "") || !strings.Contains(why, wait) {
			t.Fatalf("why %q, err %v; want %q", why, err, wait)
		}
	}
	a, b := run(), run()
	must(a, "")
	must(b, "")
	if txt, _ := os.ReadFile(file); !untilRE.Match(txt) || strings.Contains(string(txt), "{") {
		t.Fatalf("%q", txt)
	}
	a.dropHold()
	if !up() {
		t.Fatal("down although a run still has it")
	}
	b.dropHold()
	if up() {
		t.Fatal("up although no run has it")
	}

	// Someone else's: waited for, not taken away, until it is past its end.
	write := func(until int64) {
		if err := os.WriteFile(file, fmt.Appendf(nil, "owner=x until=%d\n", until), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(time.Now().Unix() + 100)
	must(a, "owner=x")
	a.dropHold()
	if !up() {
		t.Fatal("removed the hold of another")
	}
	write(time.Now().Unix() - 1)
	must(a, "")
	a.hold.Close() // a crash: the file stays
	a.hold = nil
	must(b, "")
	b.dropHold()
	if up() {
		t.Fatal("a leftover stayed")
	}

	// It gives way when the others went up in the meantime.
	a.Always.WaitCmd = "[ ! -e '" + file + "' ] || echo the bench is up"
	must(a, "the bench is up")
	a.drop()
	if up() {
		t.Fatal("did not give way")
	}
}

func TestWaitCmd(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "x")
	w, s := Waits{WaitCmd: "[ ! -e '" + flag + "' ] || echo bench by pid 7", Quiet: Duration(300 * time.Millisecond)}, watch{}
	if why := s.busy(w); why != "" {
		t.Fatal(why)
	}
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if why := s.busy(w); why != "bench by pid 7" {
		t.Fatal(why)
	}
	_ = os.Remove(flag)
	if why := s.busy(w); !strings.Contains(why, "must be quiet") {
		t.Fatalf("%q", why)
	}
	time.Sleep(350 * time.Millisecond)
	if why := s.busy(w); why != "" {
		t.Fatal(why)
	}
	if why := s.busy(Waits{WaitCmd: "exit 3"}); !strings.Contains(why, "wait_cmd failed") {
		t.Fatalf("a wait_cmd that fails must hold back: %q", why)
	}
}
