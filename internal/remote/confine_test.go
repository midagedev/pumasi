//go:build darwin || linux

package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "confined" { // the host starts itself as this
		fmt.Fprintln(os.Stderr, Confined(os.Args[2:]))
		os.Exit(125)
	}
	os.Exit(m.Run())
}

// A made-up home stands in for the user's: the command may write to its
// checkout, the caches and temporary directories, not to anything else there.
func TestCommandsCannotWriteInTheHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", t.TempDir())
	dir := repo(t)
	h := &Host{Root: filepath.Join(home, ".local/share/pumasi/agent/work"), Private: filepath.Join(home, ".local/share/pumasi"), Slots: 1}
	if err := os.MkdirAll(h.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"doc", ".local/share/pumasi/agent/join.json"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := rigFor(t, h)
	if why := h.State().OpenHome; h.confine.why != "" {
		t.Skip("no confinement on this machine: ", h.confine.why, why)
	}
	_, code, out := r.run(dir, `
rm -f ~/doc 2>/dev/null; rm -rf ~/.local/share/pumasi/agent/join.json 2>/dev/null; (echo x >~/new) 2>/dev/null
[ -e ~/doc ] && [ -e ~/.local/share/pumasi/agent/join.json ] && [ ! -e ~/new ] || echo "home was written"
mkdir -p ~/.cache/tool && echo x >~/.cache/tool/f || echo "cache refused"
echo x >made && mkdir out && echo x >out/y || echo "checkout refused"
t=$(mktemp) && echo x >"$t" && rm "$t" || echo "tmp refused"
git status --short || echo "git refused"
git add made || echo "git add refused"
(echo x >../../runs/planted) 2>/dev/null && echo "runs were written"
exit 0`)
	if code != 0 || out != "?? made\n" {
		t.Errorf("code %d:\n%s", code, out)
	}
}
