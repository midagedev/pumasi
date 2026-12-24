//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/midagedev/pumasi/internal/hub"
	"github.com/midagedev/pumasi/internal/remote"
)

func TestTargets(t *testing.T) {
	hosts := []hub.HostInfo{
		{Name: "a", State: &remote.State{OS: "linux", Arch: "amd64"}},
		{Name: "b", State: &remote.State{OS: "linux", Arch: "arm64"}},
		{Name: "c", State: &remote.State{OS: "linux", Arch: "arm64"}},
		{Name: "m", State: &remote.State{OS: "macos", Arch: "arm64"}},
	}
	for want, change := range map[string]func(*runOpts){
		"a b c m":                             func(o *runOpts) { o.each = "host" },
		"a b":                                 func(o *runOpts) { o.each, o.need.Hosts = "host", []string{"b", "a"} },
		"linux macos":                         func(o *runOpts) { o.each = "os" },
		"linux/amd64 linux/arm64 macos/arm64": func(o *runOpts) { o.each = "arch" },
		"linux/amd64 linux/arm64":             func(o *runOpts) { o.each, o.need.OS = "arch", "linux" },
		"1/3 2/3 3/3":                         func(o *runOpts) { o.shards = 3 },
	} {
		o := runOpts{env: envFlag{"A": "b"}}
		change(&o)
		all, err := targets(o, hosts)
		var names []string
		for _, x := range all {
			names = append(names, x.name)
		}
		if got := strings.Join(names, " "); err != nil || got != want {
			t.Errorf("%q %v, want %q", got, err, want)
		}
		if o.shards > 0 && (all[1].o.env["PUMASI_SHARD"] != "2" || all[1].o.env["PUMASI_SHARDS"] != "3" || all[1].o.env["A"] != "b") {
			t.Errorf("%v", all[1].o.env)
		}
	}
	if _, err := targets(runOpts{each: "arch"}, append(slices.Clone(hosts), hub.HostInfo{Name: "x"})); err == nil {
		t.Error("a host nobody knows was left out without a word")
	}
}

func TestLines(t *testing.T) {
	var out bytes.Buffer
	var mu sync.Mutex
	a, b := &lines{mu: &mu, w: &out, name: "a"}, &lines{mu: &mu, w: &out, name: "b"}
	fmt.Fprint(a, "one\ntw")
	fmt.Fprint(b, "x\n\n")
	fmt.Fprint(a, "o\nrest")
	a.end()
	b.end()
	if want := "[a] one\n[b] x\n[b] \n[a] two\n[a] rest\n"; out.String() != want {
		t.Errorf("%q", out.String())
	}
}

func TestWhereFilesOfManyGo(t *testing.T) {
	top := t.TempDir()
	x := &one{name: "2/4"}
	d, err := x.into(top)
	if err != nil || d != filepath.Join(top, "pumasi-out", "2-of-4") {
		t.Fatal(d, err)
	}
	_ = os.WriteFile(filepath.Join(d, "old"), nil, 0o600)
	if _, err := x.into(top); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "old")); err == nil {
		t.Error("a file of the last time is still there")
	}
	for _, name := range []string{"..", ".", "", "../.."} { // a host's word for its system
		if d, err := (&one{name: name, o: runOpts{each: "os"}}).into(top); err == nil && filepath.Dir(d) != filepath.Join(top, "pumasi-out") {
			t.Errorf("%q: %s", name, d)
		}
	}
	if _, err := os.Stat(d); err != nil {
		t.Error("what was there is gone")
	}
	other := t.TempDir()
	_ = os.MkdirAll(filepath.Join(other, "pumasi-out"), 0o755)
	if _, err := x.into(other); err == nil {
		t.Error("someone's own directory was taken")
	}
}

func TestSumUp(t *testing.T) {
	for want, errs := range map[int][]error{0: {nil, nil}, 3: {nil, exitCode(3), exitCode(4)}, 125: {errors.New("x")}, 75: {fmt.Errorf("%w within 1s", errNoRoom)}} {
		var all []*one
		for _, e := range errs {
			all = append(all, &one{name: "x", err: e})
		}
		err := sumUp(all, false)
		var code exitCode
		if errors.As(err, &code); int(code) != want || (want == 0) != (err == nil) {
			t.Errorf("%v: %v", errs, err)
		}
	}
}

func TestAHostThatIsAway(t *testing.T) {
	both, onlyB, none := []hub.HostInfo{{Name: "a", Connected: true}, {Name: "b", Connected: true}}, []hub.HostInfo{{Name: "a"}, {Name: "b", Connected: true}}, []hub.HostInfo{{Name: "a"}, {Name: "b"}}
	look := func(seen ...[]hub.HostInfo) (gone bool) {
		a := away{host: "a"}
		for _, hs := range seen {
			gone = a.look(hs, 3*lookEvery)
		}
		return gone
	}
	if !look(onlyB, onlyB, onlyB) {
		t.Error("it is gone")
	}
	if look(onlyB, onlyB, both, onlyB) {
		t.Error("it came back in between")
	}
	if look(none, none, none, none, onlyB) {
		t.Error("nobody was there: this machine was offline")
	}
	if !look(onlyB, none, onlyB, onlyB) {
		t.Error("what was counted before is lost")
	}
	if !look(onlyB[1:], onlyB[1:], onlyB[1:]) {
		t.Error("it left for good")
	}
}
