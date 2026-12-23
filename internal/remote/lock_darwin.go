package remote

import (
	"os"
	"syscall"
)

// lockHolder: macOS does not say.
func lockHolder(*os.File) string { return "" }

func maxRSS(ru *syscall.Rusage) int64 { return ru.Maxrss }
