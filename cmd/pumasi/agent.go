//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/midagedev/pumasi/internal/join"
	"github.com/midagedev/pumasi/internal/remote"
)

// runAgent is the host side: the process `pumasi join` leaves running. It
// listens nowhere; it dials the hub the host joined and serves the host API
// over that connection.
func runAgent(args []string) error {
	fs := flag.NewFlagSet("pumasi agent", flag.ContinueOnError)
	fs.Bool("join", true, "marks the process in ps; there is no other way")
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	p := paths()
	hc, err := join.LoadHostConfig(p.conf)
	if errors.Is(err, os.ErrNotExist) {
		// Not a failure: whatever keeps the agent running would start it again
		// for ever on a host that has left.
		log.Warn("this host has not joined a hub (`pumasi invite` there prints the line to run here); nothing to do", "missing", p.conf)
		return nil
	}
	if err != nil {
		return fmt.Errorf("this host's membership is unreadable (`pumasi leave`, then the invite line again): %w", err)
	}
	exe, _ := os.Executable()
	work := workDir(p, hc)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	h := &remote.Host{Root: work, Slots: max(1, hc.Slots), Settle: 10 * time.Minute, DiskCap: hc.Disk, Path: hc.Path, Env: hc.Env, Private: baseDir(),
		Nice: hc.Kind == "desktop", OpenHome: hc.OpenHome, Conf: p.rules, Log: log}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go h.Loop(ctx)
	return serveJoined(ctx, hc, h.Handler(), exe, join.FileVersion(exe), log)
}

// leftAfter is how often an agent looks whether its host has left under it.
const leftAfter = 10 * time.Second

// serveJoined keeps this host connected to its hub. It returns nil only after
// the host left: any other end makes the service start the agent again.
func serveJoined(ctx context.Context, hc join.HostConfig, api http.Handler, exe, version string, log *slog.Logger) error {
	p := paths()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := &join.Watchdog{Log: log}
	go watch.Run(ctx)
	var left atomic.Bool
	h := &join.Host{Config: hc, Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Handler: api, Log: log, Watch: watch,
		State: func(connected bool, why string) {
			if left.Load() {
				return
			}
			b, _ := json.Marshal(linkState{Connected: connected, At: time.Now(), Why: why})
			_ = os.WriteFile(p.state, b, 0o600)
		},
		Upgrade: func(ctx context.Context, want string) (string, error) {
			return version, switchBuild(ctx, hc, exe, want)
		}}
	// `pumasi leave` may not reach this process (one started by hand). The
	// host's membership is gone then, and so is it.
	go func() {
		t := time.NewTicker(leftAfter)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if _, err := os.Stat(p.conf); errors.Is(err, os.ErrNotExist) {
				left.Store(true)
				log.Warn("this host has left (its join.json is gone); the agent ends", "missing", p.conf)
				cancel()
				return
			}
		}
	}()
	h.Run(ctx)
	if left.Load() {
		return nil
	}
	return errors.New("agent stopped")
}

// switchBuild replaces this binary with the hub's build and runs it in place of
// this process. Runs keep going: their records are on disk. It returns only on failure.
func switchBuild(ctx context.Context, hc join.HostConfig, exe, want string) error {
	tmp := exe + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	err = hc.Download(ctx, runtime.GOOS, runtime.GOARCH, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && join.FileVersion(tmp) != want {
		err = errors.New("the download does not match the build the hub named")
	}
	if err == nil {
		err = replaceSelf(exe, tmp)
	}
	_ = os.Remove(tmp)
	return err
}
