package meter

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// KillGroup kills what else is in this process's group, and waits for it to go.
func KillGroup() {
	me := os.Getpid()
	for range 50 {
		left := false
		dirs, _ := os.ReadDir("/proc")
		for _, d := range dirs {
			pid, err := strconv.Atoi(d.Name())
			if err != nil || pid == me {
				continue
			}
			b, err := os.ReadFile("/proc/" + d.Name() + "/stat")
			if err != nil {
				continue
			}
			f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
			if len(f) > 2 && f[0] != "Z" && f[2] == strconv.Itoa(syscall.Getpgrp()) {
				left = true
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if !left {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Load is the one-minute load average.
func Load() float64 {
	b, _ := os.ReadFile("/proc/loadavg")
	f, _, _ := strings.Cut(string(b), " ")
	v, _ := strconv.ParseFloat(f, 64)
	return v
}
