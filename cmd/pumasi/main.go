//go:build darwin || linux

// pumasi runs commands on the machines you already have, in the working tree
// as it is. One binary: `pumasi up` is the hub on the machine you work at,
// `pumasi agent` the other side on every host, `pumasi run` what you type.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"

	"github.com/midagedev/pumasi/internal/remote"
)

const usage = `pumasi lets your coding agents, and you, share the machines you own. It runs a
command on whichever has room, in this working tree as it is: uncommitted
changes and new files included.

  pumasi run [flags] -- <command>
                 run it, print its output, end with its exit code
      --os linux|macos     only there        --host NAME   only that host
      --arch amd64|arm64   only there        --tool NAME   only where this program is
      --each host|os|arch  once on each, at the same time
      --shards N           N times at once over the hosts; $PUMASI_SHARD is 1 to N
      --with PATH          also send a file .gitignore names (.env)
      --get PATH           bring back a file or glob when it ends (Cargo.lock, 'coverage/*')
      --env NAME[=VALUE]   set a variable    --cpus N      instead of what was learned
      --mem 6G             keep this much memory for it, and end it when it uses more
      --use gpu            hold a resource of the host while it runs
      --exclusive          alone on the host (a benchmark); says how quiet it was
      --first 'CMD'        run CMD before it in the same checkout, without --use
                           and --exclusive: build without the card, then run with it
      --priority high|low  its place in the line
      --as "make gate"     what to call it, when a wrapper hides the command
      --failover 2m        its host is gone this long: start it again on another
      --forward 5173       this port here leads to the command's $PUMASI_PORT
      --wait 5m            give up after waiting this long for room
      --or-local           no room now (or no hub): run it here instead
      -d                   print the run's id and return; it goes on there

  pumasi runs    what runs and ran, where and how it ended (--json)
  pumasi logs ID     its output so far (--tail N)
  pumasi attach ID   its output from the start, until it ends; ends with its exit code
  pumasi get ID      bring back its --get files
  pumasi forward ID [PORT]   a port here that leads to its $PUMASI_PORT
  pumasi stop ID     end it

  pumasi hosts   the machines, what is free there and why one takes nothing (--json)
  pumasi hosts rm NAME
  pumasi invite  print the line that joins a machine
  pumasi up      the hub: serves run, and the hosts that dial in, until Ctrl-C
  pumasi service install|remove    keep up running
  pumasi skill [install [DIR] | update]    the instructions for a coding agent

  pumasi version

On a machine that joined:
  pumasi doctor  check the way to the hub and what commands need
  pumasi leave   take it out and remove everything pumasi put there

Which repositories may go to which hosts, or nowhere: ~/.local/share/pumasi/config.yaml
A repository can keep its own flags in .pumasi.yaml: os, arch, tools, with, get,
env, and rules that add flags to matching commands. A host says in host.yaml what it
has (gpu) and which locks to respect. Both: docs/hosts.md
pumasi's own failures end with 125, a --wait that was over before the command began with 75.
`

// version is set by the Makefile.
var version = "source"

func main() {
	remote.Inner(os.Args[1:]) // a host starting a command
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"run": runRun, "runs": runRuns, "logs": runLogs, "attach": runAttach, "get": runGet, "stop": runStop, "forward": runForward,
		"hosts": runHosts, "invite": runInvite, "up": runUp, "service": runService, "skill": runSkill,
		"join": runJoin, "agent": runAgent, "doctor": runDoctor, "leave": runLeave,
	}
	switch cmd := os.Args[1]; cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
	case "version", "-v", "--version":
		fmt.Printf("pumasi %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	default:
		f := cmds[cmd]
		if f == nil {
			fmt.Fprintf(os.Stderr, "pumasi: unknown command %q\n\n%s", cmd, usage)
			os.Exit(2)
		}
		err := f(os.Args[2:])
		var code exitCode
		switch {
		case err == nil, errors.Is(err, flag.ErrHelp):
		case errors.As(err, &code):
			os.Exit(int(code))
		default:
			fmt.Fprintln(os.Stderr, "pumasi:", remote.Plain(err.Error()))
			if errors.Is(err, errNoRoom) {
				os.Exit(remote.ExitWaited)
			}
			if cmd == "run" || cmd == "attach" {
				os.Exit(runFailed)
			}
			os.Exit(1)
		}
	}
}

// exitCode is a command's own exit code, to be passed on without a word.
type exitCode int

func (c exitCode) Error() string { return fmt.Sprintf("exit code %d", int(c)) }

// runFailed is the exit code of `pumasi run` when pumasi itself failed, so
// that it is not taken for the command's.
const runFailed = 125
