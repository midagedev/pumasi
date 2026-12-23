package remote

import (
	"cmp"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func newConfiner(h *Host) confiner {
	if h.OpenHome {
		return open("this host was joined with --open-home")
	}
	hm := home()
	if hm == "" {
		return open("this user has no home directory")
	}
	if out, err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").CombinedOutput(); err != nil {
		return open("sandbox-exec does not work here: " + strings.TrimSpace(string(out)))
	}
	private := real(cmp.Or(h.Private, h.Root))
	var c strings.Builder
	for _, d := range cacheDirs(h, hm) {
		c.WriteString(" " + sub(d))
	}
	return confiner{wrap: func(repo, slot, run string, more []string) []string {
		// The last rule that matches decides. The slot's git directory is in the repository's.
		p := "(version 1)(allow default)(deny file-write* " + sub(hm) + ")(allow file-write*" + c.String() + ")" +
			"(deny file-write* " + sub(private) + ")" +
			"(allow file-write* " + sub(real(slot)) + " " + sub(filepath.Join(real(repo), "git")) + " " + sub(real(run)) + ")"
		for _, g := range more { // paths or globs of the host's owner
			for _, m := range append(globbed(g), g) {
				p += "(allow file-write* " + sub(real(m)) + ")"
			}
		}
		return []string{"/usr/bin/sandbox-exec", "-p", p}
	}}
}

func sub(p string) string { return "(subpath " + strconv.Quote(p) + ")" }

// Confined is only used on Linux.
func Confined([]string) error { return errors.New("not used on macOS") }
