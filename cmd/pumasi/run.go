//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/midagedev/pumasi/internal/remote"
)

// runFailed is the exit code of `pumasi run` when pumasi itself failed, so
// that it is not taken for the command's.
const runFailed = 125

func runDir() string {
	if d := os.Getenv("PUMASI_RUN_DIR"); d != "" {
		return d
	}
	return filepath.Join(cacheDir(), "pumasi", "run")
}

// runLend serves `pumasi run` on a unix socket only this user can open. It
// stands in for a joined host while run is being tried out on one machine.
func runLend(args []string) error {
	fs := flag.NewFlagSet("pumasi lend", flag.ContinueOnError)
	slots := fs.Int("slots", 2, "checkouts kept of one repository, and so its runs at once")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := filepath.Join(runDir(), "host")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	sock := filepath.Join(dir, "sock")
	if c, err := net.Dial("unix", sock); err == nil {
		c.Close()
		return fmt.Errorf("another pumasi lend serves %s", sock)
	}
	_ = os.Remove(sock) // of one that was killed
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	h := &remote.Host{Root: dir, Slots: *slots, Log: slog.New(slog.NewTextHandler(os.Stdout, nil))}
	srv := &http.Server{Handler: h.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	fmt.Println("lending this machine to `pumasi run` on it; Ctrl-C to stop (runs go on)")
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

type envFlag map[string]string

func (e envFlag) String() string { return "" }
func (e envFlag) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok {
		if v, ok = os.LookupEnv(k); !ok {
			return fmt.Errorf("%s is not set here", k)
		}
	}
	e[k] = v
	return nil
}

// runRun is `pumasi run -- <command>`. It exits with the command's exit code.
func runRun(args []string) error {
	fs := flag.NewFlagSet("pumasi run", flag.ContinueOnError)
	env := envFlag{}
	fs.Var(env, "env", "NAME or NAME=VALUE to set for the command (repeatable)")
	attach := fs.String("attach", "", "follow a run started before, from its beginning, instead of starting one")
	verbose := fs.Bool("v", false, "say how long each step took")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		os.Exit(runFailed)
	}
	code, err := runRemote(*attach, fs.Args(), env, *verbose)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pumasi:", err)
		code = runFailed
	}
	os.Exit(code)
	return nil
}

func runRemote(id string, argv []string, env map[string]string, verbose bool) (int, error) {
	if id == "" && len(argv) == 0 {
		return 0, errors.New("what to run? pumasi run -- <command>")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	sock := filepath.Join(runDir(), "host", "sock")
	c := &remote.Client{Base: "http://host", HTTP: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}}}}

	if id == "" {
		// Until the command runs, Ctrl-C only has this side to stop.
		started := make(chan struct{})
		go func() {
			select {
			case <-sig:
				cancel()
			case <-started:
			}
		}()
		var err error
		id, err = begin(ctx, c, argv, env, verbose)
		close(started)
		if err != nil {
			return 0, err
		}
	}
	go func() {
		<-sig
		fmt.Fprintln(os.Stderr, "pumasi: stopping the command (again: leave it to the host and quit)")
		go func() {
			if err := c.Cancel(ctx, id); err != nil {
				fmt.Fprintln(os.Stderr, "pumasi: the host was not told:", err)
			}
		}()
		<-sig
		fmt.Fprintf(os.Stderr, "pumasi: to see it again: pumasi run --attach %s\n", id)
		os.Exit(130)
	}()
	said := false
	return c.Follow(ctx, id, os.Stdout, os.Stderr, func(err error) {
		if !said {
			fmt.Fprintf(os.Stderr, "pumasi: lost the host (%v); the command goes on there, trying again (later: pumasi run --attach %s)\n", err, id)
		}
		said = true
	})
}

func begin(ctx context.Context, c *remote.Client, argv []string, env map[string]string, verbose bool) (string, error) {
	t0 := time.Now()
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(runDir(), 0o700); err != nil {
		return "", err
	}
	s, err := remote.Take(ctx, wd, runDir())
	if err != nil {
		return "", err
	}
	t1 := time.Now()
	n, err := c.Send(ctx, s)
	if err != nil {
		return "", err
	}
	t2 := time.Now()
	st, err := c.Start(ctx, remote.StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Dir: s.Dir, Argv: argv, Env: env})
	if err != nil {
		return "", err
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "pumasi: %s  snapshot %dms  send %dms (%.1f KB)  checkout %dms (slot %d, %s)  total %dms\n", st.ID,
			t1.Sub(t0).Milliseconds(), t2.Sub(t1).Milliseconds(), float64(n)/1024, st.CheckoutMs, st.Slot, st.From, time.Since(t0).Milliseconds())
	}
	return st.ID, nil
}
