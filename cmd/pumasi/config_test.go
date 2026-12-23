//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRemoteName(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Acme/web.git":           "github.com/acme/web",
		"https://github.com/acme/web":           "github.com/acme/web",
		"https://user:pw@github.com/acme/web/":  "github.com/acme/web",
		"ssh://git@git.acme.com:2222/a/b/c.git": "git.acme.com/a/b/c",
		"work-alias:acme/web.git":               "work-alias/acme/web",
		"/srv/git/web.git":                      "/srv/git/web",
	} {
		if got := remoteName(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestUnder(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"~/work", home + "/work", true},
		{"~/work", home + "/work/a/b", true},
		{"~/work", home + "/work-too/a", false},
		{"~/work/*-secret", home + "/work/x-secret/.git", true},
		{"github.com/Acme", "github.com/acme/web", true},
		{"github.com/acme", "github.com/acme-labs/web", false},
		{"*/acme", "alias/acme/web", true},
		{"*/acme", "/acme/web", true},
		{"github.com/acme/web", "github.com/acme/api", false},
	} {
		if got := under(c.pattern, c.name); got != c.want {
			t.Errorf("%s of %s: %v", c.pattern, c.name, got)
		}
	}
}

// A worktree elsewhere is still of the repository it was made from.
func TestARepositoryThatStays(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PUMASI_DIR", dir)
	cmd := exec.Command("sh", "-ec", `mkdir work free; cd work; git init -q a; cd a; git -c user.name=a -c user.email=a@b commit -qm x --allow-empty
		git worktree add -q ../../elsewhere; cd ../../free; git init -q b; cd b; git remote add up git@github.com:Acme/b.git; cd ..; git init -q c`)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	ask := func(name string) ([]string, error) { return mayGo(context.Background(), filepath.Join(dir, name)) }
	if h, err := ask("work/a"); h != nil || err != nil {
		t.Errorf("without a file: %v %v", h, err)
	}
	write := func(s string) { _ = os.WriteFile(configFile(), []byte(s), 0o600) }
	write("repos:\n  - {match: [" + dir + "/work], hosts: []}\n  - {match: [github.com/acme], hosts: [box]}\n")
	for _, n := range []string{"work/a", "elsewhere"} {
		if _, err := ask(n); !errors.Is(err, errStays) {
			t.Errorf("%s may go: %v", n, err)
		}
	}
	if h, err := ask("free/b"); err != nil || !slices.Equal(h, []string{"box"}) {
		t.Errorf("%v %v", h, err)
	}
	if h, err := ask("free/c"); h != nil || err != nil {
		t.Errorf("%v %v", h, err)
	}
	for _, bad := range []string{"repos:\n  - {match: [x]}\n", "repos:\n  - {hosts: []}\n", "repo: []\n", "repos:\n  - {match: ['[']  , hosts: []}\n"} {
		write(bad)
		if _, err := ask("free/c"); err == nil {
			t.Errorf("%q let it through", bad)
		}
	}
}

func TestSkillIsRenewed(t *testing.T) {
	t.Setenv("PUMASI_DIR", t.TempDir())
	was := skill
	defer func() { skill = was }()
	a, b := t.TempDir(), t.TempDir()
	skill = "one"
	for _, d := range []string{a, b} {
		if err := runSkill([]string{"install", d}); err != nil {
			t.Fatal(err)
		}
	}
	edited := filepath.Join(b, "pumasi", "SKILL.md")
	_ = os.WriteFile(edited, []byte("mine"), 0o600)
	skill = "two"
	if err := runSkill([]string{"update"}); err != nil {
		t.Fatal(err)
	}
	if x, _ := os.ReadFile(filepath.Join(a, "pumasi", "SKILL.md")); string(x) != "two" {
		t.Errorf("%s", x)
	}
	if x, _ := os.ReadFile(edited); string(x) != "mine" {
		t.Errorf("an edited one was overwritten: %s", x)
	}
	if !strings.HasPrefix(was, "---\nname: pumasi\n") {
		t.Error("the skill has no head")
	}
}
