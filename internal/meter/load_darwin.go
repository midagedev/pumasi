package meter

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// Load is the one-minute load average.
func Load() float64 {
	b, err := unix.SysctlRaw("vm.loadavg") // struct loadavg: three uint32, then a long to divide by
	if err != nil || len(b) < 24 {
		return 0
	}
	return float64(binary.LittleEndian.Uint32(b)) / float64(binary.LittleEndian.Uint64(b[16:]))
}
