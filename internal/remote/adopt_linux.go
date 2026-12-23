package remote

import "golang.org/x/sys/unix"

// adopt: what the command detaches (setsid) comes to this process when its
// parent ends, not to init, and so is found and ended with the run.
func adopt() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }
