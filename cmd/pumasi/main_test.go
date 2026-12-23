//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// Every command and flag the skill shows must exist.
func TestTheSkillIsTrue(t *testing.T) {
	src, _ := os.ReadFile("run.go")
	runs, _ := os.ReadFile("runs.go")
	for _, f := range []string{"get", "with", "env", "wait", "or-local", "os", "host", "tail"} {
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
