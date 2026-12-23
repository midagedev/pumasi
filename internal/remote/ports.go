//go:build darwin || linux

package remote

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Runs on one host share its ports, and agents that work on one repository
// start servers with the same number in their configuration. So each run has
// ports of its own: $PUMASI_PORT and the portsEach-1 after it. They are below
// the ones Linux and macOS give out by themselves (32768 and 49152 up).
const (
	portsFrom  = 21000
	portsEach  = 10
	portBlocks = 100
)

// takePorts finds ports no other run has and nothing on this machine uses.
// They are the run's as long as the file is open.
func takePorts(locks string) (int, *os.File, error) {
	for i := range portBlocks {
		first := portsFrom + i*portsEach
		f, w, err := takeLock(filepath.Join(locks, "ports-"+strconv.Itoa(first)))
		if err != nil {
			return 0, nil, err
		}
		if w != "" {
			continue
		}
		if portsFree(first) {
			return first, f, nil
		}
		f.Close()
	}
	return 0, nil, errors.New("no free ports")
}

func portsFree(first int) bool {
	for p := first; p < first+portsEach; p++ {
		if portUsed(syscall.AF_INET, &syscall.SockaddrInet4{Port: p}) || portUsed(syscall.AF_INET6, &syscall.SockaddrInet6{Port: p}) {
			return false
		}
	}
	return true
}

// portUsed binds the port at every address, without SO_REUSEADDR: then one that
// is in use at a single address is refused too. It does not listen, which on
// macOS would make the firewall ask.
func portUsed(family int, at syscall.Sockaddr) bool {
	fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
	if err != nil {
		return false // no IPv6 here
	}
	defer syscall.Close(fd)
	return errors.Is(syscall.Bind(fd, at), syscall.EADDRINUSE)
}
