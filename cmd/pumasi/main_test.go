//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLastLines(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"", 2, ""}, {"a\nb\nc\n", 2, "b\nc\n"}, {"a\nb\nc", 2, "b\nc"}, {"a\n", 5, "a\n"}, {"a\n\n", 1, "\n"}} {
		if got := lastLines(c.in, c.n); got != c.want {
			t.Errorf("%q, %d: %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestParseBytes(t *testing.T) {
	for in, want := range map[string]int64{"": 0, "6G": 6 << 30, "1.5g": 3 << 29, "512MB": 512 << 20, "7": 7} {
		if got, err := parseBytes(in); err != nil || got != want {
			t.Errorf("%q: %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"x", "-1G", "G", "B"} {
		if got, err := parseBytes(in); err == nil && in != "B" {
			t.Errorf("%q: %d", in, got)
		}
	}
}

func TestRepoFile(t *testing.T) {
	dir := t.TempDir()
	if f, err := readRepoFile(dir); err != nil || f.OS != "" {
		t.Errorf("none: %+v %v", f, err)
	}
	p := filepath.Join(dir, ".pumasi.yaml")
	_ = os.WriteFile(p, []byte("os: linux\nwith: [.env]\nenv: [CI=1]\n"), 0o600)
	if f, err := readRepoFile(dir); err != nil || f.OS != "linux" || len(f.With) != 1 || f.Env[0] != "CI=1" {
		t.Errorf("%+v %v", f, err)
	}
	_ = os.WriteFile(p, []byte("whit: [.env]\n"), 0o600)
	if _, err := readRepoFile(dir); err == nil {
		t.Error("a mistyped key was taken")
	}
}

func TestRulesOfTheRepository(t *testing.T) {
	f := repoFile{OS: "linux", With: []string{".env"}, Rules: []repoRule{
		{Match: "*gpu-gate.sh*", Use: []string{"gpu"}, NeedEnv: []string{"TIER"}},
		{Match: "bench *", Exclusive: true, Mem: "100G"},
	}}
	o := runOpts{env: envFlag{}, argv: []string{"bash", "tools/gpu-gate.sh", "x"}}
	if err := f.apply(&o); err == nil {
		t.Error("a missing variable was let through")
	}
	o = runOpts{env: envFlag{"TIER": "real"}, argv: o.argv}
	if err := f.apply(&o); err != nil || len(o.need.Use) != 1 || o.need.Exclusive || o.need.OS != "linux" || len(o.repoWith) != 1 {
		t.Errorf("%+v %v", o, err)
	}
	o = runOpts{env: envFlag{}, argv: []string{"bench", "a"}}
	if err := f.apply(&o); err != nil || !o.need.Exclusive || o.need.Mem != 100<<30 || !o.need.MemAsked || len(o.need.Use) != 0 {
		t.Errorf("%+v %v", o, err)
	}
}

// Every command and flag the skill shows must exist.
func TestTheSkillIsTrue(t *testing.T) {
	src, _ := os.ReadFile("run.go")
	runs, _ := os.ReadFile("runs.go")
	for _, f := range []string{"get", "with", "env", "wait", "or-local", "os", "host", "tail", "use", "first", "exclusive", "mem", "priority", "arch", "each", "shards", "tool", "failover", "forward"} {
		if !strings.Contains(skill, "--"+f) {
			t.Errorf("the skill does not mention --%s", f)
		}
		if !strings.Contains(string(src)+string(runs), `"`+f+`"`) {
			t.Errorf("no flag --%s", f)
		}
	}
	if !strings.HasPrefix(skill, "---\nname: pumasi\ndescription: ") {
		t.Error("frontmatter")
	}
}

func TestTwoSignalsAtOnceAreOne(t *testing.T) {
	sig, told, left := make(chan os.Signal), make(chan struct{}), make(chan struct{})
	close(told)
	go func() { leave(sig, told, 100*time.Millisecond); close(left) }()
	sig <- syscall.SIGTERM
	select {
	case <-left:
		t.Fatal("left at the echo of the first signal")
	case <-time.After(150 * time.Millisecond):
	}
	sig <- syscall.SIGTERM
	<-left
}
