package remote

// capMem: macOS has no memory limit for a group of processes. The supervisor
// looks twice a second.
func (h *Host) capMem(int64) []string { return nil }
