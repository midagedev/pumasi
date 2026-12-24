//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

// watched is a run someone follows. With --failover it may become another one.
type watched struct {
	mu      sync.Mutex
	now     begun
	left    []begun // on hosts that were given up
	stopped bool    // by the user: not started again
}

func (w *watched) run() begun {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *watched) set(r begun) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = r
}

// stop ends the run, and says that no other is to be started for it.
func (w *watched) stop(ctx context.Context) error {
	w.mu.Lock()
	w.stopped = true
	id := w.now.id
	w.mu.Unlock()
	if id == "" {
		return nil
	}
	return anyRun().Stop(ctx, id)
}

// lookEvery is how often a lost host is looked for.
const lookEvery = 3 * time.Second

// away counts how long a host has been gone while another was there. When
// none is there, it is this machine that lost the network. Counting looks, not
// the clock, leaves out the time this machine slept.
type away struct {
	host string
	gone time.Duration
}

// look is told the hosts and says whether the host has been gone for long enough.
func (a *away) look(hosts []hub.HostInfo, long time.Duration) bool {
	here := func(h hub.HostInfo) bool { return h.Connected }
	i := slices.IndexFunc(hosts, func(h hub.HostInfo) bool { return h.Name == a.host })
	switch {
	case i >= 0 && hosts[i].Connected:
		a.gone = 0
	case slices.ContainsFunc(hosts, here):
		a.gone += lookEvery
	}
	return a.gone >= long
}

var errGivenUp = errors.New("the host is given up")

// watch prints the run's output until it ends. When its host is gone for
// longer than --failover, or went down with the command, the command starts
// again on another one.
func (w *watched) watch(ctx context.Context, o runOpts, t taken, stdout, stderr io.Writer) (int, error) {
	c := anyRun()
	for {
		r := w.run()
		one, giveUp := context.WithCancelCause(ctx)
		if o.failover > 0 {
			go func() {
				tick := time.NewTicker(lookEvery)
				defer tick.Stop()
				for a := (away{host: r.host}); ; {
					select {
					case <-one.Done():
						return
					case <-tick.C:
					}
					var hs []hub.HostInfo
					if ask("GET", "/hosts", &hs) == nil && a.look(hs, o.failover) {
						giveUp(errGivenUp)
						return
					}
				}
			}()
		}
		said := false
		code, err := c.Follow(one, r.id, stdout, stderr, func(err error) {
			if !said {
				fmt.Fprintf(stderr, "pumasi: lost the host (%v); the command goes on there, trying again (later: pumasi attach %s)\n", err, r.id)
			}
			said = true
		})
		gone := errors.Is(context.Cause(one), errGivenUp)
		giveUp(nil)
		w.mu.Lock()
		stopped := w.stopped
		w.mu.Unlock()
		if o.failover == 0 || stopped || ctx.Err() != nil || (!gone && !errors.Is(err, remote.ErrLost)) {
			w.tidy()
			return code, err
		}
		why := "went down with the command"
		if gone {
			why = fmt.Sprintf("has been gone for %s", remote.Took(o.failover))
		}
		fmt.Fprintf(stderr, "pumasi: %s %s; starting the command again elsewhere. What it printed so far does not count\n", r.host, why)
		o.need.Not = append(slices.Clone(o.need.Not), r.host)
		t.giveUp = nil // --wait was for the first start
		o.waitSet = false
		o.orLocal = false // it was begun elsewhere
		next, err := begin(ctx, o, t)
		if err != nil {
			return 0, fmt.Errorf("start it again: %w", err)
		}
		w.mu.Lock()
		w.left = append(w.left, r)
		w.now = next
		stopped = w.stopped
		w.mu.Unlock()
		o.ports.serve(next.id, stderr)
		if stopped {
			_ = c.Stop(ctx, next.id)
		}
	}
}

// tidy ends what still runs on a host that came back meanwhile.
func (w *watched) tidy() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, r := range w.left {
		_ = anyRun().Stop(ctx, r.id)
	}
}
