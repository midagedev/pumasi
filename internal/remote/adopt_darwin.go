package remote

import "errors"

// adopt: macOS has no such thing. What leaves the session there outlives the
// run, and orphans go to launchd, which reaps them.
func adopt() {}

func reaped() []string { return nil }

func reap([]string) (int, error) { return 0, errors.New("reap: not needed here") }
