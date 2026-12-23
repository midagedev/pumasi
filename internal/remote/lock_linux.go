package remote

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// lockHolder names who has a flock on f, as far as /proc/locks tells.
func lockHolder(f *os.File) string {
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	b, err := os.ReadFile("/proc/locks")
	if err != nil || !ok {
		return ""
	}
	var who []string
	for _, line := range strings.Split(string(b), "\n") {
		// "1: FLOCK  ADVISORY  WRITE 1234 08:02:5678 0 EOF"; a waiter has "->" after the number.
		w := strings.Fields(line)
		if len(w) < 6 || w[1] != "FLOCK" || !strings.HasSuffix(w[5], ":"+strconv.FormatUint(st.Ino, 10)) {
			continue
		}
		name := "pid " + w[4]
		if c, err := os.ReadFile("/proc/" + w[4] + "/cmdline"); err == nil && len(c) > 0 {
			t := strings.TrimSpace(strings.ReplaceAll(string(c), "\x00", " "))
			if len(t) > 60 {
				t = strings.ToValidUTF8(t[:57], "") + "..."
			}
			name += fmt.Sprintf(" (%s)", t)
		}
		who = append(who, name)
	}
	return strings.Join(who, " and ")
}

func maxRSS(ru *syscall.Rusage) int64 { return int64(ru.Maxrss) << 10 }
