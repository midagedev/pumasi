package remote

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// On Linux it is Landlock: nothing to install, no privilege needed. It only
// knows what to allow, so what is allowed is everything beside the way from /
// to the home, and then the places in the home.

func newConfiner(h *Host) confiner {
	if h.OpenHome {
		return open("this host was joined with --open-home")
	}
	hm := home()
	if hm == "" || hm == "/" {
		return open("this user has no home directory of its own")
	}
	if v := landlockVersion(); v < 2 {
		return open("its kernel has no Landlock, or one before Linux 5.19")
	}
	exe, err := os.Executable()
	if err != nil {
		return open(err.Error())
	}
	private := real(cmp.Or(h.Private, h.Root))
	args := []string{exe, "confined", hm, private}
	for _, d := range caches {
		p := filepath.Join(hm, d.dir)
		if d.dir == ".cache" || (d.tool != "" && onPath(h.Path, d.tool)) {
			_ = os.MkdirAll(p, 0o755) // only what is there can be allowed
		}
	}
	args = append(args, cacheDirs(h, hm)...)
	// Firefox makes this directory at every start, whatever profile it is given,
	// and when it cannot, it hangs without a word. That it is there is enough:
	// the profiles of the user stay closed to commands.
	_ = os.MkdirAll(filepath.Join(hm, ".config", "mozilla", "firefox"), 0o700)
	return confiner{wrap: func(repo, slot, run string, more []string) []string {
		a := append(slices.Clone(args), "--own", real(slot), filepath.Join(real(repo), "git"), real(run))
		for _, g := range more {
			for _, m := range globbed(g) { // Landlock can only allow what is there
				a = append(a, real(m))
			}
		}
		return append(a, "--")
	}}
}

func onPath(path, tool string) bool {
	for _, d := range filepath.SplitList(path) {
		if fi, err := os.Stat(filepath.Join(d, tool)); err == nil && fi.Mode()&0o111 != 0 {
			return true
		}
	}
	return false
}

func landlockVersion() int {
	v, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(v)
}

// Confined is `pumasi confined HOME PRIVATE CACHE... --own DIR... -- COMMAND`:
// it gives up writing anywhere else in HOME, and in PRIVATE altogether, and
// becomes the command.
func Confined(args []string) error {
	own, end := slices.Index(args, "--own"), slices.Index(args, "--")
	if own < 2 || end < own || end+1 >= len(args) {
		return errors.New("confined: bad arguments")
	}
	hm, private, argv := args[0], args[1], args[end+1:]
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	const files = unix.LANDLOCK_ACCESS_FS_WRITE_FILE
	all := uint64(files | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER)
	onFile := uint64(files)
	if landlockVersion() >= 3 {
		all |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
		onFile |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	// The restriction is this thread's, and so must the exec be.
	runtime.LockOSThread()
	attr := unix.LandlockRulesetAttr{Handled_access_fs: all}
	// Only the first field: kernels before 6.7 know no other.
	rs, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), 8, 0)
	if errno != 0 {
		return fmt.Errorf("landlock: %w", errno)
	}
	allow := func(p string) error {
		fd, err := unix.Open(p, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil // gone, or not this user's to open: nothing is lost by not allowing it
		}
		defer unix.Close(fd)
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		rule := unix.LandlockPathBeneathAttr{Allowed_access: all, Parent_fd: int32(fd)}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			rule.Allowed_access = onFile
		}
		if _, _, errno := syscall.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, rs, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("landlock: %s: %w", p, errno)
		}
		return nil
	}
	// beside allows p, but of a directory that holds one of not only the rest.
	var beside func(p string, not ...string) error
	beside = func(p string, not ...string) error {
		if slices.Contains(not, p) {
			return nil
		}
		if !slices.ContainsFunc(not, func(n string) bool { return strings.HasPrefix(n, strings.TrimSuffix(p, "/")+"/") }) {
			return allow(p)
		}
		es, err := os.ReadDir(p)
		if err != nil {
			return nil
		}
		for _, e := range es {
			c := filepath.Join(p, e.Name())
			if e.Type()&os.ModeSymlink != 0 {
				// Where it leads is allowed under its own name, or is in the home.
				continue
			}
			if err := beside(c, not...); err != nil {
				return err
			}
		}
		return nil
	}
	err = beside("/", hm, private)
	for _, c := range args[2:own] {
		// A cache may be a link to another disk; one into the home itself is no cache.
		if r := real(c); r != hm && !strings.HasPrefix(hm, r+"/") {
			err = errors.Join(err, beside(r, private))
		}
	}
	for _, d := range args[own+1 : end] {
		err = errors.Join(err, allow(d))
	}
	if err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rs, 0, 0); errno != 0 {
		return fmt.Errorf("landlock: %w", errno)
	}
	_ = unix.Close(int(rs))
	return syscall.Exec(bin, argv, os.Environ())
}
