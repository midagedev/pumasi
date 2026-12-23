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

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/join"
)

const defaultListen = ":7411"

func hubDir() string { return filepath.Join(baseDir(), "hub") }

// hubSocket is where the command line finds the hub. Only this user can open it.
func hubSocket() string { return filepath.Join(hubDir(), "sock") }

// listenFile keeps the address the hub was last started with, for invites.
func listenFile() string { return filepath.Join(hubDir(), "listen") }

func runUp(args []string) error {
	fs := flag.NewFlagSet("pumasi up", flag.ContinueOnError)
	listen := fs.String("listen", defaultListen, "address the hosts dial")
	verbose := fs.Bool("v", false, "verbose log")
	if err := fs.Parse(args); err != nil {
		return err
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "pumasi-*-*")); len(m) == 0 {
		return fmt.Errorf("no host builds next to %s: hosts fetch pumasi-<os>-<arch> from there; run `make` in the source tree and use dist/pumasi", exe)
	}
	h, err := hub.New(hubDir(), filepath.Dir(exe), log)
	if err != nil {
		return err
	}
	// The socket first: it tells whether another hub runs.
	if c, err := net.Dial("unix", hubSocket()); err == nil {
		c.Close()
		return errors.New("another pumasi up is running")
	}
	_ = os.Remove(hubSocket()) // of one that was killed
	mask := syscall.Umask(0o077)
	ln, err := net.Listen("unix", hubSocket())
	syscall.Umask(mask)
	if err != nil {
		return err
	}
	defer ln.Close()
	addr, err := h.Listen(*listen)
	if err != nil {
		return fmt.Errorf("%w (--listen takes another address or port)", err)
	}
	if err := os.WriteFile(listenFile(), []byte(addr), 0o600); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	srv := &http.Server{Handler: h.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	go h.Run(ctx)
	log.Info("up; hosts dial "+addr+" (`pumasi invite` prints the line that joins one)", "hosts", len(h.Hosts()))
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runInvite(args []string) error {
	fs := flag.NewFlagSet("pumasi invite", flag.ContinueOnError)
	uses := fs.Int("uses", join.InviteUses, "how many machines may join with this line")
	ttl := fs.Duration("ttl", join.InviteTTL, "how long the line works")
	name := fs.String("name", "", "the name it joins under; a machine that had the name before is replaced (one that was reinstalled)")
	addr := fs.String("address", "", "host:port the machine reaches this hub at (default: this machine's address on its main network)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(listenFile())
	if err != nil {
		return errors.New("start the hub first: `pumasi up`, or `pumasi service install`")
	}
	id, err := join.LoadIdentity(hubDir())
	if err != nil {
		return err
	}
	token, err := join.NewToken(hubDir(), *name, *uses, *ttl)
	if err != nil {
		return err
	}
	addrs := []string{*addr}
	if *addr == "" {
		addrs = join.Advertised(string(b))
	}
	fmt.Print(inviteText(id.Pin, addrs[0], token, *name, *uses, *ttl))
	if len(addrs) > 1 {
		fmt.Printf("\nThis machine also has %s; --address picks the one that machine can reach.\n", strings.Join(addrs[1:], ", "))
	}
	return nil
}

func inviteText(pin, addr, token, name string, uses int, ttl time.Duration) string {
	hosts := "one machine"
	if uses > 1 {
		hosts = fmt.Sprintf("%d machines", uses)
	}
	flags := ""
	if name != "" {
		flags = " --name " + name
	}
	return fmt.Sprintf(`Run this in a shell on the machine that should join (Linux, macOS, WSL). It works for %[4]s, until %[5]s.

  curl -fsSk --pinnedpubkey '%[1]s' https://%[2]s/join.sh | PUMASI_TOKEN=%[3]s sh -s --%[6]s

curl's -k is safe here: --pinnedpubkey accepts only this hub's key.
Commands will run there as the user who runs the line, with the PATH of that shell.
It lends what is free; --cpus N, --mem 6G and --disk 50G cap that. A Mac, and a Linux machine with a
screen session, join as a desktop (used last, and not while someone is at it); --server says otherwise.
`, pin, addr, token, hosts, time.Now().Add(ttl).Format("15:04"), flags)
}

func runService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pumasi service install [-listen :7411] | remove")
	}
	fs := flag.NewFlagSet("pumasi service", flag.ContinueOnError)
	listen := fs.String("listen", defaultListen, "address the hosts dial")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "install":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(hubDir(), 0o700); err != nil {
			return err
		}
		how, err := keepHub(exe, *listen, filepath.Join(hubDir(), "up.log"))
		if err != nil {
			return err
		}
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if c, err := net.Dial("unix", hubSocket()); err == nil {
				c.Close()
				fmt.Println("the hub is up, kept by " + how)
				return nil
			}
		}
		return fmt.Errorf("installed as %s, but the hub does not answer", how)
	case "remove":
		if err := dropHub(); err != nil {
			return err
		}
		fmt.Println("removed; the hub is stopped. Commands that run on hosts go on, and hosts dial again when it is back.")
		return nil
	}
	return fmt.Errorf("unknown: pumasi service %s", args[0])
}
