//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"

	"github.com/midagedev/pumasi/internal/remote"
)

// forwards are ports of this machine that lead to those of a run: the first to
// $PUMASI_PORT, the second to the one after it.
type forwards struct {
	ls []net.Listener
	id atomic.Value // the run's, once there is one
}

// openPorts takes them, before anything is started: one that is in use must not cost a run.
func openPorts(ports []string) (*forwards, error) {
	f := &forwards{}
	if len(ports) > 10 {
		return nil, errors.New("a command has ten ports")
	}
	for _, p := range ports {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			f.close()
			return nil, fmt.Errorf("port %q: a number, 0 for any that is free", p)
		}
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.FormatUint(n, 10)))
		if err != nil {
			f.close()
			return nil, err
		}
		f.ls = append(f.ls, l)
	}
	return f, nil
}

func (f *forwards) close() {
	for _, l := range f.ls {
		l.Close()
	}
}

// serve leads them to the run from now on. Called again they lead to another.
func (f *forwards) serve(id string, say io.Writer) {
	if f == nil || len(f.ls) == 0 {
		return
	}
	first := f.id.Swap(id) == nil
	if !first {
		return
	}
	for n, l := range f.ls {
		name := "$PUMASI_PORT"
		if n > 0 {
			name = fmt.Sprintf("$PUMASI_PORT+%d", n)
		}
		fmt.Fprintf(say, "pumasi: http://%s is the command's %s\n", l.Addr(), name)
		go func() {
			for {
				here, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					there, err := anyRun().Port(context.Background(), f.id.Load().(string), n)
					if err != nil {
						fmt.Fprintf(say, "pumasi: port %s: %v\n", l.Addr(), err)
						here.Close()
						return
					}
					remote.Join(here, there)
				}()
			}
		}()
	}
}

// runForward is for a command that already runs.
func runForward(args []string) error {
	fs := flag.NewFlagSet("pumasi forward", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: pumasi forward ID [PORT...]  (ports here; the first leads to the command's $PUMASI_PORT, the second to the next)")
	}
	id, ports := fs.Arg(0), fs.Args()[1:]
	if len(ports) == 0 {
		ports = []string{"0"}
	}
	f, err := openPorts(ports)
	if err != nil {
		return err
	}
	defer f.close()
	f.serve(id, os.Stderr)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	_, err = anyRun().Follow(ctx, id, io.Discard, io.Discard, func(error) {})
	switch {
	case ctx.Err() != nil:
		return nil
	case err != nil && !errors.Is(err, remote.ErrLost):
		return err
	}
	fmt.Fprintln(os.Stderr, "pumasi: the command has ended")
	return nil
}
