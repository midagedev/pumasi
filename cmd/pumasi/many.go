//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

func (o runOpts) checkMany() error {
	switch {
	case o.each == "" && o.shards == 0:
		return nil
	case o.each != "" && o.shards != 0:
		return errors.New("--each or --shards, not both")
	case o.each != "" && !slices.Contains([]string{"host", "os", "arch"}, o.each):
		return fmt.Errorf("--each %s: host, os or arch", o.each)
	case o.shards < 0 || o.shards > 64:
		return errors.New("--shards: 1 to 64")
	case o.each != "" && o.need.Host != "":
		return errors.New("--each and --host do not go together")
	case o.orLocal:
		return errors.New("--or-local does not go with --each or --shards")
	}
	return nil
}

// one is one of several commands started together.
type one struct {
	name string // before each line of its output
	o    runOpts
	r    begun
	dir  string // for its files
	err  error
	took time.Duration
}

// targets are the commands --each or --shards stand for.
func targets(o runOpts, hosts []hub.HostInfo) (out []*one, err error) {
	add := func(name string, change func(*runOpts)) {
		c := o
		c.env = maps.Clone(o.env)
		change(&c)
		out = append(out, &one{name: name, o: c})
	}
	if o.shards > 0 {
		for i := range o.shards {
			add(fmt.Sprintf("%d/%d", i+1, o.shards), func(c *runOpts) {
				c.env["PUMASI_SHARD"], c.env["PUMASI_SHARDS"] = strconv.Itoa(i+1), strconv.Itoa(o.shards)
			})
		}
		return out, nil
	}
	seen := map[string]bool{}
	for _, h := range hosts {
		s := h.State
		if o.need.Hosts != nil && !slices.Contains(o.need.Hosts, h.Name) {
			continue
		}
		if s == nil { // it has not been heard since the hub started: nobody knows what it is
			if o.each != "host" || o.need.OS != "" || o.need.Arch != "" {
				return nil, fmt.Errorf("%s is not connected, and what it is is not known; `pumasi hosts` says more, --each host waits for it", h.Name)
			}
			s = &remote.State{}
		}
		if (o.need.OS != "" && o.need.OS != s.OS) || (o.need.Arch != "" && o.need.Arch != s.Arch) {
			continue
		}
		name := map[string]string{"host": h.Name, "os": s.OS, "arch": s.OS + "/" + s.Arch}[o.each]
		if seen[name] {
			continue
		}
		seen[name] = true
		add(name, func(c *runOpts) {
			switch o.each {
			case "host":
				c.need.Host = h.Name
			case "arch":
				c.need.Arch = s.Arch
				fallthrough
			case "os":
				c.need.OS = s.OS
			}
		})
	}
	if len(out) == 0 {
		return nil, errors.New("no host is one of those asked for (`pumasi hosts` lists them)")
	}
	return out, nil
}

// lines writes whole lines with a name before each. Several share mu and one output.
type lines struct {
	mu   *sync.Mutex
	w    io.Writer
	name string
	part []byte
}

func (l *lines) Write(b []byte) (int, error) {
	l.part = append(l.part, b...)
	if i := bytes.LastIndexByte(l.part, '\n'); i >= 0 {
		l.put(l.part[:i+1])
		l.part = append([]byte(nil), l.part[i+1:]...)
	}
	return len(b), nil
}

func (l *lines) put(b []byte) {
	var out bytes.Buffer
	for line := range bytes.Lines(b) {
		out.WriteString("[" + l.name + "] ")
		out.Write(line)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.w.Write(out.Bytes())
}

// end writes a last line that has no end.
func (l *lines) end() {
	if len(l.part) > 0 {
		l.put(append(l.part, '\n'))
		l.part = nil
	}
}

// outDir is where the files of several commands go, each in a directory of
// its own: they would overwrite each other's in the tree.
const (
	outDir  = "pumasi-out"
	outMark = "# Files that pumasi run --each and --shards brought back.\n*\n"
)

func (x *one) into(top string) (string, error) {
	d := filepath.Join(top, outDir, strings.NewReplacer("/", "-of-").Replace(x.name))
	if x.o.each != "" {
		d = filepath.Join(top, outDir, strings.ReplaceAll(x.name, "/", "-"))
	}
	// Not part of the tree, whatever the repository's .gitignore says. The
	// file also tells that the directory is pumasi's, and may be emptied.
	mark := filepath.Join(top, outDir, ".gitignore")
	if b, err := os.ReadFile(mark); err == nil && string(b) == outMark {
		if err := os.RemoveAll(d); err != nil {
			return "", err
		}
	} else if _, err := os.Stat(filepath.Dir(mark)); err == nil {
		return "", fmt.Errorf("%s is there and is not pumasi's", filepath.Dir(mark))
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return "", err
	}
	return d, os.WriteFile(mark, []byte(outMark), 0o644)
}

// runMany runs the command several times at once and ends with the first exit
// code, in the order of the list below the output, that is not 0.
func runMany(ctx context.Context, cancel context.CancelFunc, o runOpts, t taken, sig <-chan os.Signal) error {
	var hosts []hub.HostInfo
	if o.each != "" {
		if err := ask("GET", "/hosts", &hosts); err != nil {
			return err
		}
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	o.need.Group = hex.EncodeToString(id)
	all, err := targets(o, hosts)
	if err != nil {
		return err
	}
	if len(t.get) > 0 && !o.detach { // before they start: two at once would each take the other's for a stranger's
		for _, x := range all {
			if x.dir, err = x.into(t.Top); err != nil {
				return err
			}
		}
	}
	var mu, out sync.Mutex // of the ids; of the output
	c := anyRun()
	stopped := false
	go func() {
		<-sig
		fmt.Fprintln(os.Stderr, "pumasi: stopping the commands (again: leave them to the hosts and quit)")
		cancel()
		told := make(chan struct{})
		go func() {
			defer close(told)
			mu.Lock()
			stopped = true
			var ids []string
			for _, x := range all {
				if x.r.id != "" {
					ids = append(ids, x.r.id)
				}
			}
			mu.Unlock()
			var wg sync.WaitGroup
			for _, id := range ids {
				wg.Go(func() { _ = c.Stop(context.Background(), id) })
			}
			wg.Wait()
		}()
		leave(sig, told, twice)
		os.Exit(130)
	}()
	var wg sync.WaitGroup
	for _, x := range all {
		wg.Go(func() {
			began := time.Now()
			so, se := &lines{mu: &out, w: os.Stdout, name: x.name}, &lines{mu: &out, w: os.Stderr, name: x.name}
			defer func() { so.end(); se.end(); x.took = time.Since(began) }()
			x.o.say = se
			r, err := begin(ctx, x.o, t)
			mu.Lock()
			x.r = r
			late := stopped && r.id != ""
			mu.Unlock()
			if late {
				_ = c.Stop(context.Background(), r.id)
			}
			if err != nil || o.detach {
				x.err = err
				return
			}
			said := false
			code, err := c.Follow(context.Background(), r.id, so, se, func(err error) {
				if !said {
					fmt.Fprintf(se, "pumasi: lost the host (%v); the command goes on there, trying again (later: pumasi attach %s)\n", err, r.id)
				}
				said = true
			})
			if x.err = err; err == nil && code != 0 {
				x.err = exitCode(code)
			}
			if err == nil && r.top != "" {
				if err := bring(context.Background(), c, r.id, x.dir, se); err != nil {
					fmt.Fprintf(se, "pumasi: the files were not brought back: %v (pumasi get %s --into DIR tries again)\n", err, r.id)
					if x.err == nil {
						x.err = exitCode(runFailed)
					}
				}
			}
		})
	}
	wg.Wait()
	if !o.detach && len(t.get) > 0 {
		fmt.Fprintf(os.Stderr, "pumasi: the files are in %s, a directory for each\n", filepath.Join(t.Top, outDir))
	}
	return sumUp(all, o.detach)
}

// sumUp says how each one ended and returns the first failure.
func sumUp(all []*one, detached bool) error {
	var first error
	for _, x := range all {
		if detached && x.err == nil {
			fmt.Println(x.r.id)
			continue
		}
		how := "ok"
		var code exitCode
		switch {
		case errors.As(x.err, &code):
			how = fmt.Sprintf("exit %d", int(code))
		case x.err != nil:
			how = x.err.Error()
			code = runFailed
			if errors.Is(x.err, errNoRoom) {
				code = remote.ExitWaited
			}
			if errors.Is(x.err, context.Canceled) {
				how, code = "not started", 130
			}
		}
		if first == nil && code != 0 {
			first = code
		}
		where := ""
		if x.r.host != "" && x.r.host != x.name {
			where = " on " + x.r.host
		}
		fmt.Fprintf(os.Stderr, "pumasi: [%s]%s: %s, %s\n", x.name, where, how, remote.Took(x.took))
	}
	return first
}
