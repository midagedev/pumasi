package meter

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// unified is what processes hold through CUDA on a machine whose GPU shares
// the machine's memory (a DGX Spark). The kernel counts it to no process and
// no cgroup: 2 GB of cuMemAlloc showed as 84 MB there. The driver knows.
var unified struct {
	sync.Mutex
	once sync.Once
	is   bool
	at   time.Time
	mem  map[int]int64
}

// unifiedMem is asked at most every second.
func unifiedMem() map[int]int64 {
	u := &unified
	u.once.Do(func() {
		// Such a card has no memory of its own to tell.
		u.is = strings.Contains(nvidiaSmi("--query-gpu=memory.total"), "N/A")
	})
	if !u.is {
		return nil
	}
	u.Lock()
	defer u.Unlock()
	if time.Since(u.at) > time.Second {
		u.mem = parseApps(nvidiaSmi("--query-compute-apps=pid,used_memory"))
		u.at = time.Now()
	}
	return u.mem
}

func nvidiaSmi(query string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "nvidia-smi", query, "--format=csv,noheader,nounits").Output()
	return string(out)
}

// parseApps reads "1634802, 2218" lines, in MiB.
func parseApps(s string) map[int]int64 {
	mem := map[int]int64{}
	for _, line := range strings.Split(s, "\n") {
		p, m, _ := strings.Cut(line, ",")
		pid, err := strconv.Atoi(strings.TrimSpace(p))
		n, err2 := strconv.ParseInt(strings.TrimSpace(m), 10, 64)
		if err == nil && err2 == nil {
			mem[pid] += n << 20
		}
	}
	return mem
}
