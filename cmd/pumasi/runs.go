//go:build darwin || linux

package main

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) }

func runRuns(args []string) error {
	fs := flag.NewFlagSet("pumasi runs", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "for programs")
	n := fs.Int("n", 20, "how many of the newest")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var rs []hub.RunInfo
	if err := ask("GET", "/runs", &rs); err != nil {
		return err
	}
	rs = rs[max(0, len(rs)-*n):]
	if *asJSON {
		return printJSON(rs)
	}
	var ws []hub.Waiting
	if err := ask("GET", "/waiting", &ws); err != nil {
		return err
	}
	for i, w := range ws {
		fmt.Printf("waiting %d for %s: %s\n  %s\n", i+1, remote.Took(time.Since(w.Since)), w.Need.Key, w.Why)
	}
	if len(rs) == 0 {
		fmt.Println("nothing has run yet")
		return nil
	}
	var notes []string
	w := table()
	fmt.Fprintln(w, "ID\tHOST\tTREE\tSTATE\tTOOK\tCORES\tMEMORY\tCOMMAND")
	for _, r := range rs {
		end, state, cores := time.Now(), "running", r.CPUNow
		if r.EndedAt != nil {
			end, state = *r.EndedAt, "killed"
			if r.Exit != nil {
				state = fmt.Sprintf("exit %d", *r.Exit)
			}
			if s := r.BusySec; s > 0 {
				cores = r.CPUSec / s
			}
		}
		if r.EndedAt == nil {
			switch r.Phase {
			case remote.PhaseFirst:
				state = "first command"
			case remote.PhaseWaiting:
				state = "waiting"
				notes = append(notes, r.ID+" waits: "+r.Why)
			default:
				if strings.HasPrefix(r.Why, "paused") {
					state = "paused"
					notes = append(notes, r.ID+" "+r.Why)
				} else if r.UsualSec >= 1 {
					state = "running, usually " + remote.Took(time.Duration(r.UsualSec*float64(time.Second)))
				}
			}
		}
		if r.OverMem {
			state += ", over its memory limit"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%.1f\t%s\t%s\n", r.ID, r.Host, filepath.Join(r.Name, r.Dir), state, remote.Took(end.Sub(r.StartedAt)), cores, hub.GB(r.MemPeak), hub.Short(r.Shown(), 60))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Println(n)
	}
	return nil
}

// runID parses the flags of a command that takes one id, before or after it.
func runID(fs *flag.FlagSet, args []string) (string, error) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(args[1:len(args):len(args)], args[0])
	}
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() != 1 {
		return "", fmt.Errorf("usage: %s ID (`pumasi runs` lists them)", fs.Name())
	}
	return fs.Arg(0), nil
}

func runLogs(args []string) error {
	fs := flag.NewFlagSet("pumasi logs", flag.ContinueOnError)
	tail := fs.Int("tail", 0, "only the last lines of stdout and of stderr")
	id, err := runID(fs, args)
	if err != nil {
		return err
	}
	var stdout, stderr io.Writer = os.Stdout, os.Stderr
	var o, e bytes.Buffer
	if *tail > 0 {
		stdout, stderr = &o, &e
	}
	code, ended, err := anyRun().Output(context.Background(), id, stdout, stderr)
	if err != nil && !errors.Is(err, remote.ErrLost) {
		return err
	}
	if *tail > 0 {
		_, _ = os.Stdout.WriteString(lastLines(o.String(), *tail))
		_, _ = os.Stderr.WriteString(lastLines(e.String(), *tail))
	}
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "pumasi:", err)
	case ended:
		fmt.Fprintf(os.Stderr, "pumasi: it ended with %d\n", code)
	default:
		fmt.Fprintln(os.Stderr, "pumasi: it is still running")
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines[max(0, len(lines)-n):], "")
}

func runAttach(args []string) error {
	id, err := runID(flag.NewFlagSet("pumasi attach", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig // only looking: the command goes on
		os.Exit(130)
	}()
	return follow(context.Background(), id, make(chan os.Signal), "", false)
}

func runGet(args []string) error {
	fs := flag.NewFlagSet("pumasi get", flag.ContinueOnError)
	into := fs.String("into", "", "directory to write to (default: the top of this working tree)")
	id, err := runID(fs, args)
	if err != nil {
		return err
	}
	if *into == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		if *into, _, err = remote.Top(context.Background(), wd); err != nil {
			return err
		}
	}
	return bring(context.Background(), anyRun(), id, *into)
}

func runStop(args []string) error {
	id, err := runID(flag.NewFlagSet("pumasi stop", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	return anyRun().Stop(context.Background(), id)
}

func runHosts(args []string) error {
	if len(args) == 2 && args[0] == "rm" {
		return ask("DELETE", "/hosts/"+url.PathEscape(args[1]), &struct{}{})
	}
	fs := flag.NewFlagSet("pumasi hosts", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "for programs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var hs []hub.HostInfo
	if err := ask("GET", "/hosts", &hs); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(hs)
	}
	if len(hs) == 0 {
		fmt.Println("no host has joined; `pumasi invite` prints the line to run on one")
		return nil
	}
	w := table()
	fmt.Fprintln(w, "HOST\tKIND\tOS\tCORES\tFREE MEMORY\tFREE DISK\tCHECKOUTS\tRUNNING\tTAKES WORK")
	var notes []string
	for _, h := range hs {
		s := h.State
		if s == nil {
			s = &remote.State{}
		}
		running, slots, bytes := 0, 0, int64(0)
		for _, r := range s.Runs {
			if r.EndedAt == nil {
				running++
			}
		}
		for _, ss := range s.Slots {
			for _, x := range ss {
				slots++
				bytes += x.Bytes
			}
		}
		free := s.Mem - s.OthersMem
		for _, r := range s.Runs {
			free -= r.MemNow
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%g\t%s of %s\t%s\t%d, %s\t%d\t%s\n", h.Name, h.Kind, cmp.Or(s.OS, "?"), s.CPUs, hub.GB(free), hub.GB(s.Mem), hub.GB(s.DiskFree),
			slots, hub.GB(bytes), running, cmp.Or(h.Why, "yes"))
		if h.Note != "" {
			notes = append(notes, h.Name+" "+h.Note)
		}
		for _, name := range slices.Sorted(maps.Keys(s.Resources)) {
			r := s.Resources[name]
			notes = append(notes, fmt.Sprintf("%s has %s (%d): %s", h.Name, name, r.Count, cmp.Or(r.Busy, "free")))
		}
		if s.OpenHome != "" {
			notes = append(notes, h.Name+": commands can write anywhere in the user's home: "+s.OpenHome)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Println("note:", n)
	}
	return nil
}

//go:embed SKILL.md
var skill string

// runSkill prints the skill, or puts it where Claude Code finds it.
func runSkill(args []string) error {
	if len(args) == 0 {
		fmt.Print(skill)
		return nil
	}
	if args[0] != "install" || len(args) > 2 {
		return errors.New("usage: pumasi skill [install [DIR]]")
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".claude", "skills")
	if len(args) == 2 {
		dir = args[1]
	}
	p := filepath.Join(dir, "pumasi", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(skill), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", p)
	return nil
}
