package remote

// capRun: macOS has no such limits for a group of processes. Memory: The supervisor
// looks twice a second.
func (h *Host) capRun(int64, float64) []string { return nil }
