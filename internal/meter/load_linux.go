package meter

import (
	"os"
	"strconv"
	"strings"
)

// Load is the one-minute load average.
func Load() float64 {
	b, _ := os.ReadFile("/proc/loadavg")
	f, _, _ := strings.Cut(string(b), " ")
	v, _ := strconv.ParseFloat(f, 64)
	return v
}
